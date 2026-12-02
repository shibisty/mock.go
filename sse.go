package mock

// Server-sent events: MSW's sse() handler (sse/sse.ts).

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// SSEContext is what an SSE resolver gets: the request (as for any handler), the client
// to send events to, and the server to forward the real stream from.
type SSEContext struct {
	*Context
	Client *SSEClient
	Server *SSEServer
}

// SSEResolver answers an EventSource connection. Sending events, closing or failing the
// stream can happen during the call or later, from other goroutines.
type SSEResolver func(c *SSEContext)

// SSEMessage is one server-sent event. Data that is not a string or a fmt.Stringer is
// sent as JSON. A message with Retry set sends only the reconnection time.
type SSEMessage struct {
	ID    string
	Event string
	Data  any
	Retry *int
}

// SSE handles EventSource connections: GET requests to path that accept
// "text/event-stream" (MSW's sse()).
func SSE(path any, resolver SSEResolver, opts ...HandlerOption) *HTTPHandler {
	h := newHTTPHandler(http.MethodGet, path, func(c *Context) *Response {
		stream := newEventStream(c.Request.Context())
		client := &SSEClient{stream: stream}
		server := &SSEServer{request: c.Request, client: client, transport: c.server}
		stream.onCancel = client.Close
		resolver(&SSEContext{Context: c, Client: client, Server: server})
		// Connections made while resolving start now, once their listeners are set (the
		// next tick in MSW).
		server.start()
		return FetchResponse(stream, Init{Header: http.Header{
			"Content-Type":  {"text/event-stream"},
			"Cache-Control": {"no-cache"},
			"Connection":    {"keep-alive"},
		}})
	}, opts)
	h.accept = func(r *http.Request) bool { return headerValue(r.Header, "Accept") == "text/event-stream" }
	return h
}

// eventStream is the body of an SSE response: an unbounded buffer written by the client
// and read by whoever receives the response.
type eventStream struct {
	mu       sync.Mutex
	cond     *sync.Cond
	buf      []byte
	closed   bool
	err      error
	onCancel func()
}

func newEventStream(ctx context.Context) *eventStream {
	s := &eventStream{}
	s.cond = sync.NewCond(&s.mu)
	if ctx.Done() != nil {
		go func() {
			<-ctx.Done()
			// request.signal "abort": the client closes the stream.
			s.mu.Lock()
			cancel := s.onCancel
			s.mu.Unlock()
			if cancel != nil {
				cancel()
			}
		}()
	}
	return s
}

func (s *eventStream) enqueue(b []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.err != nil {
		return false
	}
	s.buf = append(s.buf, b...)
	s.cond.Broadcast()
	return true
}

func (s *eventStream) finish(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.err != nil {
		return
	}
	if err != nil {
		s.err = err
	} else {
		s.closed = true
	}
	s.cond.Broadcast()
}

func (s *eventStream) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.buf) == 0 && !s.closed && s.err == nil {
		s.cond.Wait()
	}
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		return n, nil
	}
	if s.err != nil {
		return 0, s.err
	}
	return 0, io.EOF
}

// Close is the reader canceling the stream (ReadableStream cancel): the client closes.
func (s *eventStream) Close() error {
	s.mu.Lock()
	cancel := s.onCancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

// errStreamErrored is the error a reader of an errored stream gets.
var errStreamErrored = fmt.Errorf("mock: the event stream was errored")

// SSEClient sends events to the EventSource that connected (ServerSentEventClient).
type SSEClient struct {
	stream *eventStream
	mu     sync.Mutex
	done   bool
}

// Send sends an event, or the reconnection time when Retry is set.
func (c *SSEClient) Send(m SSEMessage) {
	if m.Retry != nil {
		c.stream.enqueue([]byte("retry:" + strconv.Itoa(*m.Retry) + "\n\n"))
		return
	}
	var data *string
	switch d := m.Data.(type) {
	case nil:
	case string:
		data = &d
	case fmt.Stringer:
		s := d.String()
		data = &s
	case json.RawMessage:
		s := string(d)
		data = &s
	default:
		b, err := json.Marshal(d)
		if err != nil {
			panic(fmt.Sprintf("mock: cannot send SSE data: %v", err))
		}
		s := string(b)
		data = &s
	}
	c.sendMessage(m.ID, m.Event, data)
}

var lineBreak = regexp.MustCompile(`\r\n|\r|\n`)

func (c *SSEClient) sendMessage(id, event string, data *string) {
	var frames []string
	if id != "" {
		frames = append(frames, "id:"+id)
	}
	if event != "" {
		frames = append(frames, "event:"+event)
	}
	if data != nil {
		for _, line := range lineBreak.Split(*data, -1) {
			frames = append(frames, "data:"+line)
		}
	}
	frames = append(frames, "", "")
	c.stream.enqueue([]byte(strings.Join(frames, "\n")))
}

// Dispatch forwards an event of an EventSource to the client (client.dispatchEvent): a
// message is sent, "error" errors the stream and "close" closes it.
func (c *SSEClient) Dispatch(e *SSEEvent) {
	switch e.Type {
	case "error":
		c.Error()
	case "close":
		c.Close()
	case "open":
	default:
		event := e.Type
		if event == "message" {
			event = ""
		}
		data := e.Data
		c.sendMessage(e.LastEventID, event, &data)
	}
}

// Error errors the stream: the EventSource fails.
func (c *SSEClient) Error() {
	if !c.finish() {
		return
	}
	c.stream.finish(errStreamErrored)
}

// Close ends the stream: the EventSource reconnects after its retry time.
func (c *SSEClient) Close() {
	if !c.finish() {
		return
	}
	c.stream.finish(nil)
}

func (c *SSEClient) finish() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return false
	}
	c.done = true
	return true
}

// SSEServer stands for the real server behind the mocked stream (ServerSentEventServer).
type SSEServer struct {
	request   *http.Request
	client    *SSEClient
	transport *Server
	mu        sync.Mutex
	started   bool
	pending   []*EventSource
}

// Connect opens an EventSource to the real server and forwards its events to the client:
// add listeners to the returned source to inspect them, and call Event.PreventDefault to
// keep one from the client. The connection starts once the resolver returns.
func (s *SSEServer) Connect() *EventSource {
	var transport http.RoundTripper = http.DefaultTransport
	if s.transport != nil {
		transport = passthroughTransport{s.transport}
	}
	header := http.Header{}
	header.Add("Accept", "msw/passthrough")
	src := newEventSource(s.request.URL.String(), EventSourceInit{
		Client:          &http.Client{Transport: transport},
		Header:          header,
		WithCredentials: s.request.Header.Get("Cookie") != "",
	}, true)
	src.context = s.request.Context()
	src.forward = s.client
	s.mu.Lock()
	started := s.started
	if !started {
		s.pending = append(s.pending, src)
	}
	s.mu.Unlock()
	if started {
		src.Start()
	}
	return src
}

func (s *SSEServer) start() {
	s.mu.Lock()
	s.started = true
	pending := s.pending
	s.pending = nil
	s.mu.Unlock()
	for _, src := range pending {
		src.Start()
	}
}

// passthroughTransport sends requests past the handlers, to the real network.
type passthroughTransport struct{ s *Server }

func (t passthroughTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return t.s.RoundTrip(r)
}
