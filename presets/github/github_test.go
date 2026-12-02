package github

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mock"
	"mock/internal/jsonv"
)

func TestScenarios(t *testing.T) {
	names := Scenarios()
	if len(names) != 22 {
		t.Fatalf("%d scenarios: %v", len(names), names)
	}
	if _, err := Fixtures("nope"); err == nil {
		t.Error("unknown scenario")
	}
	if _, err := ParseFixtures([]byte("{")); err == nil {
		t.Error("invalid JSON")
	}
	if _, err := ParseFixtures([]byte(`{"scope":1}`)); err == nil {
		t.Error("not a list")
	}
}

// fixtureRequest is the request a fixture was recorded for.
func fixtureRequest(t *testing.T, f *Fixture) *http.Request {
	t.Helper()
	var body string
	switch b := f.Body.(type) {
	case string:
		body = b
	case nil:
	default:
		body, _ = jsonv.Stringify(b)
	}
	req, err := http.NewRequest(strings.ToUpper(f.Method), strings.TrimSuffix(strings.TrimSuffix(f.Scope, ":443"), ":80")+f.Path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if f.ReqHeaders != nil {
		for _, k := range f.ReqHeaders.Keys() {
			if k == "host" || k == "content-length" {
				continue
			}
			req.Header.Set(k, jsonv.ToString(f.ReqHeaders.Value(k)))
		}
	}
	return req
}

func responseBody(f *Fixture) []byte {
	switch b := f.Response.(type) {
	case string:
		if f.ResponseIsBinary {
			out, _ := hex.DecodeString(b)
			return out
		}
		return []byte(b)
	case nil:
		return nil
	default:
		s, _ := jsonv.Stringify(b)
		return []byte(s)
	}
}

// Every scenario plays through Handlers in front of an http.Client.
func TestMockHandlersPlayScenarios(t *testing.T) {
	for _, name := range Scenarios() {
		t.Run(name, func(t *testing.T) {
			fixtures, err := Fixtures(name)
			if err != nil {
				t.Fatal(err)
			}
			m := NewMock(fixtures, nil)
			srv := mock.NewServer(m.Handlers()...)
			if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			client := srv.Client()
			client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			for i, f := range fixtures {
				resp, err := client.Do(fixtureRequest(t, f))
				if err != nil {
					t.Fatalf("%d: %v", i, err)
				}
				got, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if resp.StatusCode != f.Status {
					t.Errorf("%d: %s %s: status %d, want %d", i, f.Method, f.Path, resp.StatusCode, f.Status)
				}
				if f.Status != 304 && !bytes.Equal(got, responseBody(f)) {
					t.Errorf("%d: body %.200s", i, got)
				}
			}
			if err := m.Done(); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestMockPendingAndNoMatch(t *testing.T) {
	fixtures, _ := Fixtures("get-repository")
	m := NewMock(fixtures, nil)
	if m.IsDone() || len(m.Pending()) != len(fixtures) {
		t.Fatal(m.Pending())
	}
	err := m.Done()
	if err == nil || !strings.HasPrefix(err.Error(), "Mocks not yet satisfied:\nGET https://api.github.com:443/repos/octokit-fixture-org/hello-world") {
		t.Fatal(err)
	}
	srv := mock.NewServer(m.Handlers()...)
	srv.Fallback = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("fell through") })
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	// Without the recorded headers the fixture does not match.
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/octokit-fixture-org/hello-world", nil)
	if resp, err := srv.Client().Do(req); err == nil || !strings.Contains(err.Error(), "fell through") {
		t.Error(resp, err)
	}
	if len(m.Pending()) != len(fixtures) {
		t.Error("consumed")
	}
}

func TestMatchBody(t *testing.T) {
	cases := []struct {
		ct   string
		spec any
		body string
		want bool
	}{
		{"", "", "", true},
		{"", "a\r\nb", "ab", true},
		{"", "a", "b", false},
		{"application/json", jsonv.FromPairs(jsonv.Pair{Key: "a", Value: float64(1)}), `{"a":1}`, true},
		{"application/json", jsonv.FromPairs(jsonv.Pair{Key: "a", Value: float64(1)}), `{"a":2}`, false},
		{"application/json", []any{"x"}, `["x"]`, true},
		{"application/x-www-form-urlencoded", jsonv.FromPairs(jsonv.Pair{Key: "a", Value: float64(1)}), `a=1`, true},
		{"application/x-www-form-urlencoded", jsonv.FromPairs(jsonv.Pair{Key: "a", Value: "2"}), `a=1`, false},
	}
	for i, c := range cases {
		if got := matchBody(c.ct, c.spec, c.body); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
	if !dataEqual([]any{1.0, "a"}, []any{1.0, "a"}) || dataEqual([]any{1.0}, []any{1.0, 2.0}) || dataEqual("a", 1.0) {
		t.Error("dataEqual")
	}
	q := parseQuery("a=1&a=2&b=&c")
	if len(q["a"]) != 2 || q.Get("b") != "" || !q.Has("c") {
		t.Error(q)
	}
	if normalizeOrigin("http://x") != "http://x:80" || normalizeOrigin("https://x:8443") != "https://x:8443" {
		t.Error("normalizeOrigin")
	}
	if s, ok := stringValues([]any{1.0, jsonv.FromPairs(jsonv.Pair{Key: "a", Value: true})}).([]any); !ok || s[0] != "1" || s[1].(*jsonv.Object).Value("a") != "true" {
		t.Error(s)
	}
}

func get(t *testing.T, h http.Handler, method, target string, header map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestServerTTLAndLog(t *testing.T) {
	var mu sync.Mutex
	var logs []string
	srv := NewServer(Options{TTL: 20 * time.Millisecond, Logf: func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		logs = append(logs, f)
	}})
	req := httptest.NewRequest("POST", "/fixtures", strings.NewReader(`{"scenario":"get-repository"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 201 {
		t.Fatal(rec.Body.String())
	}
	v, _ := jsonv.Parse(rec.Body.String())
	id := jsonv.ToString(v.(*jsonv.Object).Value("id"))
	if len(id) < 5 || !strings.HasSuffix(jsonv.ToString(v.(*jsonv.Object).Value("url")), "/api.github.com/"+id) {
		t.Error(rec.Body.String())
	}
	for i := 0; i < 100 && srv.get(id) != nil; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.get(id) != nil {
		t.Fatal("not expired")
	}
	mu.Lock()
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "Deleted fixtures") {
		t.Error(logs)
	}
	mu.Unlock()
	if rec := get(t, srv, "HEAD", "/ping", nil); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Error(rec.Code, rec.Body.String())
	}
	if rec := get(t, srv, "OPTIONS", "/ping", nil); rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Headers") != "" {
		t.Error(rec.Code, rec.Header())
	}
	if rec := get(t, srv, "HEAD", "/nope", nil); rec.Code != 404 || rec.Body.Len() != 0 {
		t.Error(rec.Code)
	}
	// Not JSON: the scenario is undefined.
	if rec := get(t, srv, "POST", "/fixtures", nil); rec.Code != 400 || !strings.Contains(rec.Body.String(), `Scenario \"undefined\" not found`) {
		t.Error(rec.Body.String())
	}
	for _, body := range []string{"", "[1]", "1"} {
		req := httptest.NewRequest("POST", "/fixtures", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/vnd.api+json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Error(body, rec.Code)
		}
	}
}

func TestServerCustomFixtures(t *testing.T) {
	fixtures, err := ParseFixtures([]byte(`[{"scope":"http://example.com:80","method":"post","path":"/things?b=2&a=1","body":{"x":[1,2]},"reqheaders":{"accept":"*/*"},"status":200,"response":"plain https://example.com/a text","rawHeaders":["content-type","text/plain"]}]`))
	if err != nil {
		t.Fatal(err)
	}
	var logs []string
	srv := NewServer(Options{FixturesURL: "http://fx.test", Fixtures: map[string][]*Fixture{"custom": fixtures},
		Logf: func(f string, a ...any) { logs = append(logs, f) }, newID: func() string { return "abc" }})
	req := httptest.NewRequest("POST", "/fixtures", strings.NewReader(`{"scenario":"custom"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Body.String() != `{"id":"abc","url":"http://fx.test/example.com/abc"}` {
		t.Fatal(rec.Body.String())
	}
	req = httptest.NewRequest("POST", "/example.com/abc/things?a=1&b=2", strings.NewReader(`{"x":[1,2]}`))
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 || rec.Body.String() != "plain http://fx.test/example.com/abc/a text" || rec.Header().Get("Content-Length") != "43" {
		t.Fatal(rec.Code, rec.Header(), rec.Body.String())
	}
	if srv.get("abc") != nil || len(logs) != 1 {
		t.Error("not removed", logs)
	}
}

func TestGlobFixtures(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile("scenarios/get-repository.json")
	_ = os.MkdirAll(filepath.Join(dir, "a", "get-root"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "a", "get-root", "normalized-fixture.json"), data, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "plain.json"), data, 0o644)
	_ = os.WriteFile(filepath.Join(dir, "skip.txt"), data, 0o644)
	got, err := GlobFixtures(filepath.Join(dir, "**", "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["get-root"] == nil || got["plain"] == nil {
		t.Error(got)
	}
	got, err = GlobFixtures(filepath.Join(dir, "plain.json"))
	if err != nil || len(got) != 1 {
		t.Error(got, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o644)
	if _, err := GlobFixtures(filepath.Join(dir, "*.json")); err == nil {
		t.Error("bad fixture")
	}
	if globMatch([]string{"a", "b"}, []string{"a"}) || !globMatch([]string{"**"}, nil) {
		t.Error("globMatch")
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestCLI(t *testing.T) {
	dir := t.TempDir()
	data, _ := os.ReadFile("scenarios/get-repository.json")
	_ = os.WriteFile(filepath.Join(dir, "only.json"), data, 0o644)
	t.Setenv("FIXTURES_URL", "http://fixtures.test")
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- CLI(ctx, []string{"--port", "0", "--log-level", "debug", "--fixtures", filepath.Join(dir, "*.json")}, &out, io.Discard)
	}()
	var base string
	for i := 0; i < 500 && base == ""; i++ {
		time.Sleep(10 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "🌐  "); ok {
			base, _, _ = strings.Cut(rest, "\n")
		}
	}
	if base == "" {
		t.Fatal(out.String())
	}
	resp, err := http.Post(base+"/fixtures", "application/json", strings.NewReader(`{"scenario":"only"}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 201 || !strings.Contains(string(body), `"url":"http://fixtures.test/api.github.com/`) {
		t.Error(resp.StatusCode, string(body))
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	if err := CLI(context.Background(), []string{"--nope"}, io.Discard, io.Discard); err == nil {
		t.Error("flag")
	}
	if err := CLI(context.Background(), []string{"--help"}, io.Discard, io.Discard); err != nil {
		t.Error(err)
	}
	if err := CLI(context.Background(), []string{"--fixtures", filepath.Join(dir, "missing", "*.json")}, io.Discard, io.Discard); err == nil {
		t.Error("missing dir")
	}
	t.Setenv("PORT", "x")
	if envInt("PORT", 7) != 7 || envString("NOPE_NOT_SET", "d") != "d" {
		t.Error("env")
	}
	if err := CLI(context.Background(), []string{"--port", "-1"}, io.Discard, io.Discard); err == nil {
		t.Error("listen")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
