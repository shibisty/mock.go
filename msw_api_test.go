package mock

// Ports of MSW's tests in test/msw-api (passthrough, network errors, delays).

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestMSWPassthrough(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "warn"})
	const file = "test/msw-api/passthrough.node.test.ts > "
	user := func() string {
		s := routeServer(t, map[string]http.HandlerFunc{"POST /user": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"John"}`))
		}})
		return s.URL + "/user"
	}
	expectJohn := func(url string) {
		t.Helper()
		if got := readBody(t, n.fetch("POST", url, nil)); got != `{"name":"John"}` {
			t.Error(got)
		}
	}
	n.mswTest(file+`performs request as-is when returning "req.passthrough" call in the resolver`, func() {
		url := user()
		n.srv.Use(Post(url, func(*Context) *Response { return Passthrough() }))
		expectJohn(url)
	})
	n.mswTest(file+`does not allow fall-through when returning "req.passthrough" call in the resolver`, func() {
		url := user()
		n.srv.Use(
			Post(url, func(*Context) *Response { return Passthrough() }),
			Post(url, func(*Context) *Response { return JSON(map[string]string{"name": "Kate"}) }),
		)
		expectJohn(url)
	})
	n.mswTest(file+"performs a request as-is if nothing was returned from the resolver", func() {
		url := user()
		n.srv.Use(Post(url, func(*Context) *Response { return nil }))
		expectJohn(url)
	})
	for _, code := range []int{204, 205, 304} {
		for _, mode := range []string{"nothing was returned from the resolver", "passthrough was returned from the resolver"} {
			n.mswTest(file+"performs a "+strconv.Itoa(code)+" request as-is if "+mode, func() {
				s := routeServer(t, map[string]http.HandlerFunc{"POST /code/{code}": func(w http.ResponseWriter, r *http.Request) {
					c, _ := strconv.Atoi(r.PathValue("code"))
					w.WriteHeader(c)
				}})
				url := s.URL + "/code/" + strconv.Itoa(code)
				var resolver Resolver = func(*Context) *Response { return nil }
				if mode != "nothing was returned from the resolver" {
					resolver = func(*Context) *Response { return Passthrough() }
				}
				n.srv.Use(Post(url, resolver))
				if r := n.fetch("POST", url, nil); r.StatusCode != code {
					t.Errorf("status %d", r.StatusCode)
				}
			})
		}
	}
}

func TestMSWNetworkError(t *testing.T) {
	n := defineTestNetwork(t, []Handler{
		Get("http://example.com/user", func(*Context) *Response { return NetworkError() }),
	}, ListenOptions{})
	if err := n.fetchErr("GET", "http://example.com/user", nil); err == nil {
		t.Error("expected a network error")
	}
	n.rec.check(t, "test/msw-api/response/network-error.node.test.ts > throws a network error when used with fetch")
}

func TestMSWDelay(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	const file = "test/msw-api/context/delay.node.test.ts > "
	timed := func(min time.Duration) {
		t.Helper()
		start := time.Now()
		r := n.fetch("GET", "http://localhost/user", nil)
		if elapsed := time.Since(start); elapsed < min {
			t.Errorf("responded after %v, want at least %v", elapsed, min)
		}
		if got := readBody(t, r); got != "john" {
			t.Error(got)
		}
	}
	n.mswTest(file+"uses explicit server response time", func() {
		n.srv.Use(Get("http://localhost/user", func(c *Context) *Response {
			_ = c.Delay(500 * time.Millisecond)
			return Text("john")
		}))
		timed(500 * time.Millisecond)
	})
	for _, name := range []string{"uses realistic server response time when no duration is provided", `uses realistic server response time when "real" mode is provided`} {
		n.mswTest(file+name, func() {
			n.srv.Use(Get("http://localhost/user", func(c *Context) *Response {
				_ = c.Delay()
				return Text("john")
			}))
			timed(5 * time.Millisecond)
		})
	}
}
