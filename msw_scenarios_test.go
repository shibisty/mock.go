package mock

// Ports of MSW's tests in test/msw-api/setup-server/scenarios (HTTP; the WebSocket ones
// come with WebSocket support).

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMSWExceptionHandling(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	n.srv.Logger = discardLogger()
	const file = "test/msw-api/setup-server/scenarios/exception-handling.node.test.ts > "
	expect500 := func() {
		t.Helper()
		r := n.fetch("GET", "http://localhost/resource", nil)
		body := readBody(t, r)
		if r.Status != "500 Unhandled Exception" || !strings.HasPrefix(body, `{"name":"Error","message":"Resolver error","stack":`) {
			t.Errorf("%s %s", r.Status, body)
		}
	}
	n.mswTest(file+"treats unhandled exceptions in request handlers as 500 error responses", func() {
		n.srv.Use(Get("http://localhost/resource", func(*Context) *Response { panic(errors.New("Resolver error")) }))
		expect500()
	})
	n.mswTest(file+"short-circuits on the unhandled exception in multiple matching request handlers", func() {
		n.srv.Use(
			Get("http://localhost/resource", func(*Context) *Response { panic(errors.New("Resolver error")) }),
			Get("http://localhost/resource", func(*Context) *Response { return Text("mocked") }),
		)
		expect500()
	})
}

func TestMSWUnhandledRequests(t *testing.T) {
	const dir = "test/msw-api/setup-server/scenarios/on-unhandled-request/"
	message := func(kind, method, url string) string {
		return "[mock] " + kind + ": intercepted a request without a matching request handler:\n\n" +
			"  • " + method + " " + url + "\n\n" +
			"If you still wish to intercept this unhandled request, please create a request handler for it.\n" +
			"Read more: https://mswjs.io/docs/http/intercepting-requests\n"
	}

	t.Run("error", func(t *testing.T) {
		n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "error"})
		var logs bytes.Buffer
		n.srv.Logger = log.New(&logs, "", 0)
		n.srv.Fallback = refuse{}
		n.mswTest(dir+`error.node.test.ts > errors on unhandled request when using the "error" strategy`, func() {
			s := routeServer(t, map[string]http.HandlerFunc{"GET /user": statusRoute(200)})
			n.srv.Use(Get(s.URL+"/user", func(*Context) *Response { return JSON(map[string]bool{"mocked": true}) }))
			err := n.fetchErr("GET", s.URL+"/", nil)
			if err == nil || !strings.Contains(err.Error(), `Cannot bypass a request when using the "error" strategy`) {
				t.Errorf("error %v", err)
			}
			if want := message("Error", "GET", s.URL+"/"); logs.String() != want {
				t.Errorf("logs %q, want %q", logs.String(), want)
			}
		})
		for _, name := range []string{"explicitly", "implicitly"} {
			path := map[string]string{"explicitly": "/explicit-return", "implicitly": "/implicit-return"}[name]
			n.mswTest(dir+"error.node.test.ts > does not error on request which handler "+name+" returns no mocked response", func() {
				logs.Reset()
				s := routeServer(t, map[string]http.HandlerFunc{"POST " + path: statusRoute(500)})
				n.srv.Fallback = nil
				defer func() { n.srv.Fallback = refuse{} }()
				n.srv.Use(Post(s.URL+path, func(*Context) *Response { return nil }))
				readBody(t, n.fetch("POST", s.URL+path, nil))
				if logs.Len() != 0 {
					t.Errorf("logs %q", logs.String())
				}
			})
		}
		n.mswTest(dir+`error.node.test.ts > ignores common static assets when using the "error" strategy`, func() {
			logs.Reset()
			_ = n.fetchErr("GET", "http://localhost:3000/styles/main.css", nil)
			if logs.Len() != 0 {
				t.Errorf("logs %q", logs.String())
			}
		})
	})

	t.Run("warn", func(t *testing.T) {
		n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "warn"})
		var logs bytes.Buffer
		n.srv.Logger = log.New(&logs, "", 0)
		n.srv.Fallback = refuse{}
		n.mswTest(dir+`warn.node.test.ts > warns on unhandled request when using the "warn" strategy`, func() {
			_ = n.fetchErr("GET", "http://localhost:3000/user", nil)
			if want := message("Warning", "GET", "http://localhost:3000/user"); logs.String() != want {
				t.Errorf("logs %q, want %q", logs.String(), want)
			}
		})
		n.mswTest(dir+`warn.node.test.ts > ignores common static assets when using the "warn" strategy`, func() {
			logs.Reset()
			_ = n.fetchErr("GET", "http://localhost:3000/styles/main.css", nil)
			if logs.Len() != 0 {
				t.Errorf("logs %q", logs.String())
			}
		})
	})

	t.Run("bypass", func(t *testing.T) {
		n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "bypass"})
		var logs bytes.Buffer
		n.srv.Logger = log.New(&logs, "", 0)
		n.mswTest(dir+"bypass.node.test.ts > bypasses unhandled requests", func() {
			s := routeServer(t, map[string]http.HandlerFunc{"GET /resource": func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("original-response"))
			}})
			if got := readBody(t, n.fetch("GET", s.URL+"/resource", nil)); got != "original-response" || logs.Len() != 0 {
				t.Errorf("%q %q", got, logs.String())
			}
		})
	})

	t.Run("callback throws", func(t *testing.T) {
		n := defineTestNetwork(t, []Handler{
			Get("https://test.mswjs.io/user", func(*Context) *Response { return JSON(map[string]string{"firstName": "John"}) }),
		}, ListenOptions{OnUnhandledRequest: UnhandledFunc(func(r *http.Request, _ UnhandledDefaults) error {
			u, _ := whatwgURL(r)
			return errors.New("Custom error for " + r.Method + " " + u.Href())
		})})
		n.srv.Logger = discardLogger()
		n.mswTest(dir+`callback-throws.node.test.ts > handles exceptions in "onUnhandledFrame" callback as 500 responses`, func() {
			r := n.fetch("GET", "https://example.com", nil)
			body := readBody(t, r)
			if r.Status != "500 Unhandled Exception" || !strings.HasPrefix(body, `{"name":"Error","message":"Custom error for GET https://example.com/"`) {
				t.Errorf("%s %s", r.Status, body)
			}
		})
	})
}

