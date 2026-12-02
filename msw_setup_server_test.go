package mock

// Ports of MSW's tests in test/msw-api/setup-server.

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

// routeServer is a per-test HTTP server (createTestHttpServer).
func routeServer(t *testing.T, routes map[string]http.HandlerFunc) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	for pattern, h := range routes {
		mux.HandleFunc(pattern, h)
	}
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func statusRoute(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }
}

func TestMSWSetupServerUse(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	const file = "test/msw-api/setup-server/use.node.test.ts > "
	title := func(s string) Resolver {
		return func(*Context) *Response { return JSON(map[string]string{"title": s}) }
	}
	books := func() *httptest.Server {
		return routeServer(t, map[string]http.HandlerFunc{"GET /book/{id}": statusRoute(500), "POST /login": statusRoute(500)})
	}
	n.mswTest(file+"returns a mocked response from a runtime request handler upon match", func() {
		s := books()
		n.srv.Use(Get(s.URL+"/book/:bookId", title("Original title")))
		n.srv.Use(Post(s.URL+"/login", func(*Context) *Response { return JSON(map[string]bool{"accepted": true}) }))
		if got := readBody(t, n.fetch("POST", s.URL+"/login", nil)); got != `{"accepted":true}` {
			t.Error(got)
		}
		if got := readBody(t, n.fetch("GET", s.URL+"/book/abc-123", nil)); got != `{"title":"Original title"}` {
			t.Error(got)
		}
	})
	n.mswTest(file+"returns a mocked response from a persistent request handler override", func() {
		s := books()
		n.srv.Use(Get(s.URL+"/book/:bookId", title("Original title")))
		n.srv.Use(Get(s.URL+"/book/:bookId", title("Permanent override")))
		for i := 0; i < 2; i++ {
			if got := readBody(t, n.fetch("GET", s.URL+"/book/abc-123", nil)); got != `{"title":"Permanent override"}` {
				t.Error(got)
			}
		}
	})
	n.mswTest(file+"returns a mocked response from a one-time request handler override only upon first request match", func() {
		s := books()
		n.srv.Use(Get(s.URL+"/book/:bookId", title("Original title")))
		n.srv.Use(Get(s.URL+"/book/:bookId", title("One-time override"), Once()))
		if got := readBody(t, n.fetch("GET", s.URL+"/book/abc-123", nil)); got != `{"title":"One-time override"}` {
			t.Error(got)
		}
		if got := readBody(t, n.fetch("GET", s.URL+"/book/abc-123", nil)); got != `{"title":"Original title"}` {
			t.Error(got)
		}
	})
	n.mswTest(file+"returns a mocked response from a one-time request handler override only upon first request match with parallel requests", func() {
		s := books()
		n.srv.Use(Get(s.URL+"/book/:bookId", title("Original title")))
		n.srv.Use(Get(s.URL+"/book/:bookId", func(c *Context) *Response {
			return JSON(struct {
				Title  string `json:"title"`
				BookID string `json:"bookId"`
			}{"One-time override", c.Param("bookId")})
		}, Once()))
		var wg sync.WaitGroup
		bodies := make([]string, 2)
		for i := range bodies {
			wg.Add(1)
			go func(i int) { defer wg.Done(); bodies[i] = readBody(t, n.fetch("GET", s.URL+"/book/abc-123", nil)) }(i)
		}
		wg.Wait()
		one, original := 0, 0
		for _, b := range bodies {
			switch b {
			case `{"title":"One-time override","bookId":"abc-123"}`:
				one++
			case `{"title":"Original title"}`:
				original++
			}
		}
		if one != 1 || original != 1 {
			t.Errorf("bodies %q", bodies)
		}
	})
}

func TestMSWSetupServerResetRestore(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("http://localhost/books", func(*Context) *Response { return JSON(map[string]string{"title": "Original title"}) }),
	}, ListenOptions{OnUnhandledRequest: "warn"})
	n.srv.Fallback = refuse{}
	n.srv.Logger = discardLogger()
	const file = "test/msw-api/setup-server/reset-handlers.node.test.ts > "
	accepted := func() Handler {
		return Post("http://localhost/resource", func(*Context) *Response { return JSON(map[string]bool{"accepted": true}) })
	}
	n.mswTest(file+"removes all runtime request handlers when resetting without explicit next handlers", func() {
		n.srv.Use(accepted())
		if got := readBody(t, n.fetch("POST", "http://localhost/resource", nil)); got != `{"accepted":true}` {
			t.Error(got)
		}
		n.srv.ResetHandlers()
		if n.fetchErr("POST", "http://localhost/resource", nil) == nil {
			t.Error("request must not succeed")
		}
		if got := readBody(t, n.fetch("GET", "http://localhost/books", nil)); got != `{"title":"Original title"}` {
			t.Error(got)
		}
	})
	n.mswTest(file+"replaces all handlers with the explicit next runtime handlers upon reset", func() {
		n.srv.Use(accepted())
		n.srv.ResetHandlers(Get("http://localhost/numbers", func(*Context) *Response { return JSON([]int{1, 2, 3}) }))
		if n.fetchErr("POST", "http://localhost/resource", nil) == nil {
			t.Error("request must not succeed")
		}
		if n.fetchErr("GET", "http://localhost/books", nil) == nil {
			t.Error("request must not succeed")
		}
		if got := readBody(t, n.fetch("GET", "http://localhost/numbers", nil)); got != `[1,2,3]` {
			t.Error(got)
		}
	})
}

