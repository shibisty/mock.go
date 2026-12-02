package mock

// Port of MSW's test/protocols/http/response/generator.node.test.ts.

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMSWGenerators(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{})
	const file = "test/protocols/http/response/generator.node.test.ts > "
	fetchJSON := func(url string, want string) {
		t.Helper()
		if got := readBody(t, n.fetch("GET", url, nil)); got != want {
			t.Errorf("GET %s = %s, want %s", url, got, want)
		}
	}
	weather := func(wait bool) GeneratorResolver {
		return func(c *Context, yield func(*Response) bool) *Response {
			if wait {
				_ = c.Delay(20 * time.Millisecond)
			}
			degree := 10
			for degree < 13 {
				degree++
				if !yield(JSON(degree)) {
					return nil
				}
			}
			degree++
			return JSON(degree)
		}
	}
	yieldStable := func(cleanup func()) GeneratorResolver {
		return func(c *Context, yield func(*Response) bool) *Response {
			if cleanup != nil {
				defer cleanup()
			}
			if !yield(JSON("Yield")) {
				return nil
			}
			return JSON("Stable")
		}
	}

	n.mswTest(file+"supports generator function as response resolver", func() {
		n.srv.Use(Get("http://localhost/weather", weather(false)))
		for _, want := range []string{"11", "12", "13", "14", "14"} {
			fetchJSON("http://localhost/weather", want)
		}
	})
	n.mswTest(file+"supports async generator function as response resolver", func() {
		n.srv.Use(Get("http://localhost/weather", weather(true)))
		for _, want := range []string{"11", "12", "13", "14", "14"} {
			fetchJSON("http://localhost/weather", want)
		}
	})
	n.mswTest(file+"supports generator function as one-time response resolver", func() {
		n.srv.Use(
			Get("http://localhost/weather", weather(false), Once()),
			Get("*", func(c *Context) *Response { return JSON("fallback") }),
		)
		for _, want := range []string{"11", "12", "13", "14", `"fallback"`, `"fallback"`} {
			fetchJSON("http://localhost/weather", want)
		}
	})
	n.mswTest(file+"resets the generator state after the handlers are reset", func() {
		n.srv.ResetHandlers(Get("http://localhost/resource", yieldStable(nil)))
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		n.srv.ResetHandlers()
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		n.srv.ResetHandlers(nil...)
	})
	n.srv.scope.initial = nil // the previous test replaced the initial handlers
	n.mswTest(file+"keeps the generator state of an outer handler after the handlers are reset in a boundary", func() {
		n.srv.Use(Get("http://localhost/resource", yieldStable(nil)))
		fetchJSON("http://localhost/resource", `"Yield"`)
		n.srv.Boundary().ResetHandlers()
		fetchJSON("http://localhost/resource", `"Stable"`)
	})
	n.mswTest(file+"resets the generator state of one-time handlers after the handlers are restored", func() {
		n.srv.Use(Get("http://localhost/resource", yieldStable(nil), Once()))
		b := n.srv.Boundary()
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		b.RestoreHandlers()
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
	})
	n.mswTest(file+"does nothing when restoring regular handlers", func() {
		n.srv.Use(Get("http://localhost/resource", yieldStable(nil)))
		b := n.srv.Boundary()
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		b.RestoreHandlers()
		fetchJSON("http://localhost/resource", `"Stable"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
	})
	for _, name := range []string{"calls generator cleanup", "calls async generator cleanup"} {
		n.mswTest(file+name, func() {
			var calls atomic.Int32
			n.srv.Use(Get("http://localhost/resource", yieldStable(func() { calls.Add(1) })))
			fetchJSON("http://localhost/resource", `"Yield"`)
			if calls.Load() != 0 {
				t.Error("cleanup ran too early")
			}
			fetchJSON("http://localhost/resource", `"Stable"`)
			fetchJSON("http://localhost/resource", `"Stable"`)
			if calls.Load() != 1 {
				t.Errorf("cleanup ran %d times", calls.Load())
			}
		})
	}
	n.mswTest(file+"forwards generator cleanup errors", func() {
		var logs bytes.Buffer
		n.srv.Logger = log.New(&logs, "", 0)
		defer func() { n.srv.Logger = nil }()
		n.srv.Use(Get("http://localhost/resource", yieldStable(func() { panic(errors.New("Reason")) })))
		fetchJSON("http://localhost/resource", `"Yield"`)
		r := n.fetch("GET", "http://localhost/resource", nil)
		body := readBody(t, r)
		if r.StatusCode != 500 || !strings.Contains(body, `"message":"Reason"`) {
			t.Errorf("%d %s", r.StatusCode, body)
		}
		if !strings.Contains(logs.String(), `[mock] Encountered an unhandled exception during the handler lookup for "GET http://localhost/resource"`) {
			t.Errorf("logs: %s", logs.String())
		}
	})
	n.mswTest(file+"calls generator cleanup when resetting a mid-flight generator", func() {
		var calls atomic.Int32
		n.srv.ResetHandlers(Get("http://localhost/resource", yieldStable(func() { calls.Add(1) })))
		fetchJSON("http://localhost/resource", `"Yield"`)
		if calls.Load() != 0 {
			t.Error("cleanup ran too early")
		}
		n.srv.ResetHandlers()
		if calls.Load() != 1 {
			t.Errorf("cleanup ran %d times", calls.Load())
		}
	})
	n.srv.scope.initial = nil
	n.mswTest(file+"does not call generator cleanup when resetting an exhausted generator", func() {
		var calls atomic.Int32
		n.srv.Use(Get("http://localhost/resource", yieldStable(func() { calls.Add(1) })))
		b := n.srv.Boundary()
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		b.ResetHandlers()
		if calls.Load() != 1 {
			t.Errorf("cleanup ran %d times", calls.Load())
		}
	})
	n.mswTest(file+"calls generator cleanup when a reset removes a mid-flight generator", func() {
		var calls atomic.Int32
		n.srv.Use(Get("http://localhost/resource", yieldStable(func() { calls.Add(1) })))
		fetchJSON("http://localhost/resource", `"Yield"`)
		n.srv.ResetHandlers()
		if calls.Load() != 1 {
			t.Errorf("cleanup ran %d times", calls.Load())
		}
	})
	n.mswTest(file+"keeps the generator state of an outer handler removed by a reset in a boundary", func() {
		n.srv.Use(Get("http://localhost/resource", yieldStable(nil)))
		fetchJSON("http://localhost/resource", `"Yield"`)
		b := n.srv.Boundary()
		b.ResetHandlers(Get("http://localhost/other", func(c *Context) *Response { return JSON("Other") }))
		r := n.fetchCtx(b, "GET", "http://localhost/other")
		if got := readBody(t, r); got != `"Other"` {
			t.Error(got)
		}
		fetchJSON("http://localhost/resource", `"Stable"`)
	})
	n.mswTest(file+"resets the generator state of a handler removed by a reset and used again", func() {
		handler := Get("http://localhost/resource", yieldStable(nil))
		n.srv.Use(handler)
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
		n.srv.ResetHandlers()
		n.srv.Use(handler)
		fetchJSON("http://localhost/resource", `"Yield"`)
		fetchJSON("http://localhost/resource", `"Stable"`)
	})
	n.mswTest(file+"reports a failing generator cleanup when resetting a mid-flight generator", func() {
		n.srv.ResetHandlers(Get("http://localhost/resource", yieldStable(func() { panic("Reason") })))
		fetchJSON("http://localhost/resource", `"Yield"`)
		n.srv.ResetHandlers()
		fetchJSON("http://localhost/resource", `"Yield"`)
	})
	n.srv.scope.initial = nil
}