func TestMSWScenarios(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("http://test.mswjs.io", func(*Context) *Response {
			return JSON(struct {
				FirstName string `json:"firstName"`
				Age       int    `json:"age"`
			}{"John", 32}, Init{Status: 401, Header: http.Header{"X-Header": {"yes"}}})
		}),
		Post("https://test.mswjs.io", func(c *Context) *Response {
			b, _ := readAll(c.Request)
			return JSON(json.RawMessage(b), Init{Status: 403, Header: http.Header{"X-Header": {"yes"}}})
		}),
	}, ListenOptions{})
	const dir = "test/msw-api/setup-server/scenarios/"
	n.mswTest(dir+"fetch.node.test.ts > returns a mocked response to a GET request using fetch", func() {
		r := n.fetch("GET", "http://test.mswjs.io", nil)
		if got := readBody(t, r); r.StatusCode != 401 || r.Header.Get("X-Header") != "yes" || got != `{"firstName":"John","age":32}` {
			t.Error(r.StatusCode, got)
		}
	})
	n.mswTest(dir+"fetch.node.test.ts > returns a mocked response to a POST request using fetch", func() {
		r := n.fetch("POST", "https://test.mswjs.io", strings.NewReader(`{"payload":"info"}`), "Content-Type", "application/json")
		if got := readBody(t, r); r.StatusCode != 403 || got != `{"payload":"info"}` {
			t.Error(r.StatusCode, got)
		}
	})

	m := defineTestNetwork(t, nil, ListenOptions{})
	for _, name := range []string{`returns a mocked response to an "http.get" request`, `returns a mocked response to an "http.request" request`} {
		m.mswTest(dir+"http.node.test.ts > "+name, func() {
			s := routeServer(t, map[string]http.HandlerFunc{"GET /resource": statusRoute(500)})
			m.srv.Use(Get(s.URL+"/resource", func(*Context) *Response {
				return JSON(map[string]string{"firstName": "John"}, Init{Status: 401, Header: http.Header{"x-header": {"yes"}}})
			}))
			r := m.fetch("GET", s.URL+"/resource", nil)
			if got := readBody(t, r); r.StatusCode != 401 || got != `{"firstName":"John"}` || r.Header.Get("X-Header") != "yes" {
				t.Error(r.StatusCode, got)
			}
		})
	}
	m.mswTest(dir+"cookies-request.node.test.ts > exposes request cookies", func() {
		s := httptest.NewTLSServer(http.NotFoundHandler())
		defer s.Close()
		m.srv.Use(Get(s.URL+"/user", func(c *Context) *Response { return JSON(map[string]any{"cookies": c.Cookies}) }))
		r := m.fetch("GET", s.URL+"/user", nil, "Cookie", "auth-token=abc-123")
		if got := readBody(t, r); got != `{"cookies":{"auth-token":"abc-123"}}` {
			t.Error(got)
		}
	}, exchangeOptions{})

	k := defineTestNetwork(t, []Handler{
		Get("http://test.mswjs.io/me", func(*Context) *Response {
			return NewResponse(`{"username":"john.maverick","balance":1597928668063727616}`, Init{Header: http.Header{"Content-Tpye": {"application/json"}}})
		}),
	}, ListenOptions{})
	k.mswTest(dir+"custom-transformers.node.test.ts > uses custom response transformer to stringify response body", func() {
		if got := readBody(t, k.fetch("GET", "http://test.mswjs.io/me", nil)); got != `{"username":"john.maverick","balance":1597928668063727616}` {
			t.Error(got)
		}
	})

	rel := defineTestNetwork(t, []Handler{
		Get("/books", func(*Context) *Response { return JSON([]int{1, 2, 3}) }),
		Get("https://api.backend.com/path", func(*Context) *Response { return JSON(map[string]bool{"success": true}) }),
	}, ListenOptions{})
	rel.mswTest(dir+"relative-url.node.test.ts > tolerates relative request handlers on the server", func() {
		if got := readBody(t, rel.fetch("GET", "https://api.backend.com/path", nil)); got != `{"success":true}` {
			t.Error(got)
		}
	})
}

func readAll(r *http.Request) ([]byte, error) { return io.ReadAll(r.Body) }
