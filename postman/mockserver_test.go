package postman

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"mock/openapi"
)

func loadMatching(t *testing.T) *Collection {
	t.Helper()
	data, err := os.ReadFile("testdata/matching.postman_collection.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func newMatching(t *testing.T, opts MockOptions) *Mock {
	t.Helper()
	if opts.Seed == "" {
		opts.Seed = "test"
	}
	m, err := NewPostmanMock(loadMatching(t), opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

type req struct {
	method, target string
	header         map[string]string
	body           string
}

func do(t *testing.T, h http.Handler, r req) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if r.body != "" {
		body = strings.NewReader(r.body)
	}
	hr := httptest.NewRequest(r.method, r.target, body)
	for k, v := range r.header {
		hr.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, hr)
	return rec
}

const jsonCT = "application/json"

func TestMatching(t *testing.T) {
	m := newMatching(t, MockOptions{})
	cases := []struct {
		name string
		req  req
		code int
		body string
	}{
		// URL steps.
		{"perfect", req{method: "GET", target: "/v1/users"}, 200, `[{"id":1}]`},
		{"trailing slash", req{method: "GET", target: "/v1/users/"}, 200, `[{"id":1}]`},
		{"case", req{method: "GET", target: "/V1/USERS"}, 200, `[{"id":1}]`},
		{"case and slash", req{method: "GET", target: "/V1/USERS/"}, 200, `[{"id":1}]`},
		{"wildcard", req{method: "GET", target: "/v1/users/7"}, 200, ``},
		{"path variable value", req{method: "GET", target: "/v1/users/42/orders"}, 200, `[]`},
		{"alphanumeric IDs", req{method: "GET", target: "/v1/items/a9z"}, 200, `item`},
		{"IDs and slash", req{method: "GET", target: "/v1/items/77/"}, 200, `item`},
		{"document distance", req{method: "GET", target: "/v1/pets/12/photo"}, 200, `pet`},
		{"string request", req{method: "GET", target: "/v1/bare"}, 200, `bare`},
		{"no match", req{method: "GET", target: "/v2/other/thing"}, 404, notFound},
		{"method", req{method: "DELETE", target: "/v1/users"}, 404, notFound},
		// Parameters: the example with the matching query wins.
		{"query", req{method: "GET", target: "/v1/users?status=active"}, 200, `[{"id":2,"status":"active"}]`},
		// A different value (partial) and no parameter (missing) score the same: the tie goes
		// to the lower ID.
		{"query partial", req{method: "GET", target: "/v1/users?status=gone"}, 200, `[{"id":2,"status":"active"}]`},
		// Custom headers.
		{"code", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-code": "500"}}, 500, `{"error":"boom"}`},
		{"code none", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-code": "201"}}, 404, notFound},
		{"name", req{method: "GET", target: "/v1/users/9", header: map[string]string{"x-mock-response-name": "User not found"}}, 404, `{"error":"no user 9"}`},
		{"name elsewhere", req{method: "GET", target: "/v1/nowhere", header: map[string]string{"x-mock-response-name": "Teapot"}}, 418, `teapot`},
		{"name unknown", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-name": "Nope"}}, 404, notFound},
		{"id", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-id": "c-list-error"}}, 500, `{"error":"boom"}`},
		{"uid", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-id": "1234-c-list-error"}}, 500, `{"error":"boom"}`},
		{"id unknown", req{method: "GET", target: "/v1/users", header: map[string]string{"x-mock-response-id": "zzz"}}, 404, notFound},
		// Ties: sorted by ID, the first 200 wins (o-item before p-item-teapot; b-list over c-list-error).
		{"tie 200", req{method: "GET", target: "/v1/items/123"}, 200, `item`},
		// Body: a matching body raises the score.
		{"body bob", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT}, body: `{"name":"bob"}`}, 201, `{"bob":true}`},
		{"body alice", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT}, body: `{ "name" : "alice" }`},
			201, `{"name":"alice","echo":{ "name" : "alice" }}`},
		{"body other", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT}, body: `{"name":"carol"}`},
			201, `{"name":"carol","echo":{"name":"carol"}}`},
		{"body match on", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "true"}, body: `{"name":"carol"}`},
			404, notFound},
		{"body match type", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": "text/plain", "x-mock-match-request-body": "true"}, body: `{"name":"bob"}`},
			404, notFound},
		{"body match on bob", req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "true"}, body: `{"name":"bob"}`},
			201, `{"bob":true}`},
		{"urlencoded", req{method: "POST", target: "/v1/login", header: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "x-mock-match-request-body": "true"}, body: `pass=x&user=ann`},
			200, `{"user":"ann","missing":"{{$body 'nope'}}"}`},
		{"urlencoded differs", req{method: "POST", target: "/v1/login", header: map[string]string{"Content-Type": "application/x-www-form-urlencoded", "x-mock-match-request-body": "true"}, body: `pass=y&user=ann`},
			404, notFound},
		{"graphql", req{method: "POST", target: "/v1/graphql", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "true"}, body: `{"query":"{ me { id } }"}`},
			200, `{"data":{}}`},
		{"graphql variables", req{method: "POST", target: "/v1/graphql", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "true"}, body: `{"query":"query($a:Int){ x(a:$a) }","variables":{"a":1}}`},
			200, `{"data":{"v":1}}`},
		{"graphql other", req{method: "POST", target: "/v1/graphql", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "true"}, body: `{"query":"{ you }"}`},
			404, notFound},
		// Headers.
		{"headers v2", req{method: "GET", target: "/v1/secure", header: map[string]string{"X-Version": "2", "x-mock-match-request-headers": "x-version"}}, 200, `v2`},
		{"headers none", req{method: "GET", target: "/v1/secure", header: map[string]string{"X-Version": "3", "x-mock-match-request-headers": "X-Version"}}, 404, notFound},
		{"headers off", req{method: "GET", target: "/v1/secure", header: map[string]string{"X-Version": "3"}}, 200, `v1`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := do(t, m, c.req)
			if rec.Code != c.code {
				t.Fatalf("status %d, want %d (body %s)", rec.Code, c.code, rec.Body)
			}
			if c.body != "" && rec.Body.String() != c.body {
				t.Fatalf("body %s\nwant %s", rec.Body, c.body)
			}
		})
	}
}

