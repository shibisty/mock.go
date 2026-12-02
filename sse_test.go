package mock

// Ports of MSW's test/protocols/sse/*.browser.test.ts: the browser's EventSource is
// replaced by mock.EventSource. The logging tests are left out (MSW logs SSE in the
// browser only).

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sseServer(t *testing.T, handlers ...Handler) *Server {
	t.Helper()
	srv := NewServer(handlers...)
	if err := srv.Listen(ListenOptions{OnUnhandledRequest: "bypass"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

// waitFor starts an EventSource and returns the first event of one of the types.
func waitFor(t *testing.T, srv *Server, url string, types ...string) (*SSEEvent, *EventSource) {
	t.Helper()
	es := NewEventSource(url, EventSourceInit{Client: srv.Client()})
	got := make(chan *SSEEvent, 1)
	for _, typ := range types {
		es.AddEventListener(typ, func(e *SSEEvent) {
			select {
			case got <- e:
			default:
			}
		})
	}
	es.Start()
	t.Cleanup(es.Close)
	select {
	case e := <-got:
		return e, es
	case <-time.After(5 * time.Second):
		t.Fatalf("no %v event from %s", types, url)
	}
	return nil, nil
}

func TestSSEClientSend(t *testing.T) {
	cases := []struct {
		name string
		msg  SSEMessage
		want string // type:lastEventId:data
	}{
		{"sends a mock message event", SSEMessage{Data: map[string]string{"username": "john"}}, `message::{"username":"john"}`},
		{"sends a mock custom event", SSEMessage{Event: "userconnect", Data: map[string]string{"username": "john"}}, `userconnect::{"username":"john"}`},
		{"sends a mock message event with custom id", SSEMessage{ID: "abc-123", Event: "userconnect", Data: map[string]string{"username": "john"}}, `userconnect:abc-123:{"username":"john"}`},
		{"sends data with LF newline", SSEMessage{Data: "line1\nline2"}, "message::line1\nline2"},
		{"sends data with double LF", SSEMessage{Data: "before\n\nafter"}, "message::before\n\nafter"},
		{"sends data with CR newline", SSEMessage{Data: "line1\rline2"}, "message::line1\nline2"},
		{"sends data with CRLF newline", SSEMessage{Data: "line1\r\nline2"}, "message::line1\nline2"},
		{"sends data with mixed line endings", SSEMessage{Data: "a\nb\rc\r\nd"}, "message::a\nb\nc\nd"},
		{"sends data with multiple consecutive newlines", SSEMessage{Data: "a\n\n\nb"}, "message::a\n\n\nb"},
		{"sends an empty string data", SSEMessage{Data: ""}, "message::"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) { s.Client.Send(c.msg) }))
			e, _ := waitFor(t, srv, "http://localhost/stream", "message", "userconnect", "error")
			if got := e.Type + ":" + e.LastEventID + ":" + e.Data; got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
	t.Run("errors the connected source", func(t *testing.T) {
		srv := sseServer(t, SSE("http://localhost/stream-error", func(s *SSEContext) { go s.Client.Error() }))
		_, es := waitFor(t, srv, "http://localhost/stream-error", "error")
		time.Sleep(10 * time.Millisecond)
		if es.ReadyState() != Closed {
			t.Errorf("ready state %d", es.ReadyState())
		}
	})
}

func TestSSEExtraneous(t *testing.T) {
	var mu sync.Mutex
	var clients []*SSEClient
	srv := sseServer(t,
		SSE("/stream", func(s *SSEContext) {
			mu.Lock()
			clients = append(clients, s.Client)
			mu.Unlock()
		}),
		Get("/trigger", func(*Context) *Response {
			mu.Lock()
			defer mu.Unlock()
			for _, c := range clients {
				c.Send(SSEMessage{Data: "hello world"})
			}
			return NewResponse(nil)
		}),
	)
	srv.BaseURL = "http://localhost"
	es := NewEventSource("http://localhost/stream", EventSourceInit{Client: srv.Client()})
	got := make(chan string, 1)
	es.AddEventListener("message", func(e *SSEEvent) { got <- e.Data })
	es.AddEventListener("open", func(*SSEEvent) {
		resp, err := srv.Client().Get("http://localhost/trigger")
		if err == nil {
			resp.Body.Close()
		}
	})
	es.Start()
	defer es.Close()
	select {
	case d := <-got:
		if d != "hello world" {
			t.Errorf("%q", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
}

func TestSSEFinalize(t *testing.T) {
	run := func(t *testing.T, resolver SSEResolver, closeSource bool) {
		finalized := make(chan struct{})
		srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) {
			s.Finalize(func() { close(finalized) })
			resolver(s)
		}))
		_, es := waitFor(t, srv, "http://localhost/stream", "open", "error")
		if closeSource {
			es.Close()
		}
		select {
		case <-finalized:
		case <-time.After(5 * time.Second):
			t.Fatal("not finalized")
		}
	}
	t.Run("closed by the client", func(t *testing.T) { run(t, func(*SSEContext) {}, true) })
	t.Run("closed by the handler", func(t *testing.T) {
		run(t, func(s *SSEContext) { time.AfterFunc(50*time.Millisecond, s.Client.Close) }, false)
	})
	t.Run("errored by the handler", func(t *testing.T) {
		run(t, func(s *SSEContext) { time.AfterFunc(50*time.Millisecond, s.Client.Error) }, false)
	})
	t.Run("closed synchronously", func(t *testing.T) { run(t, func(s *SSEContext) { s.Client.Close() }, false) })
	t.Run("parallel sources", func(t *testing.T) {
		var mu sync.Mutex
		var ids []string
		srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) {
			id := s.Request.URL.Query().Get("id")
			s.Finalize(func() {
				mu.Lock()
				ids = append(ids, id)
				mu.Unlock()
			})
		}))
		_, one := waitFor(t, srv, "http://localhost/stream?id=one", "open")
		_, two := waitFor(t, srv, "http://localhost/stream?id=two", "open")
		poll := func(want string) {
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				mu.Lock()
				got := strings.Join(ids, ",")
				mu.Unlock()
				if got == want {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("finalized %v, want %s", ids, want)
		}
		one.Close()
		poll("one")
		two.Close()
		poll("one,two")
	})
}