func TestMSWSetupServerRestore(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://test.mswjs.io/book/:bookId", func(*Context) *Response { return JSON(map[string]string{"title": "Original title"}) }),
	}, ListenOptions{})
	n.rec.events = nil
	fn := func() {
		n.srv.Use(Get("https://test.mswjs.io/book/:bookId", func(*Context) *Response {
			return JSON(map[string]string{"title": "Overridden title"})
		}, Once()))
		for _, want := range []string{"Overridden title", "Original title"} {
			if got := readBody(t, n.fetch("GET", "https://test.mswjs.io/book/abc-123", nil)); got != `{"title":"`+want+`"}` {
				t.Error(got)
			}
		}
		n.srv.RestoreHandlers()
		if got := readBody(t, n.fetch("GET", "https://test.mswjs.io/book/abc-123", nil)); got != `{"title":"Overridden title"}` {
			t.Error(got)
		}
	}
	fn()
	n.rec.check(t, "test/msw-api/setup-server/restore-handlers.node.test.ts > returns a mocked response from the used one-time request handler when restored")
}

func TestMSWLifeCycleListeners(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	user := func() *httptest.Server {
		s := routeServer(t, map[string]http.HandlerFunc{"GET /user": statusRoute(500)})
		n.srv.Use(Get(s.URL+"/user", func(*Context) *Response { return JSON(map[string]string{"firstName": "John"}) }))
		return s
	}
	n.mswTest("test/msw-api/setup-server/life-cycle-events/remove-listener.node.test.ts > removes a listener by the event name", func() {
		s := user()
		var start, end atomic.Int32
		removeStart := n.srv.On("request:start", func(Event) { start.Add(1) })
		removeEnd := n.srv.On("request:end", func(Event) { end.Add(1) })
		removeStart()
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		if start.Load() != 0 || end.Load() != 1 {
			t.Error(start.Load(), end.Load())
		}
		removeEnd()
	})

	const file = "test/msw-api/setup-server/life-cycle-events/remove-all-listeners.node.test.ts > "
	n.mswTest(file+"removes all listeners attached to the server instance", func() {
		s := user()
		var start, end atomic.Int32
		n.srv.On("request:start", func(Event) { start.Add(1) })
		n.srv.On("request:end", func(Event) { end.Add(1) })
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		if start.Load() != 1 || end.Load() != 1 {
			t.Error(start.Load(), end.Load())
		}
		n.srv.RemoveAllListeners()
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		if start.Load() != 1 || end.Load() != 1 {
			t.Error(start.Load(), end.Load())
		}
	})
	// The previous test removed every listener, MSW's recorder included, so MSW recorded
	// nothing for this one; it runs without a comparison.
	t.Run("removes all the listeners by the event name", func(t *testing.T) {
		s := user()
		var start, end atomic.Int32
		for i := 0; i < 3; i++ {
			n.srv.On("request:start", func(Event) { start.Add(1) })
		}
		n.srv.On("request:end", func(Event) { end.Add(1) })
		n.srv.RemoveAllListeners("request:start")
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		if start.Load() != 0 || end.Load() != 1 {
			t.Error(start.Load(), end.Load())
		}
	})
}

// The boundary tests run concurrently in MSW (test.concurrent), so their recordings cannot
// be told apart by test name; they are ported without a comparison.
func TestMSWBoundary(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("https://example.com", func(*Context) *Response { return JSON(map[string]string{"name": "John"}) }),
	}, ListenOptions{})
	get := func(b *Boundary, want string) {
		t.Helper()
		if got := readBody(t, n.fetchCtx(b, "GET", "https://example.com")); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	override := func(key string) Handler {
		return Get("https://example.com", func(*Context) *Response { return JSON(map[string]bool{key: true}) })
	}
	t.Run("treats higher scope handlers as initial handlers", func(t *testing.T) {
		t.Parallel()
		b := n.srv.Boundary()
		get(b, `{"name":"John"}`)
		b.Use(override("override"))
		get(b, `{"override":true}`)
	})
	t.Run("resets the runtime handlers to the initial handlers", func(t *testing.T) {
		t.Parallel()
		b := n.srv.Boundary()
		b.Use(override("override"))
		get(b, `{"override":true}`)
		b.ResetHandlers()
		get(b, `{"name":"John"}`)
	})
	t.Run("treats the higher boundary handlers as initial handlers for nested boundary", func(t *testing.T) {
		t.Parallel()
		b := n.srv.Boundary()
		b.Use(override("override"))
		nested := b.Boundary()
		get(nested, `{"override":true}`)
		nested.ResetHandlers()
		get(nested, `{"override":true}`)
		nested.Use(override("nested"))
		get(nested, `{"nested":true}`)
		get(b, `{"override":true}`)
	})
	t.Run("a boundary does not affect requests outside it", func(t *testing.T) {
		b := n.srv.Boundary()
		b.Use(override("override"))
		if got := readBody(t, n.fetch("GET", "https://example.com", nil)); got != `{"name":"John"}` {
			t.Error(got)
		}
		if got := readBody(t, mustDo(t, b.Client(), "https://example.com")); got != `{"override":true}` {
			t.Error(got)
		}
		if len(b.ListHandlers()) != 2 || len(n.srv.ListHandlers()) != 1 {
			t.Error(len(b.ListHandlers()), len(n.srv.ListHandlers()))
		}
		b.RestoreHandlers()
	})
}

