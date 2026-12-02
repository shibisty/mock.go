package mock

// An EventSource for Go: the client side of server-sent events, as browsers implement it
// (the HTML standard's EventSource), so tests can consume mocked streams. SSEServer.Connect
// uses it with the behaviour of MSW's ObservableEventSource.

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// EventSource ready states.
const (
	Connecting = 0
	Open       = 1
	Closed     = 2
)

// SSEEvent is an event of an EventSource: "open", "error" or a message event (Type is the
// event name, "message" by default).
type SSEEvent struct {
	Type        string
	Data        string
	LastEventID string
	Origin      string
	prevented   bool
}

// PreventDefault keeps an event of SSEServer.Connect's source from being forwarded to
// the client.
func (e *SSEEvent) PreventDefault() { e.prevented = true }

// DefaultPrevented reports whether PreventDefault was called.
func (e *SSEEvent) DefaultPrevented() bool { return e.prevented }

// EventSourceInit configures an EventSource.
type EventSourceInit struct {
	// Client performs the requests; http.DefaultClient when nil (a mock.Server's Client()
	// to reach mocked streams).
	Client *http.Client
	// Header is sent with every request (Accept: text/event-stream is added).
	Header http.Header
	// WithCredentials is EventSource's withCredentials, kept for inspection: Go sends the
	// headers given here.
	WithCredentials bool
}

// EventSource reads a server-sent event stream and dispatches its events to listeners,
// reconnecting as browsers do. Add listeners, then call Start.
type EventSource struct {
	URL             string
	WithCredentials bool

	client  *http.Client
	header  http.Header
	context context.Context
	// msw marks MSW's ObservableEventSource: the end of the body fails the connection
	// instead of reconnecting.
	msw     bool
	forward *SSEClient

	mu          sync.Mutex
	state       int
	listeners   map[string][]func(*SSEEvent)
	retry       time.Duration
	lastEventID string
	cancel      context.CancelFunc
	ctx         context.Context
	started     bool
	queue       chan func()
}

// NewEventSource returns an EventSource for url; it connects when Start is called.
func NewEventSource(url string, init EventSourceInit) *EventSource {
	return newEventSource(url, init, false)
}

func newEventSource(url string, init EventSourceInit, msw bool) *EventSource {
	client := init.Client
	if client == nil {
		client = http.DefaultClient
	}
	header := init.Header.Clone()
	if header == nil {
		header = http.Header{}
	}
	header.Add("Accept", "text/event-stream")
	return &EventSource{
		URL: url, WithCredentials: init.WithCredentials,
		client: client, header: header, msw: msw,
		state: Connecting, listeners: map[string][]func(*SSEEvent){},
		retry: 2 * time.Second,
		queue: make(chan func(), 1024),
	}
}

// AddEventListener calls fn for every event of type ("open", "error", "message" or a
// custom event name).
func (es *EventSource) AddEventListener(typ string, fn func(*SSEEvent)) {
	es.mu.Lock()
	defer es.mu.Unlock()
	es.listeners[typ] = append(es.listeners[typ], fn)
}

// ReadyState is Connecting, Open or Closed.
func (es *EventSource) ReadyState() int {
	es.mu.Lock()
	defer es.mu.Unlock()
	return es.state
}

// Start connects.
func (es *EventSource) Start() {
	es.mu.Lock()
	if es.started {
		es.mu.Unlock()
		return
	}
	es.started = true
	parent := es.context
	if parent == nil {
		parent = context.Background()
	}
	es.ctx, es.cancel = context.WithCancel(parent)
	closed := es.state == Closed
	es.mu.Unlock()
	if closed {
		return
	}
	go es.dispatchLoop()
	if es.context != nil {
		go func() {
			<-es.ctx.Done()
			es.Close()
		}()
	}
	go es.connect()
}