func TestSSERetry(t *testing.T) {
	retry := 300
	srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) {
		s.Client.Send(SSEMessage{Retry: &retry})
		go s.Client.Close()
	}))
	es := NewEventSource("http://localhost/stream", EventSourceInit{Client: srv.Client()})
	result := make(chan time.Duration, 1)
	var errorAt time.Time
	var opens int32
	es.AddEventListener("error", func(*SSEEvent) {
		if es.ReadyState() != Connecting {
			t.Errorf("ready state %d", es.ReadyState())
		}
		if errorAt.IsZero() {
			errorAt = time.Now()
		}
	})
	es.AddEventListener("open", func(*SSEEvent) {
		if atomic.AddInt32(&opens, 1) == 2 {
			result <- time.Since(errorAt)
		}
	})
	es.Start()
	defer es.Close()
	select {
	case d := <-result:
		if d < 300*time.Millisecond {
			t.Errorf("reconnected after %v", d)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reconnection")
	}
}

func TestSSEUse(t *testing.T) {
	srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) { s.Client.Send(SSEMessage{Data: "happy-path"}) }))
	srv.Use(SSE("http://localhost/stream", func(s *SSEContext) { go s.Client.Send(SSEMessage{Data: "override"}) }))
	e, _ := waitFor(t, srv, "http://localhost/stream", "message")
	if e.Data != "override" {
		t.Errorf("%q", e.Data)
	}
}

