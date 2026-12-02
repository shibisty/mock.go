package mock

// A Go version of MSW's test setup (test/setup/vitest.ts and vitest.setup.ts): a network
// of handlers listening with onUnhandledFrame "bypass", and the shared test server that
// passed-through requests reach. Ported tests use it to rerun MSW's tests in Go and compare
// the request life cycle with the recording.

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var (
	sharedServerOnce sync.Once
	sharedServer     *httptest.Server
)

// testServer returns the shared test server (vitest.setup.ts createSharedTestServer), for
// the routes the ported tests reach.
func testServer() *httptest.Server {
	sharedServerOnce.Do(func() {
		mux := http.NewServeMux()
		status := func(code int) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
		}
		jsonReply := func(code int, v any, headers map[string]string) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				for k, v := range headers {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(code)
				b, _ := json.Marshal(v)
				_, _ = w.Write(b)
			}
		}
		text := func(code int, body string) http.HandlerFunc {
			return func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
				w.WriteHeader(code)
				_, _ = io.WriteString(w, body)
			}
		}
		mux.HandleFunc("POST /analytics-bypass", status(200))
		mux.HandleFunc("POST /query/graphql", status(405))
		mux.HandleFunc("POST /mutation/graphql", status(405))
		mux.HandleFunc("POST /link-bypass/graphql", status(500))
		mux.HandleFunc("POST /login", status(404))
		mux.HandleFunc("GET /book/{id}", status(404))
		mux.HandleFunc("POST /irrelevant", status(404))
		mux.HandleFunc("POST /blog/article", status(404))
		mux.HandleFunc("GET /empty-posts", status(204))
		mux.HandleFunc("GET /cors", text(200, "hello"))
		mux.HandleFunc("GET /passthrough-resource", func(w http.ResponseWriter, r *http.Request) {
			for k, v := range r.Header {
				w.Header()[k] = v
			}
			_, _ = io.WriteString(w, "hello world")
		})
		mux.HandleFunc("POST /passthrough/user", jsonReply(200, map[string]string{"name": "John"}, map[string]string{"x-powered-by": "Express"}))
		for _, code := range []int{204, 205, 304} {
			mux.HandleFunc("POST /passthrough/status-"+itoa(code)+"/user", status(code))
		}
		mux.HandleFunc("POST /events/no-response", text(200, "original-response"))
		mux.HandleFunc("GET /events/unknown-route", text(404, "majestic-unknown"))
		mux.HandleFunc("GET /events/passthrough", text(200, "passthrough-response"))
		mux.HandleFunc("POST /events/bypass", text(200, "bypassed-response"))
		mux.HandleFunc("GET /user", jsonReply(200, map[string]string{"name": "The Octocat", "location": "San Francisco"}, nil))
		mux.HandleFunc("GET /repos/{owner}/{name}", func(w http.ResponseWriter, r *http.Request) {
			jsonReply(200, map[string]string{"name": r.PathValue("name")}, nil)(w, r)
		})
		mux.HandleFunc("GET /method/user", jsonReply(200, map[string]string{"uses": "original"}, map[string]string{"x-powered-by": "Express"}))
		mux.HandleFunc("POST /method/user", jsonReply(500, map[string]bool{"mocked": false}, nil))
		mux.HandleFunc("POST /search", jsonReply(200, map[string][]int{"results": {1, 2, 3}}, nil))
		mux.HandleFunc("GET /posts", jsonReply(200, map[string]int{"id": 101}, nil))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			for k, v := range r.Header {
				switch strings.ToLower(k) {
				case "content-length", "connection", "transfer-encoding":
					continue
				}
				w.Header()[k] = v
			}
			if w.Header().Get("Content-Type") == "" {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			}
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				_, _ = io.WriteString(w, "original-response")
				return
			}
			_, _ = io.Copy(w, r.Body)
		})
		sharedServer = httptest.NewServer(mux)
	})
	return sharedServer
}

func itoa(n int) string { return strconv.Itoa(n) }

// network is defineTestNetwork({handlers}): a listening server and a recorder.
type network struct {
	t   *testing.T
	srv *Server
	rec *recorder
}

// defineTestNetwork starts a server like MSW's test setup does: listening with
// onUnhandledFrame "bypass" unless options say otherwise.
func defineTestNetwork(t *testing.T, handlers []Handler, opts ...ListenOptions) *network {
	t.Helper()
	srv := NewServer(handlers...)
	o := ListenOptions{OnUnhandledRequest: "bypass"}
	if len(opts) > 0 {
		o = opts[0]
	}
	if err := srv.Listen(o); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return &network{t: t, srv: srv, rec: record(srv)}
}

// url resolves a path against the shared test server, as the "fetch" fixture does.
func (n *network) url(path string) string {
	if strings.Contains(path, "://") {
		return path
	}
	return testServer().URL + path
}

// newFetchRequest builds a request with the headers Node.js's fetch (undici) sends, so
// that handlers see what they see in MSW's tests.
func newFetchRequest(t *testing.T, method, url string, body io.Reader, headers ...string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "*")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("User-Agent", "node")
	req.Header.Set("Accept-Encoding", "gzip, deflate")
	if _, isString := body.(*strings.Reader); isString {
		req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return req
}

// fetch sends a request through the server.
func (n *network) fetch(method, path string, body io.Reader, headers ...string) *http.Response {
	n.t.Helper()
	req := newFetchRequest(n.t, method, n.url(path), body, headers...)
	var err error
	resp, err := n.srv.RoundTrip(req)
	if err != nil {
		n.t.Fatalf("%s %s: %v", method, path, err)
	}
	return resp
}

// fetchErr sends a request that is expected to fail.
func (n *network) fetchErr(method, path string, body io.Reader) error {
	n.t.Helper()
	req := newFetchRequest(n.t, method, n.url(path), body)
	resp, err := n.srv.RoundTrip(req)
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func readBody(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// mswTest runs a ported MSW test: fn sends the requests, and the server's events are
// compared with the recording of the MSW test named name.
func (n *network) mswTest(name string, fn func(), opts ...exchangeOptions) {
	n.t.Helper()
	n.srv.ResetHandlers()
	fn()
	n.rec.check(n.t, name, opts...)
}

// transportHeaders are request headers Go keeps outside http.Header (Host, Content-Length)
// or that only Node.js's HTTP client adds (Connection).
var transportHeaders = []string{"host", "content-length", "connection"}

// fetchCtx sends a request within a boundary.
func (n *network) fetchCtx(b *Boundary, method, url string) *http.Response {
	n.t.Helper()
	req := newFetchRequest(n.t, method, url, nil)
	resp, err := n.srv.RoundTrip(req.WithContext(b.Context(req.Context())))
	if err != nil {
		n.t.Fatal(err)
	}
	return resp
}

func discardLogger() *log.Logger { return log.New(io.Discard, "", 0) }