func TestWildcardAndDynamic(t *testing.T) {
	m := newMatching(t, MockOptions{})
	rec := do(t, m, req{method: "GET", target: "/v1/users/7"})
	body := rec.Body.String()
	if !strings.HasPrefix(body, `{"id":"7","name":"`) || !strings.HasSuffix(body, `","token":"collection-token"}`) || strings.Contains(body, "{{") {
		t.Fatalf("body %s", body)
	}
	// The same seed gives the same values.
	again := do(t, newMatching(t, MockOptions{}), req{method: "GET", target: "/v1/users/7"}).Body.String()
	if again != body {
		t.Fatalf("seeded mocks differ: %s, %s", body, again)
	}
	// The environment wins over the collection.
	env := newMatching(t, MockOptions{Environment: map[string]string{"token": "env-token", "prefix": "/v9"}})
	if got := do(t, env, req{method: "GET", target: "/v9/users/7"}).Body.String(); !strings.HasSuffix(got, `"token":"env-token"}`) {
		t.Fatalf("environment: %s", got)
	}
}

func TestTemplateHelpers(t *testing.T) {
	m := newMatching(t, MockOptions{})
	hr := httptest.NewRequest("GET", "/v1/echo/a/b?q=1&r=2&r=3", nil)
	hr.Header.Set("X-Multi", "a, b")
	hr.Header.Set("X-One", "one")
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, hr)
	want := `{"q":"1","r":["2","3"]}|1|dflt|["v1","echo","a","b"]|echo|{{$pathSegments '9'}}|["a","b"]|one|d|{{unknown}}|{{$notAVariable}}`
	if rec.Body.String() != want {
		t.Fatalf("body %s\nwant %s", rec.Body, want)
	}
	if rec.Header().Get("X-Echo") != "1" || rec.Header().Get("X-Off") != "" || rec.Header().Get("Content-Length") != "" {
		t.Fatalf("headers %v", rec.Header())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("content type %q", ct)
	}
	ctx := &templateContext{r: httptest.NewRequest("GET", "/", nil)}
	if v, _ := ctx.helper("headers", nil); !strings.HasPrefix(v, "{") {
		t.Fatalf("$headers: %s", v)
	}
	if v, _ := ctx.helper("pathSegments", nil); v != "[]" {
		t.Fatalf("$pathSegments: %s", v)
	}
	if _, ok := ctx.helper("queryParams", []string{"x"}); ok {
		t.Fatal("$queryParams 'x'")
	}
	if _, ok := ctx.helper("headers", []string{"x"}); ok {
		t.Fatal("$headers 'x'")
	}
	if _, ok := ctx.helper("other", nil); ok {
		t.Fatal("unknown helper")
	}
}