func TestSSEAcceptHeader(t *testing.T) {
	srv := sseServer(t, SSE("http://localhost/stream", func(s *SSEContext) {}))
	srv.Fallback = refuse{}
	if _, err := srv.Client().Get("http://localhost/stream"); err == nil {
		t.Error("a request without Accept: text/event-stream was handled")
	}
}

func upstreamServer(t *testing.T) (*httptest.Server, *int32) {
	var count int32
	mux := http.NewServeMux()
	sse := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, body)
		}
	}
	mux.HandleFunc("GET /sse/upstream/message", sse("data: {\"message\": \"hello\"}\n\n"))
	mux.HandleFunc("GET /sse/upstream/custom", sse("event: custom\ndata: {\"message\": \"hello\"}\n\n"))
	mux.HandleFunc("GET /sse/upstream/error", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	})
	mux.HandleFunc("GET /sse/upstream/retry", func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&count, 1)
		sse("retry: 200\n\ndata: {\"message\": \"hello\"}\n\n")(w, r)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts, &count
}

func TestSSEServerConnect(t *testing.T) {
	up, count := upstreamServer(t)
	connect := func(url string, prevent bool) *Server {
		return sseServer(t, SSE(url, func(s *SSEContext) {
			src := s.Server.Connect()
			if prevent {
				src.AddEventListener("message", func(e *SSEEvent) {
					e.PreventDefault()
					s.Client.Send(SSEMessage{Data: "rewritten " + e.Data})
				})
			}
		}))
	}
	t.Run("makes the actual request", func(t *testing.T) {
		url := up.URL + "/sse/upstream/message"
		if e, _ := waitFor(t, connect(url, false), url, "open", "error"); e.Type != "open" {
			t.Errorf("%s", e.Type)
		}
	})
	t.Run("forwards message events", func(t *testing.T) {
		url := up.URL + "/sse/upstream/message"
		if e, _ := waitFor(t, connect(url, false), url, "message", "error"); e.Data != `{"message": "hello"}` {
			t.Errorf("%s %q", e.Type, e.Data)
		}
	})
	t.Run("forwards custom events", func(t *testing.T) {
		url := up.URL + "/sse/upstream/custom"
		if e, _ := waitFor(t, connect(url, false), url, "custom", "error"); e.Data != `{"message": "hello"}` {
			t.Errorf("%s %q", e.Type, e.Data)
		}
	})
	t.Run("lets the resolver rewrite events", func(t *testing.T) {
		url := up.URL + "/sse/upstream/message"
		if e, _ := waitFor(t, connect(url, true), url, "message", "error"); e.Data != `rewritten {"message": "hello"}` {
			t.Errorf("%s %q", e.Type, e.Data)
		}
	})
	t.Run("forwards the upstream error", func(t *testing.T) {
		url := up.URL + "/sse/upstream/error"
		if e, _ := waitFor(t, connect(url, false), url, "error", "message"); e.Type != "error" {
			t.Errorf("%s", e.Type)
		}
	})
	t.Run("stops reconnecting when the consumer closes", func(t *testing.T) {
		atomic.StoreInt32(count, 0)
		url := up.URL + "/sse/upstream/retry"
		_, es := waitFor(t, connect(url, false), url, "message")
		es.Close()
		time.Sleep(600 * time.Millisecond)
		if n := atomic.LoadInt32(count); n != 1 {
			t.Errorf("upstream requested %d times", n)
		}
	})
}

func TestSSEOverHTTPServer(t *testing.T) {
	ts := httptest.NewServer(NewHTTPServer(SSE("/stream", func(s *SSEContext) {
		s.Client.Send(SSEMessage{ID: "1", Data: "over the wire"})
	})))
	defer ts.Close()
	es := NewEventSource(ts.URL+"/stream", EventSourceInit{})
	got := make(chan *SSEEvent, 1)
	es.AddEventListener("message", func(e *SSEEvent) { got <- e })
	es.Start()
	defer es.Close()
	select {
	case e := <-got:
		if e.Data != "over the wire" || e.LastEventID != "1" {
			t.Errorf("%+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no message")
	}
}
