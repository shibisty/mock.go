package mock

// Ports of @mswjs/http-middleware's test/create-server.test.ts and
// test/express/middleware.test.ts.

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, method, url string) (*http.Response, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, nil)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

func TestHTTPServer(t *testing.T) {
	var finalized bool
	ts := httptest.NewServer(NewHTTPServer(
		Get("/user", func(*Context) *Response {
			return JSON(map[string]string{"firstName": "John"}, Init{Header: http.Header{"X-My-Header": {"value"}}})
		}),
		Post("/users", func(*Context) *Response { return NewResponse(nil, Init{Status: 204}) }),
		Get("/error", func(*Context) *Response { panic(errors.New("Something went wrong.")) }),
		Get("/stream", func(c *Context) *Response {
			c.Finalize(func() { finalized = true })
			return FetchResponse(strings.NewReader("chunk"), Init{Header: http.Header{"Content-Type": {"text/plain"}}})
		}),
		Get("/passthrough", func(*Context) *Response { return Passthrough() }),
		Get("/broken", func(*Context) *Response { return NetworkError() }),
		Get("https://other.example.com/absolute", func(*Context) *Response { return Text("no") }),
		Get("/echo", func(c *Context) *Response { return Text(c.Request.URL.String()) }),
	))
	defer ts.Close()

	t.Run("returns the mocked response for a matching request", func(t *testing.T) {
		resp, body := get(t, "GET", ts.URL+"/user")
		if resp.StatusCode != 200 || resp.Header.Get("X-My-Header") != "value" || body != `{"firstName":"John"}` {
			t.Errorf("%d %v %s", resp.StatusCode, resp.Header, body)
		}
	})
	t.Run("returns the mocked 204 with empty body", func(t *testing.T) {
		resp, body := get(t, "POST", ts.URL+"/users")
		if resp.StatusCode != 204 || body != "" {
			t.Errorf("%d %s", resp.StatusCode, body)
		}
	})
	t.Run("returns 404 given no matching request handler", func(t *testing.T) {
		for _, path := range []string{"/unknown", "/passthrough", "/absolute"} {
			resp, body := get(t, "GET", ts.URL+path)
			if resp.StatusCode != 404 || body != `{"error":"Mock not found"}` || resp.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s: %d %s", path, resp.StatusCode, body)
			}
		}
	})
	t.Run("returns 500 when a request handler throws", func(t *testing.T) {
		resp, body := get(t, "GET", ts.URL+"/error")
		if resp.StatusCode != 500 || body != "Something went wrong." || resp.Header.Get("Content-Type") != "" {
			t.Errorf("%d %v %s", resp.StatusCode, resp.Header, body)
		}
	})
	t.Run("streams and finalizes", func(t *testing.T) {
		resp, body := get(t, "GET", ts.URL+"/stream")
		if resp.StatusCode != 200 || body != "chunk" || !finalized {
			t.Errorf("%d %s %v", resp.StatusCode, body, finalized)
		}
		// http.get does not match HEAD (as in MSW): the 404 goes out without a body.
		resp, body = get(t, "HEAD", ts.URL+"/user")
		if resp.StatusCode != 404 || body != "" {
			t.Errorf("HEAD: %d %s", resp.StatusCode, body)
		}
	})
	t.Run("drops the connection for a network error", func(t *testing.T) {
		req, _ := http.NewRequest("GET", ts.URL+"/broken", nil)
		if resp, err := http.DefaultTransport.RoundTrip(req); err == nil {
			resp.Body.Close()
			t.Error("expected the connection to fail")
		}
	})
	t.Run("gives resolvers an absolute URL", func(t *testing.T) {
		_, body := get(t, "GET", ts.URL+"/echo?x=1")
		if body != ts.URL+"/echo?x=1" {
			t.Errorf("%s", body)
		}
	})
}

func TestHTTPMiddleware(t *testing.T) {
	app := http.NewServeMux()
	app.HandleFunc("GET /book", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "book") })
	app.HandleFunc("GET /passthrough", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "original") })
	app.HandleFunc("POST /echo", func(w http.ResponseWriter, r *http.Request) { _, _ = io.Copy(w, r.Body) })
	mw := Middleware(
		Post("/users", func(*Context) *Response { return NewResponse(nil, Init{Status: 204}) }),
		Get("/error", func(*Context) *Response { panic(errors.New("Something went wrong.")) }),
		Get("/passthrough", func(*Context) *Response { return Passthrough() }),
		Post("/echo", func(c *Context) *Response {
			b, _ := io.ReadAll(c.Request.Body)
			if string(b) != "payload" {
				return Text("handler saw " + string(b))
			}
			return nil
		}),
		Get("/user", func(*Context) *Response {
			return JSON(map[string]string{"firstName": "John"}, Init{Header: http.Header{"X-My-Header": {"value"}}})
		}),
	)
	ts := httptest.NewServer(mw(app))
	defer ts.Close()

	resp, body := get(t, "GET", ts.URL+"/user")
	if resp.Header.Get("X-My-Header") != "value" || body != `{"firstName":"John"}` {
		t.Errorf("mocked: %v %s", resp.Header, body)
	}
	if resp, body = get(t, "POST", ts.URL+"/users"); resp.StatusCode != 204 || body != "" {
		t.Errorf("204: %d %s", resp.StatusCode, body)
	}
	if _, body = get(t, "GET", ts.URL+"/book"); body != "book" {
		t.Errorf("unhandled: %s", body)
	}
	if resp, body = get(t, "GET", ts.URL+"/passthrough"); resp.StatusCode != 200 || body != "original" {
		t.Errorf("passthrough: %d %s", resp.StatusCode, body)
	}
	if resp, _ = get(t, "GET", ts.URL+"/error"); resp.StatusCode != 500 {
		t.Errorf("error: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest("POST", ts.URL+"/echo", strings.NewReader("payload"))
	r, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	if string(b) != "payload" {
		t.Errorf("the next handler got %q", b)
	}
}
