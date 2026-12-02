package google

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mock"
	gapi "mock/google"
	"mock/google/discovery"
	"mock/internal/jsonv"
)

// The bundled documents are those recorded in testdata/google/discovery.jsonl, and
// converting them gives what google-discovery-to-swagger gives.
func TestBundledDocumentsConvertAsRecorded(t *testing.T) {
	want := map[string]string{}
	f, err := os.Open("../../testdata/google/discovery.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var rec struct{ File, SHA256 string }
		_ = json.Unmarshal(sc.Bytes(), &rec)
		want[rec.File] = rec.SHA256
	}
	for _, id := range APIs() {
		doc, err := Discovery(id)
		if err != nil {
			t.Fatal(err)
		}
		name, version, _ := strings.Cut(id, ":")
		out, err := discovery.Convert(doc)
		if id == "identitytoolkit:v1" {
			if err == nil {
				t.Error("identitytoolkit:v1 converts without Prepare")
			}
			continue // the converter rejects it: one response schema is inline
		}
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		sum := sha256.Sum256(out)
		file := name + "/" + version + "/" + name + "-api.json"
		if w, ok := want[file]; !ok || hex.EncodeToString(sum[:]) != w {
			t.Errorf("%s: converted differently from the recording", id)
		}
	}
}

// TestGoogleClientCalls replays testdata/google/api-calls.jsonl: the requests Google's
// Node.js client (googleapis-common) sent for every method of every bundled API, and
// the answers it accepted.
func TestGoogleClientCalls(t *testing.T) {
	f, err := os.Open("../../testdata/google/api-calls.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	apis := map[string]*API{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	n := 0
	for sc.Scan() {
		var rec struct {
			API, Method string
			Request     struct {
				Method, URL string
				Headers     map[string]string
				Body        *string
			}
			Status int
			OK     bool
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		n++
		if !rec.OK {
			t.Errorf("%s: recorded as failing", rec.Method)
			continue
		}
		a := apis[rec.API]
		if a == nil {
			if a, err = New(rec.API, Options{}); err != nil {
				t.Fatal(err)
			}
			apis[rec.API] = a
		}
		body := ""
		if rec.Request.Body != nil {
			body = *rec.Request.Body
		}
		req := httptest.NewRequest(rec.Request.Method, rec.Request.URL, strings.NewReader(body))
		for k, v := range rec.Request.Headers {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, req)
		if w.Code != rec.Status {
			t.Errorf("%s: %s %s: %d, want %d: %.300s", rec.Method, rec.Request.Method, rec.Request.URL, w.Code, rec.Status, w.Body.String())
			continue
		}
		if ct := w.Header().Get("Content-Type"); w.Body.Len() > 0 && ct == "application/json; charset=UTF-8" {
			if _, err := jsonv.Parse(w.Body.String()); err != nil {
				t.Errorf("%s: %v", rec.Method, err)
			}
		}
	}
	if n < 300 {
		t.Fatalf("%d calls", n)
	}
}

func serve(t *testing.T, a http.Handler, method, target, body string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, req)
	return w
}

var bearerHeader = map[string]string{"Authorization": "Bearer t"}

func TestErrors(t *testing.T) {
	a, err := New("gmail:v1", Options{})
	if err != nil {
		t.Fatal(err)
	}
	w := serve(t, a, "GET", "/gmail/v1/users/me/profile?prettyPrint=false", "", nil)
	if w.Code != 401 || w.Header().Get("WWW-Authenticate") != `Bearer realm="https://accounts.google.com/"` ||
		w.Body.String() != `{"error":{"code":401,"message":"`+missingCredential+`","status":"UNAUTHENTICATED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"CREDENTIALS_MISSING","domain":"googleapis.com","metadata":{"service":"gmail.googleapis.com"}}]}}` {
		t.Errorf("%d %v %s", w.Code, w.Header(), w.Body.String())
	}
	if w := serve(t, a, "GET", "/gmail/v1/users/me/profile?key=k", "", nil); w.Code != 200 || !strings.HasSuffix(w.Body.String(), "}\n") || !strings.Contains(w.Body.String(), "\n  \"") {
		t.Errorf("api key, pretty: %d %q", w.Code, w.Body.String())
	}
	if w := serve(t, a, "GET", "/gmail/v1/users/me/profile", "", map[string]string{"X-Goog-Api-Key": "k"}); w.Code != 200 {
		t.Errorf("api key header: %d", w.Code)
	}
	if w := serve(t, a, "GET", "/gmail/v1/nope?prettyPrint=false", "", bearerHeader); w.Code != 404 ||
		w.Body.String() != `{"error":{"code":404,"message":"The requested URL /gmail/v1/nope was not found on this server.","status":"NOT_FOUND"}}` {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	if w := serve(t, a, "PUT", "/gmail/v1/users/me/profile?prettyPrint=false", "", bearerHeader); w.Code != 404 {
		t.Errorf("method: %d %s", w.Code, w.Body.String())
	}
	w = serve(t, a, "GET", "/gmail/v1/users/me/messages?maxResults=x&prettyPrint=false", "", bearerHeader)
	if w.Code != 400 || !strings.Contains(w.Body.String(), `"status":"INVALID_ARGUMENT","details":[{"@type":"type.googleapis.com/google.rpc.BadRequest","fieldViolations":[{"field":"maxresults"`) {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	w = serve(t, a, "POST", "/gmail/v1/users/me/labels?prettyPrint=false", "{", map[string]string{"Authorization": "Bearer t", "Content-Type": "application/json"})
	if w.Code != 400 || w.Body.String() != `{"error":{"code":400,"message":"Invalid JSON payload received.","status":"INVALID_ARGUMENT"}}` {
		t.Errorf("%d %s", w.Code, w.Body.String())
	}
	w = serve(t, a, "POST", "/gmail/v1/users/me/labels?prettyPrint=false", "x", map[string]string{"Authorization": "Bearer t", "Content-Type": "text/csv"})
	if w.Code != 400 || !strings.Contains(w.Body.String(), "INVALID_ARGUMENT") {
		t.Errorf("content type: %d %s", w.Code, w.Body.String())
	}

	p, _ := New("gmail:v1", Options{PrismErrors: true})
	if w := serve(t, p, "GET", "/gmail/v1/users/me/profile", "", nil); w.Code != 401 || !strings.Contains(w.Body.String(), "stoplight.io/prism/errors#UNAUTHORIZED") {
		t.Errorf("prism errors: %d %s", w.Code, w.Body.String())
	}

	d, _ := New("drive:v3", Options{})
	if w := serve(t, d, "GET", "/calendar/v3/files?prettyPrint=false", "", bearerHeader); w.Code != 404 ||
		!strings.Contains(w.Body.String(), "/calendar/v3/files was not found") {
		t.Errorf("outside the service path: %d %s", w.Code, w.Body.String())
	}
	if w := serve(t, d, "GET", "/drive/v3/files", "", bearerHeader); w.Code != 200 || !strings.Contains(w.Body.String(), `"kind": "drive#fileList"`) {
		t.Errorf("drive: %d %.300s", w.Code, w.Body.String())
	}
	// media download answers what Prism answers for the method
	if w := serve(t, d, "GET", "/drive/v3/files/abc?alt=media", "", bearerHeader); w.Code != 200 {
		t.Errorf("alt=media: %d", w.Code)
	}
	if s := googleError(d, 500, []byte("not json")); s.Message != "Internal Server Error" {
		t.Error(s)
	}
	if s := googleError(d, 409, []byte(`{"detail":"x","validation":[1,{"location":["body"],"message":"m"}]}`)); s.Message != "x" || s.Status() != 409 {
		t.Error(s)
	}
}

func googleError(a *API, status int, body []byte) *gapi.Status {
	return a.googleError(status, body, httptest.NewRequest("GET", "/x", nil))
}

func TestFallbackForComplexSchemas(t *testing.T) {
	a, err := New("sheets:v4", Options{})
	if err != nil {
		t.Fatal(err)
	}
	w := serve(t, a, "POST", "/v4/spreadsheets?prettyPrint=false", "{}", map[string]string{"Authorization": "Bearer t", "Content-Type": "application/json"})
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "{") {
		t.Errorf("%d %.300s", w.Code, w.Body.String())
	}
}

func TestHandlers(t *testing.T) {
	var handlers []mock.Handler
	for _, id := range []string{"drive:v3", "gmail:v1", "places:v1"} {
		a, err := New(id, Options{})
		if err != nil {
			t.Fatal(err)
		}
		handlers = append(handlers, a.Handlers()...)
		if len(a.Operations()) == 0 {
			t.Error(id, "no operations")
		}
	}
	srv := mock.NewServer(handlers...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	for _, c := range []struct{ method, url, body string }{
		{"GET", "https://www.googleapis.com/drive/v3/about?fields=*", ""},
		{"GET", "https://gmail.googleapis.com/gmail/v1/users/me/labels", ""},
		{"GET", "https://places.googleapis.com/v1/places/ChIJ123?key=k", ""},
		{"GET", "https://places.googleapis.com/v1/places/ChIJ123/photos/p1/media?key=k&maxWidthPx=100", ""},
		{"POST", "https://places.googleapis.com/v1/places:searchText", `{"textQuery":"pizza"}`},
	} {
		req, _ := http.NewRequest(c.method, c.url, strings.NewReader(c.body))
		req.Header.Set("Authorization", "Bearer t")
		if c.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("%s %s: %d %.300s", c.method, c.url, resp.StatusCode, b)
		}
	}
}

func TestDiscoveryAndOpenAPI(t *testing.T) {
	if len(APIs()) != 9 {
		t.Error(APIs())
	}
	for _, id := range []string{"gmail", "nope:v1"} {
		if _, err := Discovery(id); err == nil {
			t.Error(id)
		}
		if _, err := OpenAPI(id); err == nil {
			t.Error(id)
		}
		if _, err := New(id, Options{}); err == nil {
			t.Error(id)
		}
	}
	spec, err := OpenAPI("places:v1")
	if err != nil {
		t.Fatal(err)
	}
	s := string(spec)
	for _, want := range []string{`"/v1/places/{placesId}"`, `"/v1/places/{placesId}/photos/{photosId}/media"`, `"ApiKeyHeader": {`, `"X-Goog-Api-Key"`} {
		if !strings.Contains(s, want) {
			t.Errorf("places spec lacks %s", want)
		}
	}
	gm, _ := OpenAPI("gmail:v1")
	if !strings.Contains(string(gm), `"application/json": {`) {
		t.Error("gmail: no JSON metadata for uploads")
	}
}

func TestPrepare(t *testing.T) {
	v, _ := jsonv.Parse(`{"methods":{"get":{"id":"demo.things.get","path":"v1/{+name}","flatPath":"v1/things/{thingsId}/parts/{partsId}","parameterOrder":["name","view"],"parameters":{"name":{"type":"string","location":"path","required":true},"view":{"type":"string","location":"query"}},"response":{"type":"object","additionalProperties":{"type":"string"}}}},
		"resources":{"r":{"methods":{"m":{"id":"demo.r.m","path":"v1/x","flatPath":"v1/x","request":{"type":"object"}}}}}}`)
	doc := v.(*jsonv.Object)
	Prepare(doc)
	got, _ := jsonv.Stringify(doc)
	want := `{"methods":{"get":{"id":"demo.things.get","path":"v1/things/{thingsId}/parts/{partsId}","flatPath":"v1/things/{thingsId}/parts/{partsId}","parameterOrder":["thingsId","partsId","view"],"parameters":{"view":{"type":"string","location":"query"},"thingsId":{"description":"Part of the resource name (v1/things/{thingsId}/parts/{partsId}).","location":"path","required":true,"type":"string"},"partsId":{"description":"Part of the resource name (v1/things/{thingsId}/parts/{partsId}).","location":"path","required":true,"type":"string"}},"response":{"$ref":"DemoThingsGetResponse"}}},"resources":{"r":{"methods":{"m":{"id":"demo.r.m","path":"v1/x","flatPath":"v1/x","request":{"$ref":"DemoRMRequest"}}}}},"schemas":{"DemoThingsGetResponse":{"type":"object","additionalProperties":{"type":"string"},"id":"DemoThingsGetResponse"},"DemoRMRequest":{"type":"object","id":"DemoRMRequest"}}}`
	if got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
	if templateParams("v1/{a}/{+b") == nil || len(templateParams("v1/{a}/{+b")) != 1 {
		t.Error("templateParams")
	}
	if schemaName("a.b_c", "request") != "ABCRequest" {
		t.Error(schemaName("a.b_c", "request"))
	}
}