// Close closes the connection; no more events are dispatched.
func (es *EventSource) Close() {
	es.mu.Lock()
	es.state = Closed
	cancel := es.cancel
	es.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// dispatchLoop runs listeners one event at a time, in order, like an event loop.
func (es *EventSource) dispatchLoop() {
	for {
		select {
		case fn := <-es.queue:
			fn()
		case <-es.ctx.Done():
			// Run what was queued before the close.
			for {
				select {
				case fn := <-es.queue:
					fn()
				default:
					return
				}
			}
		}
	}
}

func (es *EventSource) post(fn func()) {
	select {
	case es.queue <- fn:
	case <-es.ctx.Done():
	}
}

func (es *EventSource) dispatch(e *SSEEvent) {
	es.mu.Lock()
	ls := make([]func(*SSEEvent), len(es.listeners[e.Type]))
	copy(ls, es.listeners[e.Type])
	es.mu.Unlock()
	for _, fn := range ls {
		fn(e)
	}
	if es.forward != nil && !e.prevented && e.Type != "open" {
		es.forward.Dispatch(e)
	}
}

func (es *EventSource) connect() {
	req, err := http.NewRequestWithContext(es.ctx, http.MethodGet, es.URL, nil)
	if err != nil {
		es.fail()
		return
	}
	es.mu.Lock()
	req.Header = es.header.Clone()
	if es.lastEventID != "" {
		req.Header.Set("Last-Event-ID", es.lastEventID)
	}
	es.mu.Unlock()
	resp, err := es.client.Do(req)
	if err != nil {
		es.fail()
		return
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if resp.StatusCode != http.StatusOK || mediaType != "text/event-stream" {
		resp.Body.Close()
		es.fail()
		return
	}
	es.post(func() {
		es.mu.Lock()
		if es.state == Closed {
			es.mu.Unlock()
			return
		}
		es.state = Open
		es.mu.Unlock()
		es.dispatch(&SSEEvent{Type: "open"})
	})
	err = es.read(resp.Body)
	resp.Body.Close()
	switch {
	case es.ctx.Err() != nil:
	case err != nil, es.msw:
		es.fail()
	default:
		es.reconnect()
	}
}

// fail is "fail the connection": closed for good, with an error event.
func (es *EventSource) fail() {
	es.post(func() {
		es.mu.Lock()
		if es.state == Closed {
			es.mu.Unlock()
			return
		}
		es.state = Closed
		es.mu.Unlock()
		es.dispatch(&SSEEvent{Type: "error"})
		es.Close()
	})
}

// reconnect is "reestablish the connection": an error event, the retry time, then a new
// request with Last-Event-ID.
func (es *EventSource) reconnect() {
	es.post(func() {
		es.mu.Lock()
		if es.state == Closed {
			es.mu.Unlock()
			return
		}
		es.state = Connecting
		es.mu.Unlock()
		es.dispatch(&SSEEvent{Type: "error"})
	})
	es.mu.Lock()
	wait := es.retry
	es.mu.Unlock()
	select {
	case <-time.After(wait):
	case <-es.ctx.Done():
		return
	}
	if es.ReadyState() != Connecting {
		return
	}
	es.connect()
}

// read interprets the event stream (the HTML standard's parsing rules).
func (es *EventSource) read(body io.Reader) error {
	r := &lineReader{r: bufio.NewReader(body)}
	var data bytes.Buffer
	hasData := false
	eventType := ""
	first := true
	for {
		line, err := r.readLine()
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if first {
			line = strings.TrimPrefix(line, "\ufeff")
			first = false
		}
		if line == "" {
			if !hasData {
				eventType = ""
				continue
			}
			text := strings.TrimSuffix(data.String(), "\n")
			typ := eventType
			if typ == "" {
				typ = "message"
			}
			es.mu.Lock()
			id := es.lastEventID
			es.mu.Unlock()
			e := &SSEEvent{Type: typ, Data: text, LastEventID: id, Origin: es.URL}
			es.post(func() {
				if es.ReadyState() == Closed {
					return
				}
				es.dispatch(e)
			})
			data.Reset()
			hasData = false
			eventType = ""
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if found {
			value = strings.TrimPrefix(value, " ")
		}
		switch field {
		case "data":
			data.WriteString(value)
			data.WriteByte('\n')
			hasData = true
		case "event":
			eventType = value
		case "id":
			if !strings.ContainsRune(value, 0) {
				es.mu.Lock()
				es.lastEventID = value
				es.mu.Unlock()
			}
		case "retry":
			if n, err := strconv.Atoi(value); err == nil && n >= 0 && isDigits(value) {
				es.mu.Lock()
				es.retry = time.Duration(n) * time.Millisecond
				es.mu.Unlock()
			}
		}
	}
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// lineReader reads lines ended by CRLF, LF or CR, decoding UTF-8 (invalid bytes become
// U+FFFD). A CR ends its line at once; a LF right after it is skipped later, so a stream
// that pauses after a CR does not hold the line back.
type lineReader struct {
	r      *bufio.Reader
	skipLF bool
}

func (lr *lineReader) readLine() (string, error) {
	var b []byte
	for {
		c, err := lr.r.ReadByte()
		if err != nil {
			// An unterminated last line is dropped, as the standard says.
			return "", err
		}
		if lr.skipLF {
			lr.skipLF = false
			if c == '\n' {
				continue
			}
		}
		switch c {
		case '\n':
			return toValidUTF8(b), nil
		case '\r':
			lr.skipLF = true
			return toValidUTF8(b), nil
		}
		b = append(b, c)
	}
}

func toValidUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	return strings.ToValidUTF8(string(b), "\ufffd")
}