func TestBodyHelper(t *testing.T) {
	render := func(ct, body, tmpl string) string {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		m := &Mock{gen: nil}
		return m.render(tmpl, &templateContext{r: r, body: []byte(body)})
	}
	cases := []struct{ ct, body, tmpl, want string }{
		{jsonCT, `{"a":{"b":[1,{"c":"x"}]},"a.a":true}`, `{{$body 'a.b.1.c'}}|{{$body 'a.b'}}|{{$body 'a\.a'}}|{{$body 'a.z' 'def'}}|{{$body 'a.b.9'}}|{{$body 'a.b.x'}}`,
			`x|[1,{"c":"x"}]|true|def|{{$body 'a.b.9'}}|{{$body 'a.b.x'}}`},
		{jsonCT, `not json`, `{{$body}}`, `{{$body}}`},
		{"text/plain", `x`, `{{$body}}`, `{{$body}}`},
		{"application/x-www-form-urlencoded", `b=2&a=1&a=3`, `{{$body}}|{{$body 'b'}}`, `{"a":["1","3"],"b":"2"}|2`},
		{"application/x-www-form-urlencoded", `%zz`, `{{$body}}`, `{{$body}}`},
		{"multipart/form-data", ``, `{{$body}}`, `{{$body}}`},
	}
	for _, c := range cases {
		if got := render(c.ct, c.body, c.tmpl); got != c.want {
			t.Errorf("%s %q: %s\nwant %s", c.ct, c.body, got, c.want)
		}
	}
	// Multipart.
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("user", "ann")
	fw, _ := w.CreateFormFile("avatar", "a.png")
	_, _ = fw.Write([]byte("png"))
	_ = w.Close()
	if got := render(w.FormDataContentType(), b.String(), `{{$body 'user'}}`); got != "ann" {
		t.Errorf("multipart: %s", got)
	}
}

