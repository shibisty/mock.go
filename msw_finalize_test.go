package mock

// Port of MSW's test/msw-api/finalize.node.test.ts (the HTTP part; the GraphQL tests come
// with the GraphQL handlers).

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type counter struct {
	mu    sync.Mutex
	calls []string
}

func (c *counter) fn(name string) func() {
	return func() {
		c.mu.Lock()
		c.calls = append(c.calls, name)
		c.mu.Unlock()
	}
}

func (c *counter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

// poll waits for cond like expect.poll.
func poll(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Error("condition not met in time")
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestMSWFinalize(t *testing.T) {
	n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "warn"})
	n.srv.Fallback = refuse{}
	n.srv.Logger = discardLogger()
	const file = "test/msw-api/finalize.node.test.ts > "
	const url = "http://localhost/resource"
	text := func(want string) {
		t.Helper()
		if got := readBody(t, n.fetch("GET", url, nil)); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	yieldFinal := func(cleanup func()) GeneratorResolver {
		return func(c *Context, yield func(*Response) bool) *Response {
			c.Finalize(cleanup)
			if !yield(FetchResponse("yield")) {
				return nil
			}
			return FetchResponse("final")
		}
	}

	n.mswTest(file+"runs after a handler that returns nothing", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); return nil }))
		_ = n.fetchErr("GET", url, nil)
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs after a handler returns a response", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); return FetchResponse(nil) }))
		readBody(t, n.fetch("GET", url, nil))
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs after a handler that throws a response", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); panic(FetchResponse(nil)) }))
		readBody(t, n.fetch("GET", url, nil))
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs after a handler that throws an error", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); panic("Custom reason") }))
		readBody(t, n.fetch("GET", url, nil))
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs after a handler that passes through", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); return Passthrough() }))
		_ = n.fetchErr("GET", url, nil)
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs an asynchronous cleanup before the response is returned", func() {
		var done atomic.Bool
		n.srv.Use(Get(url, func(ctx *Context) *Response {
			ctx.Finalize(func() { time.Sleep(50 * time.Millisecond); done.Store(true) })
			return FetchResponse(nil)
		}))
		r := n.fetch("GET", url, nil)
		if !done.Load() {
			t.Error("the response arrived before the cleanup")
		}
		readBody(t, r)
	})
	n.mswTest(file+"runs multiple cleanups as LIFO", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response {
			ctx.Finalize(c.fn("one"))
			ctx.Finalize(c.fn("two"))
			return FetchResponse(nil)
		}))
		readBody(t, n.fetch("GET", url, nil))
		if len(c.calls) != 2 || c.calls[0] != "two" || c.calls[1] != "one" {
			t.Errorf("calls %v", c.calls)
		}
	})
	n.mswTest(file+"runs after the request has been aborted", func() {
		var c counter
		started := make(chan struct{})
		n.srv.Use(Get(url, func(ctx *Context) *Response {
			ctx.Finalize(c.fn("cleanup"))
			close(started)
			<-ctx.Request.Context().Done()
			return nil
		}))
		ctx, cancel := context.WithCancel(context.Background())
		errc := make(chan error, 1)
		go func() {
			req := newFetchRequest(t, "GET", url, nil).WithContext(ctx)
			_, err := n.srv.RoundTrip(req)
			errc <- err
		}()
		<-started
		cancel()
		if err := <-errc; err == nil {
			t.Error("expected the aborted request to fail")
		}
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	abortThenFinalize := func(name string, before bool) {
		n.mswTest(file+name, func() {
			var c counter
			started, cont := make(chan struct{}), make(chan struct{})
			n.srv.Use(Get(url, func(ctx *Context) *Response {
				if before {
					ctx.Finalize(c.fn("before"))
				}
				close(started)
				<-cont
				ctx.Finalize(c.fn("after"))
				<-ctx.Request.Context().Done()
				return nil
			}))
			ctx, cancel := context.WithCancel(context.Background())
			errc := make(chan error, 1)
			go func() {
				_, err := n.srv.RoundTrip(newFetchRequest(t, "GET", url, nil).WithContext(ctx))
				errc <- err
			}()
			<-started
			cancel()
			close(cont)
			if err := <-errc; err == nil {
				t.Error("expected the aborted request to fail")
			}
			want := 1
			if before {
				want = 2
			}
			poll(t, func() bool { return c.count() == want })
		})
	}
	abortThenFinalize("runs immediately when scheduled after the request has been aborted", false)
	abortThenFinalize("runs cleanups scheduled after the abort listener has fired", true)

	n.mswTest(file+"runs once the generator resolver is exhausted", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		if c.count() != 0 {
			t.Error("cleanup ran too early")
		}
		text("final")
		text("final")
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs when the handlers are reset with a mid-flight generator resolver", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		n.srv.ResetHandlers()
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs when the initial handlers are reset with a mid-flight generator resolver", func() {
		var c counter
		n.srv.ResetHandlers(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		n.srv.ResetHandlers()
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
		text("yield")
		text("final")
		if c.count() != 2 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.srv.scope.initial = nil
	n.mswTest(file+"does not run when the handlers are reset in a boundary with a mid-flight generator resolver of the outer scope", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		n.srv.Boundary().ResetHandlers()
		text("final")
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"does not run when a reset in a boundary removes a mid-flight generator resolver of the outer scope", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		b := n.srv.Boundary()
		b.ResetHandlers(Get("http://localhost/other", func(*Context) *Response { return FetchResponse("other") }))
		if got := readBody(t, n.fetchCtx(b, "GET", "http://localhost/other")); got != "other" || c.count() != 0 {
			t.Error(got, c.count())
		}
		text("final")
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs if scheduled while a mid-flight generator resolver is cleaned up on reset", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context, yield func(*Response) bool) *Response {
			defer ctx.Finalize(c.fn("cleanup"))
			if !yield(FetchResponse("yield")) {
				return nil
			}
			return FetchResponse("final")
		}))
		text("yield")
		n.srv.ResetHandlers()
		poll(t, func() bool { return c.count() == 1 })
	})
	n.mswTest(file+"does not run again when the handlers are reset after the generator resolver is exhausted", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		text("final")
		n.srv.ResetHandlers()
		time.Sleep(20 * time.Millisecond)
		if c.count() != 1 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
	n.mswTest(file+"runs once the resolver completes when the handlers are reset while it is pending", func() {
		var c counter
		started, cont := make(chan struct{}), make(chan struct{})
		n.srv.Use(Get(url, func(ctx *Context) *Response {
			ctx.Finalize(c.fn("cleanup"))
			close(started)
			<-cont
			return FetchResponse("hello")
		}))
		respc := make(chan *http.Response, 1)
		go func() { respc <- n.fetch("GET", url, nil) }()
		<-started
		n.srv.ResetHandlers()
		time.Sleep(20 * time.Millisecond)
		if c.count() != 0 {
			t.Error("cleanup ran too early")
		}
		close(cont)
		if got := readBody(t, <-respc); got != "hello" {
			t.Error(got)
		}
		poll(t, func() bool { return c.count() == 1 })
	})
	n.mswTest(file+"runs when the server is closed with a mid-flight generator resolver", func() {
		var c counter
		n.srv.Use(Get(url, yieldFinal(c.fn("cleanup"))))
		text("yield")
		n.srv.Close()
		if err := n.srv.Listen(ListenOptions{OnUnhandledRequest: "warn"}); err != nil {
			t.Fatal(err)
		}
		poll(t, func() bool { return c.count() == 1 })
	})
	n.mswTest(file+"runs cleanup for parallel requests", func() {
		var c counter
		n.srv.Use(Get(url, func(ctx *Context) *Response { ctx.Finalize(c.fn("cleanup")); return FetchResponse(nil) }))
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func() { defer wg.Done(); readBody(t, n.fetch("GET", url, nil)) }()
		}
		wg.Wait()
		if c.count() != 2 {
			t.Errorf("cleanup ran %d times", c.count())
		}
	})
}
