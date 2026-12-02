package postman

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"mock"
	"mock/internal/jsonv"
)

func mustObject(s string) *jsonv.Object {
	v, err := jsonv.Parse(s)
	if err != nil {
		panic(err)
	}
	return v.(*jsonv.Object)
}

func contextWithCancel(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithCancel(r.Context())
}

func TestParse(t *testing.T) {
	c := loadMatching(t)
	if c.Name() != "Matching" {
		t.Fatal(c.Name())
	}
	vars := c.Variables()
	if len(vars) != 3 || vars[0] != (Variable{"baseUrl", "https://api.example.com{{prefix}}"}) {
		t.Fatalf("%v", vars)
	}
	// Written back, it reads the same.
	again, err := Parse(c.Indent("\t"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again.JSON(), c.JSON()) {
		t.Fatal("round trip changed the collection")
	}
	if b, _ := c.MarshalJSON(); !bytes.Equal(b, c.JSON()) {
		t.Fatal("MarshalJSON")
	}
	// The Postman API's wrapper.
	wrapped, err := Parse([]byte(`{"collection":` + string(c.JSON()) + `}`))
	if err != nil || wrapped.Name() != "Matching" {
		t.Fatal(err)
	}
	if (&Collection{doc: jsonv.NewObject()}).Name() != "" {
		t.Fatal("name without info")
	}
	// A v2.0 collection: URLs and headers as strings.
	v20, err := Parse([]byte(`{"info":{"name":"old","schema":"https://schema.getpostman.com/json/collection/v2.0.0/collection.json"},
		"item":[{"name":"a","request":{"url":"http://x.test/a?b=1","method":"POST","header":"A: 1\nB: 2"},"response":[]}],
		"variable":[{"id":"v","value":1},{"key":"n","value":null},"skip"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := v20.normalized().Value("item").([]any)[0].(*jsonv.Object).Value("request").(*jsonv.Object).Value("url").(*jsonv.Object).Value("path"); !jsonv.Equal(got, []any{"a"}) {
		t.Fatalf("%v", got)
	}
	if vars := v20.Variables(); len(vars) != 2 || vars[0] != (Variable{"v", "1"}) || vars[1] != (Variable{"n", ""}) {
		t.Fatalf("%v", vars)
	}
	for _, bad := range []string{`nope`, `[]`, `{"info":{}}`, `{"item":[]}`, `{"info":{"schema":"https://schema.getpostman.com/json/collection/v1.0.0/collection.json"},"item":[]}`} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Errorf("Parse(%s) did not fail", bad)
		}
	}
}

func TestParseEnvironment(t *testing.T) {
	env, err := ParseEnvironment([]byte(`{"name":"dev","values":[{"key":"a","value":"1","enabled":true},{"key":"b","value":2},{"key":"c","value":"x","enabled":false}]}`))
	if err != nil || len(env) != 2 || env["a"] != "1" || env["b"] != "2" {
		t.Fatalf("%v %v", env, err)
	}
	if env, err := ParseEnvironment([]byte(`{"environment":{"values":[{"key":"k","value":"v"}]}}`)); err != nil || env["k"] != "v" {
		t.Fatalf("%v %v", env, err)
	}
	for _, bad := range []string{`x`, `1`, `{}`} {
		if _, err := ParseEnvironment([]byte(bad)); err == nil {
			t.Errorf("ParseEnvironment(%s) did not fail", bad)
		}
	}
}

var uuidAny = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// TestFromOpenAPIRecorded converts recorded documents with ConvertOptions that name each
// recorded option set: the collections must be openapi-to-postmanv2's.
func TestFromOpenAPIRecorded(t *testing.T) {
	sets := map[string]ConvertOptions{
		"default": {},
		"tags":    {FolderStrategy: "Tags"},
		"example": {ParametersResolution: "Example"},
		"plain":   {RequestNameSource: "URL", ExcludeAuthInfoInExample: true},
		"all": {FolderStrategy: "Tags", NestedFolderHierarchy: true, IncludeWebhooks: true, ExcludeDeprecated: true,
			DisableOptionalParameters: true, KeepImplicitHeaders: true, AlwaysInheritAuthentication: true,
			IndentCharacter: "Tab", PreferredRequestBodyType: "x-www-form-urlencoded", ParametersResolution: "Example"},
	}
	specs := map[string][]byte{}
	f, err := os.Open("../testdata/postman/openapi-to-postman-specs.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		specs[strings.TrimPrefix(h.Name, "./")] = b
	}
	recs, err := os.Open("../testdata/postman/openapi-to-postman.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer recs.Close()
	wanted := map[string]bool{"valid_openapi/petstore.yaml": true, "valid_openapi32X/yaml/petstore.yaml": true,
		"mock.go/features.yaml": true, "mock.go/swagger.yaml": true, "mock.go/oas32.yaml": true}
	sc := bufio.NewScanner(recs)
	sc.Buffer(nil, 1<<20)
	checked := 0
	for sc.Scan() {
		var rec struct {
			Name, Options, Sha256, Error string
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		if !wanted[rec.Name] {
			continue
		}
		doc, ok := specs[rec.Name]
		if !ok {
			t.Fatalf("%s is not in the archive", rec.Name)
		}
		opts := sets[rec.Options]
		opts.Seed = rec.Name + " " + rec.Options
		opts.Now = time.UnixMilli(1767225600000)
		c, err := FromOpenAPI(doc, opts)
		if rec.Error != "" {
			if err == nil || err.Error() != "postman: "+rec.Error {
				t.Errorf("%s %s: want error %q, got %v", rec.Name, rec.Options, rec.Error, err)
			}
			checked++
			continue
		}
		if err != nil {
			t.Fatalf("%s %s: %v", rec.Name, rec.Options, err)
		}
		sum := sha256.Sum256([]byte(uuidAny.ReplaceAllString(string(c.JSON()), "<uuid>")))
		if hex.EncodeToString(sum[:]) != rec.Sha256 {
			t.Errorf("%s %s: the collection differs from the recording", rec.Name, rec.Options)
		}
		checked++
	}
	if checked != 25 {
		t.Fatalf("checked %d recordings, want 25", checked)
	}
}

func TestFromOpenAPI(t *testing.T) {
	doc, err := os.ReadFile("testdata/petstore.yaml")
	if err != nil {
		t.Fatal(err)
	}
	a, err := FromOpenAPI(doc, ConvertOptions{Seed: "s"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := FromOpenAPI(doc, ConvertOptions{Seed: "s"})
	if !bytes.Equal(a.JSON(), b.JSON()) {
		t.Fatal("a seeded conversion does not repeat")
	}
	c, _ := FromOpenAPI(doc, ConvertOptions{Seed: "t"})
	if bytes.Equal(a.JSON(), c.JSON()) {
		t.Fatal("other seeds give the same collection")
	}
	if a.Name() != "Swagger Petstore" {
		t.Fatal(a.Name())
	}
	if _, err := FromOpenAPI(doc, ConvertOptions{StackLimit: 3, IndentCharacter: "tab"}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []ConvertOptions{{FolderStrategy: "x"}, {RequestNameSource: "x"}, {ParametersResolution: "x"}, {PreferredRequestBodyType: "x"}, {IndentCharacter: "x"}} {
		if _, err := FromOpenAPI(doc, o); err == nil || !strings.Contains(err.Error(), "must be one of") {
			t.Errorf("%+v: %v", o, err)
		}
	}
	_, err = FromOpenAPI([]byte(`{"openapi":"3.0.0"}`), ConvertOptions{})
	var ce *ConvertError
	if !errors.As(err, &ce) || ce.Message == "" {
		t.Fatalf("%v", err)
	}
}

// TestRoundTrip mocks an OpenAPI document as a Postman mock server: the converted
// collection's examples answer.
func TestRoundTrip(t *testing.T) {
	doc, _ := os.ReadFile("testdata/petstore.yaml")
	c, err := FromOpenAPI(doc, ConvertOptions{Seed: "s"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := NewPostmanMock(c, MockOptions{Seed: "s"})
	if err != nil {
		t.Fatal(err)
	}
	srv := mock.NewServer(Handlers("http://petstore.swagger.io/", m)...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client := srv.Client()
	res, err := client.Post("http://petstore.swagger.io/v1/pets", "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 201 && res.StatusCode != 200 {
		t.Fatalf("%d", res.StatusCode)
	}
	res.Body.Close()
	// Handlers strips the base URL's path.
	srv2 := mock.NewServer(Handlers("http://api.test/base", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.URL.Path)
	}))...)
	if err := srv2.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv2.Close()
	for target, want := range map[string]string{"http://api.test/base/x/y": "/x/y", "http://api.test/base/": "/"} {
		res, err := srv2.Client().Get(target)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != want {
			t.Errorf("%s: %s", target, b)
		}
	}
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/pets", nil))
	if rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
}