func TestMultipartMatching(t *testing.T) {
	m := newMatching(t, MockOptions{MatchBody: true})
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	_ = w.WriteField("user", "ann")
	fw, _ := w.CreateFormFile("avatar", "other.png")
	_, _ = fw.Write([]byte("png"))
	_ = w.Close()
	ct := strings.Replace(w.FormDataContentType(), "multipart/form-data", "multipart/form-data", 1)
	rec := do(t, m, req{method: "POST", target: "/v1/login", header: map[string]string{"Content-Type": ct}, body: b.String()})
	if rec.Code != 202 || rec.Body.String() != "uploaded" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// x-mock-match-request-body: false turns matching off again.
	rec = do(t, m, req{method: "POST", target: "/v1/users", header: map[string]string{"Content-Type": jsonCT, "x-mock-match-request-body": "false"}, body: `{"name":"zed"}`})
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// Broken multipart bodies do not match.
	rec = do(t, m, req{method: "POST", target: "/v1/login", header: map[string]string{"Content-Type": "multipart/form-data; boundary=x"}, body: "--x\r\nbroken"})
	if rec.Code != 404 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// An empty body matches examples without one.
	rec = do(t, m, req{method: "GET", target: "/v1/users"})
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestMatchHeadersOption(t *testing.T) {
	m := newMatching(t, MockOptions{MatchHeaders: []string{"X-Version"}})
	if got := do(t, m, req{method: "GET", target: "/v1/secure", header: map[string]string{"X-Version": "2"}}); got.Body.String() != "v2" {
		t.Fatalf("%s", got.Body)
	}
	if got := do(t, m, req{method: "GET", target: "/v1/secure"}); got.Code != 404 {
		t.Fatalf("%d", got.Code)
	}
	// Examples without the header match requests without it.
	if got := do(t, m, req{method: "GET", target: "/v1/items/123"}); got.Code != 200 {
		t.Fatalf("%d", got.Code)
	}
	// The request header overrides the option.
	if got := do(t, m, req{method: "GET", target: "/v1/secure", header: map[string]string{"x-mock-match-request-headers": "false"}}); got.Code != 200 {
		t.Fatalf("%d", got.Code)
	}
	if ct := do(t, m, req{method: "GET", target: "/v1/secure", header: map[string]string{"X-Version": "1"}}).Header().Get("Content-Type"); ct != "application/xml; charset=utf-8" {
		t.Fatalf("content type %q", ct)
	}
}

func TestCORSDelayHead(t *testing.T) {
	m := newMatching(t, MockOptions{Delay: 20 * time.Millisecond})
	rec := do(t, m, req{method: "OPTIONS", target: "/v1/users", header: map[string]string{"Origin": "https://app.test", "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "x-a"}})
	if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.test" || rec.Header().Get("Access-Control-Allow-Headers") != "x-a" ||
		rec.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	start := time.Now()
	rec = do(t, m, req{method: "HEAD", target: "/v1/items/123"})
	if time.Since(start) < 20*time.Millisecond {
		t.Fatal("no delay")
	}
	if rec.Code != 404 { // no HEAD examples
		t.Fatalf("%d", rec.Code)
	}
	// A cancelled request stops waiting.
	hr := httptest.NewRequest("GET", "/v1/users", nil)
	ctx, cancel := contextWithCancel(hr)
	cancel()
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, hr.WithContext(ctx))
	if rec.Body.Len() != 0 {
		t.Fatalf("%s", rec.Body)
	}

	off := newMatching(t, MockOptions{NoCORS: true})
	rec = do(t, off, req{method: "GET", target: "/v1/users"})
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("CORS headers with NoCORS")
	}
}

func TestHeadExample(t *testing.T) {
	c, err := Parse([]byte(`{"info":{"name":"h"},"item":[{"name":"x","request":{"method":"HEAD","url":"http://h/x"},"response":[{"name":"r","code":204,"body":"ignored"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := NewPostmanMock(c, MockOptions{})
	rec := do(t, m, req{method: "HEAD", target: "/x"})
	if rec.Code != 204 || rec.Body.Len() != 0 {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if got := m.Examples(); len(got) != 1 || got[0] != "HEAD /x → 204 r" {
		t.Fatalf("%q", got)
	}
}

func TestExamplesList(t *testing.T) {
	m := newMatching(t, MockOptions{})
	got := m.Examples()
	if len(got) != 19 || got[0] != "GET /v1/users → 200 All users" || got[3] != "GET /v1/users/{{userId}} → 200 User" || got[5] != "GET /v1/users/42/orders → 200 Orders" {
		t.Fatalf("%q", got)
	}
}

func TestNewMockModes(t *testing.T) {
	c := loadMatching(t)
	h, err := NewMock(c, MockOptions{Mode: ModePrism, Prism: openapi.Options{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := h.(*openapi.Mock); !ok {
		t.Fatalf("%T", h)
	}
	rec := do(t, h, req{method: "GET", target: "/items/123"})
	if rec.Code != 200 {
		t.Fatalf("prism: %d %s", rec.Code, rec.Body)
	}
	if h, err = NewMock(c, MockOptions{}); err != nil {
		t.Fatal(err)
	} else if _, ok := h.(*Mock); !ok {
		t.Fatalf("%T", h)
	}
	if _, err := NewMock(c, MockOptions{Mode: 9}); err == nil {
		t.Fatal("unknown mode")
	}
}

func TestDynamicVariables(t *testing.T) {
	m := newMatching(t, MockOptions{Now: func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.UTC) }})
	names := DynamicVariables()
	if len(names) != 118 || names[0] != "$guid" || names[len(names)-1] != "$randomSemver" {
		t.Fatalf("%d %q", len(names), names)
	}
	for _, n := range names {
		v := dynamicByName[n](m.gen)
		if v == "" {
			t.Errorf("%s is empty", n)
		}
	}
	for n, want := range map[string]string{"$timestamp": "1767323045", "$isoTimestamp": "2026-01-02T03:04:05.006Z"} {
		if got := dynamicByName[n](m.gen); got != want {
			t.Errorf("%s = %s, want %s", n, got, want)
		}
	}
	if s := jsDateString(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)); s != "Fri Jan 02 2026 03:04:05 GMT+0000 (Coordinated Universal Time)" {
		t.Error(s)
	}
	for _, c := range []struct {
		v    any
		want string
	}{{true, "true"}, {3, "3"}, {int64(4), "4"}, {1.5, "1.5"}, {[]string{"a", "b"}, "a,b"}, {[]any{"a", 1.0}, "a,1"}, {time.Second, "1s"}, {struct{}{}, "{}"}} {
		if got := jsString(c.v); got != c.want {
			t.Errorf("jsString(%v) = %s", c.v, got)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("unknown faker method did not panic")
		}
	}()
	m.gen.call("nope.nope")
}

func TestHelpers(t *testing.T) {
	for p, want := range map[string]string{"/": "/", "/a/": "/a", "/a": "/a"} {
		if got := trimSlash(p); got != want {
			t.Errorf("trimSlash(%q) = %q", p, got)
		}
	}
	for s, want := range map[string]bool{"123": true, "a1": true, "user_42": true, "abc": false, "<long>": false, "0f3a1b2c-0000-4000-8000-000000000001": true} {
		if idSegment(s) != want {
			t.Errorf("idSegment(%q)", s)
		}
	}
	if documentDistance(nil, nil) || documentDistance([]string{"a"}, []string{"a", "b"}) || documentDistance([]string{"a", "1", "2"}, []string{"a", "x", "y"}) ||
		documentDistance([]string{"v1", "secure"}, []string{"v1", "users"}) || !documentDistance([]string{"pets", "7"}, []string{"pets", "string"}) {
		t.Error("documentDistance")
	}
	if mediaType("Application/JSON; charset=utf-8") != "application/json" || mediaType("bad;;=") != "bad" {
		t.Error("mediaType")
	}
	if !rawEqual(" text ", "text") || rawEqual(`{"a":1}`, `{"a":2}`) || !rawEqual(`{"a":[1,{"b":2}],"c":3}`, `{"c":3,"a":[1,{"b":2}]}`) || rawEqual(`[1]`, `[1,2]`) || rawEqual(`{"a":1}`, `{"b":1}`) || rawEqual(`[1]`, `{}`) {
		t.Error("rawEqual")
	}
	if splitObjectPath(`a\.b.c`)[0] != "a.b" {
		t.Error("splitObjectPath")
	}
	if _, ok := objectPath("x", []string{"a"}); ok {
		t.Error("objectPath on a string")
	}
	if valueText(func() {}) != "" {
		t.Error("valueText")
	}
	if !bodyDefinedMode("file") || bodyDefinedMode("none") {
		t.Error("bodyDefined")
	}
	if substitute("{{a}}", map[string]string{"a": "{{a}}"}) != "{{a}}" {
		t.Error("substitute loop")
	}
	if p, q := examplePath(42.0); p != "/" || q != nil {
		t.Error("examplePath")
	}
}

func bodyDefinedMode(mode string) bool {
	b, _ := Parse([]byte(`{"info":{"name":"x"},"item":[]}`))
	_ = b
	return bodyDefined(mustObject(`{"mode":"` + mode + `"}`))
}