func mustDo(t *testing.T, c *http.Client, url string) *http.Response {
	t.Helper()
	r, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMSWLifeCycleEvents(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "warn"})
	n.srv.Logger = discardLogger()
	const file = "test/msw-api/setup-server/life-cycle-events/on.node.test.ts > "
	spy := func() (*[]string, func()) {
		var mu sync.Mutex
		var seq []string
		remove := n.srv.On("*", func(e Event) {
			mu.Lock()
			defer mu.Unlock()
			desc := e.Type + " " + e.Request.Method
			if e.Response != nil {
				desc += " " + e.Response.Status + " " + readBody(t, e.Response)
			}
			if e.Error != nil {
				desc += " " + e.Error.Error()
			}
			seq = append(seq, desc)
		})
		return &seq, remove
	}
	expectSeq := func(got *[]string, want ...string) {
		t.Helper()
		if len(*got) != len(want) {
			t.Errorf("events %q, want %q", *got, want)
			return
		}
		for i := range want {
			if (*got)[i] != want[i] {
				t.Errorf("event %d = %q, want %q", i, (*got)[i], want[i])
			}
		}
	}
	n.mswTest(file+"emits events for a handled request and mocked response", func() {
		s := routeServer(t, map[string]http.HandlerFunc{"GET /user": statusRoute(500)})
		n.srv.Use(Get(s.URL+"/user", func(*Context) *Response { return Text("response-body") }))
		seq, remove := spy()
		defer remove()
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		expectSeq(seq, "request:start GET", "request:match GET", "request:end GET", "response:mocked GET 200 OK response-body")
	})
	n.mswTest(file+"emits events for a handled request with no response", func() {
		s := routeServer(t, map[string]http.HandlerFunc{"POST /no-response": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("original-response"))
		}})
		n.srv.Use(Post(s.URL+"/no-response", func(*Context) *Response { return nil }))
		seq, remove := spy()
		defer remove()
		readBody(t, n.fetch("POST", s.URL+"/no-response", nil))
		expectSeq(seq, "request:start POST", "request:match POST", "request:end POST", "response:bypass POST 200 OK original-response")
	})
	n.mswTest(file+"emits events for an unhandled request", func() {
		s := routeServer(t, map[string]http.HandlerFunc{"GET /unknown-route": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("majestic-unknown"))
		}})
		seq, remove := spy()
		defer remove()
		readBody(t, n.fetch("GET", s.URL+"/unknown-route", nil))
		expectSeq(seq, "request:start GET", "request:unhandled GET", "request:end GET", "response:bypass GET 200 OK majestic-unknown")
	})
	n.mswTest(file+"emits unhandled exceptions in the request handler", func() {
		s := routeServer(t, map[string]http.HandlerFunc{})
		n.srv.Use(Get(s.URL+"/unhandled-exception", func(*Context) *Response { panic(errorString("Unhandled resolver error")) }))
		seq, remove := spy()
		defer remove()
		readBody(t, n.fetch("GET", s.URL+"/unhandled-exception", nil))
		if len(*seq) != 3 || (*seq)[1] != "unhandledException GET Unhandled resolver error" || (*seq)[2][:len("response:mocked GET 500 Unhandled Exception")] != "response:mocked GET 500 Unhandled Exception" {
			t.Errorf("events %q", *seq)
		}
	})
	// MSW records nothing for this test: the server is stopped.
	t.Run("stops emitting events once the server is stopped", func(t *testing.T) {
		s := routeServer(t, map[string]http.HandlerFunc{"GET /user": statusRoute(500)})
		n.srv.Use(Get(s.URL+"/user", func(*Context) *Response { return Text("response-body") }))
		seq, remove := spy()
		defer remove()
		n.srv.Close()
		readBody(t, n.fetch("GET", s.URL+"/user", nil))
		if len(*seq) != 0 {
			t.Errorf("events %q", *seq)
		}
		_ = n.srv.Listen(ListenOptions{OnUnhandledRequest: "warn"})
	})
}

type errorString string

func (e errorString) Error() string { return string(e) }
