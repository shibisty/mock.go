package mock

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"mock/internal/whatwg"
)

// Server intercepts HTTP requests and answers them with its handlers: MSW's setupServer.
// It is an http.RoundTripper; use it as the Transport of an http.Client (Client returns
// one), or let Listen install it as http.DefaultTransport.
//
// Requests no handler answers go to the real network through Fallback.
type Server struct {
	// Fallback performs requests that are passed through. Defaults to the
	// http.DefaultTransport in effect when Listen is called.
	Fallback http.RoundTripper
	// Logger receives warnings and errors ("[mock] ..."). Defaults to standard error.
	Logger *log.Logger
	// BaseURL resolves relative handler paths ("/user") against an origin. Without it,
	// relative paths stay relative, as in Node.js.
	BaseURL string

	mu        sync.Mutex
	scope     *scope
	listening bool
	options   ListenOptions
	listeners map[string][]*listener
	prevDef   http.RoundTripper
	installed bool
}

// ListenOptions configure Listen.
type ListenOptions struct {
	// OnUnhandledRequest decides what happens to a request no handler answers: "warn"
	// (the default: perform it and print a warning), "bypass" (perform it silently),
	// "error" (print an error and fail the request) or an UnhandledFunc.
	OnUnhandledRequest any
	// Global installs the server as http.DefaultTransport until Close, so that every
	// http.Client without its own Transport is intercepted, as MSW intercepts all requests
	// of the process.
	Global bool
}

// UnhandledFunc handles an unhandled request. It may print the default warning or error
// with defaults. Returning an error fails the request with a 500 response.
type UnhandledFunc func(r *http.Request, defaults UnhandledDefaults) error

// UnhandledDefaults print MSW's standard messages for an unhandled request.
type UnhandledDefaults struct {
	Warn  func()
	Error func()
}

// NewServer creates a server with the initial handlers. It intercepts nothing until Listen.
func NewServer(handlers ...Handler) *Server {
	s := &Server{scope: newScope(nil, handlers), listeners: map[string][]*listener{}}
	s.scope.logf = s.logf
	return s
}

// errAlreadyListening is MSW's invariant for a second listen().
var errAlreadyListening = errors.New(`[mock] Failed to call "server.Listen()": the server is already listening. Remove the redundant "server.Listen()" call.`)

// Listen starts intercepting requests.
func (s *Server) Listen(opts ...ListenOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listening {
		return errAlreadyListening
	}
	s.options = ListenOptions{}
	if len(opts) > 0 {
		s.options = opts[0]
	}
	if s.options.OnUnhandledRequest == nil {
		s.options.OnUnhandledRequest = "warn"
	}
	if s.Fallback == nil {
		s.Fallback = http.DefaultTransport
		if s.Fallback == http.RoundTripper(s) {
			s.Fallback = &http.Transport{}
		}
	}
	if s.options.Global {
		s.prevDef = http.DefaultTransport
		http.DefaultTransport = s
		s.installed = true
	}
	s.listening = true
	return nil
}

// Close stops intercepting requests and disposes of the handlers.
func (s *Server) Close() {
	s.mu.Lock()
	if !s.listening {
		s.mu.Unlock()
		return
	}
	s.listening = false
	if s.installed {
		http.DefaultTransport = s.prevDef
		s.installed = false
	}
	sc := s.scope
	s.mu.Unlock()
	for _, h := range sc.current() {
		h.base().dispose(s.logf)
	}
}

// Client returns an http.Client that sends its requests through the server.
func (s *Server) Client() *http.Client { return &http.Client{Transport: s} }

// Use prepends handlers that take priority over the current ones (server.use).
func (s *Server) Use(handlers ...Handler) { s.scope.use(handlers) }

// ResetHandlers removes the handlers added with Use; with arguments it replaces the
// initial handlers (server.resetHandlers).
func (s *Server) ResetHandlers(handlers ...Handler) { s.scope.reset(handlers) }

// RestoreHandlers makes used "once" handlers available again (server.restoreHandlers).
func (s *Server) RestoreHandlers() { s.scope.restore() }

// ListHandlers returns the current handlers, highest priority first (server.listHandlers).
func (s *Server) ListHandlers() []Handler { return s.scope.current() }

// Boundary creates a scope of handlers (server.boundary): changes made through it apply
// only to requests whose context comes from Boundary.Context. Its initial handlers are the
// server's current handlers.
func (s *Server) Boundary() *Boundary {
	return &Boundary{server: s, scope: newScope(s.scope, s.scope.current())}
}

// Boundary is a scope of handlers; see Server.Boundary.
type Boundary struct {
	server *Server
	scope  *scope
}

type boundaryKey struct{ s *Server }

// Context returns a context whose requests use the boundary's handlers.
func (b *Boundary) Context(parent context.Context) context.Context {
	return context.WithValue(parent, boundaryKey{b.server}, b.scope)
}

// Use prepends handlers within the boundary.
func (b *Boundary) Use(handlers ...Handler) { b.scope.use(handlers) }

// ResetHandlers resets the boundary's handlers to its initial handlers.
func (b *Boundary) ResetHandlers(handlers ...Handler) { b.scope.reset(handlers) }

// RestoreHandlers restores the boundary's "once" handlers.
func (b *Boundary) RestoreHandlers() { b.scope.restore() }

// ListHandlers lists the boundary's handlers.
func (b *Boundary) ListHandlers() []Handler { return b.scope.current() }

// Boundary creates a nested boundary.
func (b *Boundary) Boundary() *Boundary {
	return &Boundary{server: b.server, scope: newScope(b.scope, b.scope.current())}
}

// Client returns an http.Client whose requests use the boundary's handlers.
func (b *Boundary) Client() *http.Client {
	return &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		return b.server.RoundTrip(r.WithContext(b.Context(r.Context())))
	})}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// scope is a handlers controller state (HandlersController): the initial handlers and the
// current ones.
type scope struct {
	mu       sync.Mutex
	logf     func(string, ...any)
	parent   *scope
	initial  []Handler
	handlers []Handler
}

func newScope(parent *scope, handlers []Handler) *scope {
	h := append([]Handler{}, handlers...)
	sc := &scope{parent: parent, initial: h, handlers: append([]Handler{}, h...)}
	if parent != nil {
		sc.logf = parent.logf
	}
	return sc
}

func (s *scope) current() []Handler {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Handler{}, s.handlers...)
}

func contains(list []Handler, h Handler) bool {
	for _, x := range list {
		if x == h {
			return true
		}
	}
	return false
}

// use prepends handlers, moving ones already present to the front.
func (s *scope) use(handlers []Handler) {
	if len(handlers) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := append([]Handler{}, handlers...)
	for _, h := range s.handlers {
		if !contains(handlers, h) {
			next = append(next, h)
		}
	}
	s.handlers = next
}

func (s *scope) reset(handlers []Handler) {
	s.mu.Lock()
	nextInitial := s.initial
	if len(handlers) > 0 {
		nextInitial = append([]Handler{}, handlers...)
	}
	own := s.handlers
	if s.parent != nil {
		// In a boundary, the handlers inherited from above are not its own.
		var mine []Handler
		for _, h := range own {
			if !contains(s.initial, h) {
				mine = append(mine, h)
			}
		}
		own = mine
	}
	var toReset, toDispose []Handler
	for _, h := range own {
		if contains(nextInitial, h) {
			toReset = append(toReset, h)
		} else {
			toDispose = append(toDispose, h)
		}
	}
	s.initial = nextInitial
	s.handlers = append([]Handler{}, nextInitial...)
	s.mu.Unlock()
	for _, h := range toReset {
		h.base().reset(s.logf)
	}
	for _, h := range toDispose {
		h.base().dispose(s.logf)
	}
}

func (s *scope) restore() {
	for _, h := range s.current() {
		h.base().restore(s.logf)
	}
}

// Event is a life-cycle event of an intercepted request (server.events).
type Event struct {
	// Type is one of request:start, request:match, request:unhandled, request:end,
	// response:mocked, response:bypass and unhandledException.
	Type      string
	RequestID string
	Request   *http.Request
	// Response is set for response:mocked and response:bypass.
	Response *http.Response
	// Handler is set for request:match.
	Handler Handler
	// Error is set for unhandledException.
	Error error
}

type listener struct {
	fn func(Event)
}

// On adds a listener for an event type, or "*" for all; it returns a function that removes
// the listener (server.events.on).
func (s *Server) On(eventType string, fn func(Event)) (remove func()) {
	l := &listener{fn: fn}
	s.mu.Lock()
	s.listeners[eventType] = append(s.listeners[eventType], l)
	s.mu.Unlock()
	return func() { s.removeListener(eventType, l) }
}

func (s *Server) removeListener(eventType string, l *listener) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.listeners[eventType]
	for i, x := range list {
		if x == l {
			s.listeners[eventType] = append(list[:i:i], list[i+1:]...)
			return
		}
	}
}

// RemoveAllListeners removes the listeners of the given event types, or of all types.
func (s *Server) RemoveAllListeners(eventTypes ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(eventTypes) == 0 {
		s.listeners = map[string][]*listener{}
		return
	}
	for _, t := range eventTypes {
		delete(s.listeners, t)
	}
}

// emit calls the listeners; it reports whether there were any.
func (s *Server) emit(e Event) bool {
	s.mu.Lock()
	ls := append(append([]*listener{}, s.listeners[e.Type]...), s.listeners["*"]...)
	s.mu.Unlock()
	for _, l := range ls {
		l.fn(e)
	}
	return len(ls) > 0
}

func (s *Server) hasListeners(eventType string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listeners[eventType]) > 0 || len(s.listeners["*"]) > 0
}

func (s *Server) logf(format string, args ...any) {
	l := s.Logger
	if l == nil {
		l = log.New(os.Stderr, "", 0)
	}
	l.Printf("[mock] "+format, args...)
}

func newRequestID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// whatwgURL is request.url as MSW sees it: the WHATWG serialization of the request URL.
func whatwgURL(r *http.Request) (*whatwg.URL, error) {
	u := *r.URL
	if u.Host == "" {
		u.Host = r.Host
	}
	if u.Scheme == "" {
		u.Scheme = "http"
		if r.TLS != nil {
			u.Scheme = "https"
		}
	}
	return whatwg.Parse(u.String(), nil)
}

// errUnhandledStrategy is the error of the "error" strategy (an InternalError in MSW).
var errUnhandledStrategy = errors.New(`[mock] Cannot bypass a request when using the "error" strategy for the "onUnhandledRequest" option.`)

// RoundTrip intercepts one request (the HTTP network frame's resolve()).
func (s *Server) RoundTrip(r *http.Request) (*http.Response, error) {
	s.mu.Lock()
	listening, fallback := s.listening, s.Fallback
	sc := s.scope
	opts := s.options
	baseURL := s.BaseURL
	s.mu.Unlock()
	if fallback == nil {
		fallback = http.DefaultTransport
	}
	if !listening {
		return fallback.RoundTrip(r)
	}
	if v, ok := r.Context().Value(boundaryKey{s}).(*scope); ok {
		sc = v
	}

	body, err := bufferBody(r)
	if err != nil {
		return nil, err
	}
	requestID := newRequestID()
	s.emit(Event{Type: "request:start", RequestID: requestID, Request: r})

	if strings.Contains(headerValue(r.Header, "Accept"), "msw/passthrough") {
		s.emit(Event{Type: "request:end", RequestID: requestID, Request: r})
		return s.passthrough(r, requestID, body, fallback)
	}

	// The handlers run in their own goroutine so that an aborted request returns at once,
	// as in MSW, even when a resolver never settles. The resolver can watch
	// c.Request.Context() to stop.
	type lookup struct {
		handler Handler
		resp    *Response
		err     error
	}
	var active atomic.Pointer[requestHandler]
	done := make(chan lookup, 1)
	go func() {
		h, resp, err := s.executeHandlers(r, requestID, body, sc.current(), baseURL, &active)
		done <- lookup{h, resp, err}
	}()
	var res lookup
	select {
	case res = <-done:
	case <-r.Context().Done():
	}
	// A resolver that returns right after the abort makes both cases ready, and select
	// picks one at random: the abort wins, as it does in MSW.
	if err := r.Context().Err(); err != nil {
		if h := active.Load(); h != nil {
			h.runCleanups(requestID, s.logf)
		}
		return nil, err
	}
	handler, resp, lookupErr := res.handler, res.resp, res.err
	if lookupErr != nil {
		return s.unhandledException(r, requestID, lookupErr, true)
	}
	if handler == nil {
		if isStringEqual(r.Method, "CONNECT") {
			s.emit(Event{Type: "request:end", RequestID: requestID, Request: r})
			return s.passthrough(r, requestID, body, fallback)
		}
		s.emit(Event{Type: "request:unhandled", RequestID: requestID, Request: r})
		strategyErr := s.onUnhandled(r, body, opts.OnUnhandledRequest)
		s.emit(Event{Type: "request:end", RequestID: requestID, Request: r})
		if strategyErr != nil {
			if errors.Is(strategyErr, errUnhandledStrategy) {
				return nil, fmt.Errorf("Failed to fetch: %w", strategyErr)
			}
			// An error from the strategy callback is not an MSW lookup error: it reaches
			// the interceptor, which answers 500 without an unhandledException event.
			return s.unhandledException(r, requestID, strategyErr, false)
		}
		return s.passthrough(r, requestID, body, fallback)
	}
	s.emit(Event{Type: "request:match", RequestID: requestID, Request: r, Handler: handler})
	if resp == nil || isPassthroughResponse(resp) {
		if resp != nil {
			resp.settle.fire()
		}
		s.emit(Event{Type: "request:end", RequestID: requestID, Request: r})
		return s.passthrough(r, requestID, body, fallback)
	}
	s.emit(Event{Type: "request:end", RequestID: requestID, Request: r})
	return s.respondWith(r, requestID, resp)
}

// executeHandlers runs the handlers in order until one returns a response
// (core/utils/execute-handlers.ts). The last handler that matched is reported even when
// it returned nothing.
func (s *Server) executeHandlers(r *http.Request, requestID string, body []byte, handlers []Handler, baseURL string, active *atomic.Pointer[requestHandler]) (Handler, *Response, error) {
	u, err := whatwgURL(r)
	if err != nil {
		return nil, nil, err
	}
	var matching Handler
	var resp *Response
	gql := &graphQLRequest{}
	for _, h := range handlers {
		if gh, ok := h.(*GraphQLHandler); ok {
			if gh.exhausted() {
				continue
			}
			cookies := requestCookies(r)
			matches, op := gh.match(r, u, body, cookies, gql, s.logf)
			active.Store(gh.requestHandler)
			c := &Context{Request: withBody(r, r.Context(), body), Params: Params{}, Cookies: cookies, GraphQL: op, RequestID: requestID, handler: gh.requestHandler, logf: s.logf, server: s}
			matched, res, err := gh.run(c, matches)
			if err != nil {
				return nil, nil, err
			}
			if matched {
				matching = h
			}
			if res != nil {
				resp = adjustGraphQLContentType(r, res)
				break
			}
			continue
		}
		hh, ok := h.(*HTTPHandler)
		if !ok {
			continue
		}
		// The predicate and the resolver each get their own copy of the request body.
		m, cookies, err := hh.parse(withBody(r, r.Context(), body), u, baseURL)
		if err != nil {
			return nil, nil, err
		}
		matches := (hh.accept == nil || hh.accept(r)) && m.Matches && hh.matchMethod(r.Method)
		req := withBody(r, r.Context(), body)
		active.Store(hh.requestHandler)
		c := &Context{Request: req, Params: m.Params, Cookies: cookies, RequestID: requestID, handler: hh.requestHandler, logf: s.logf, server: s}
		matched, res, err := hh.run(c, matches)
		if err != nil {
			return nil, nil, err
		}
		if matched {
			matching = h
		}
		if res != nil {
			resp = res
			break
		}
	}
	return matching, resp, nil
}

// onUnhandled applies the unhandled request strategy (on-unhandled-frame.ts).
func (s *Server) onUnhandled(r *http.Request, body []byte, strategy any) error {
	message := func() string {
		u, err := whatwgURL(r)
		if err != nil {
			return ""
		}
		details := "\n\n  • " + r.Method + " " + toPublicUrl(u, "") + u.Search() + "\n\n"
		if len(body) > 0 {
			details += "  • Request body: " + string(body) + "\n\n"
		}
		return "intercepted a request without a matching request handler:" + details +
			"If you still wish to intercept this unhandled request, please create a request handler for it.\n" +
			"Read more: https://mswjs.io/docs/http/intercepting-requests"
	}
	warn := func() { s.logf("Warning: %s", message()) }
	fail := func() { s.logf("Error: %s", message()) }

	if fn, ok := strategy.(UnhandledFunc); ok {
		return fn(r, UnhandledDefaults{Warn: warn, Error: fail})
	}
	if fn, ok := strategy.(func(*http.Request, UnhandledDefaults) error); ok {
		return fn(r, UnhandledDefaults{Warn: warn, Error: fail})
	}
	if u, err := whatwgURL(r); err == nil && isCommonAssetRequest(u) {
		return nil
	}
	switch strategy {
	case "bypass":
		return nil
	case "warn":
		warn()
		return nil
	case "error":
		fail()
		return errUnhandledStrategy
	}
	return fmt.Errorf(`[mock] Failed to react to an unhandled request: unknown strategy %q. Please provide one of the supported strategies ("bypass", "warn", "error") or a custom callback function as the value of the "OnUnhandledRequest" option.`, strategy)
}

// unhandledException answers a request whose handling failed: 500 Unhandled Exception with
// the error as JSON (@mswjs/interceptors' createServerErrorResponse).
func (s *Server) unhandledException(r *http.Request, requestID string, err error, lookup bool) (*http.Response, error) {
	if lookup {
		// MSW reports the exception even when there are listeners: its per-request emitter
		// only has the network's forwarding listener, which does not count.
		s.emit(Event{Type: "unhandledException", RequestID: requestID, Request: r, Error: err})
		s.logf("%v", err)
		s.logf("Encountered an unhandled exception during the handler lookup for %q. Please see the original error above.", r.Method+" "+r.URL.String())
	}
	name, stack := "Error", ""
	var ex *exception
	if errors.As(err, &ex) {
		stack = ex.stack
	}
	payload, _ := jsonStringify(struct {
		Name    string `json:"name"`
		Message string `json:"message"`
		Stack   string `json:"stack"`
	}{name, err.Error(), "Error: " + err.Error() + "\n" + stack})
	resp := &Response{
		Status:     500,
		StatusText: "Unhandled Exception",
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       []byte(payload),
		Type:       "default",
	}
	return s.respondWith(r, requestID, resp)
}

// respondWith delivers a mocked response.
func (s *Server) respondWith(r *http.Request, requestID string, resp *Response) (*http.Response, error) {
	if resp.isNetworkError() {
		resp.settle.fire()
		return nil, errors.New("Failed to fetch")
	}
	out := toHTTPResponse(r, resp)
	if s.hasListeners("response:mocked") {
		s.emit(Event{Type: "response:mocked", RequestID: requestID, Request: r, Response: eventCopy(out, resp)})
	}
	return out, nil
}

// eventCopy is the response a listener gets: same status and headers, its own body.
func eventCopy(out *http.Response, resp *Response) *http.Response {
	c := *out
	c.Header = out.Header.Clone()
	if resp.Stream == nil && resp.Body != nil {
		c.Body = io.NopCloser(bytes.NewReader(resp.Body))
	} else {
		c.Body = http.NoBody
	}
	return &c
}

// toHTTPResponse converts a mocked response for the client.
func toHTTPResponse(r *http.Request, resp *Response) *http.Response {
	status := resp.Status
	text := resp.StatusText
	out := &http.Response{
		Status:     strings.TrimSpace(strconv.Itoa(status) + " " + text),
		StatusCode: status,
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     resp.Header.Clone(),
		Request:    r,
	}
	if out.Header == nil {
		out.Header = http.Header{}
	}
	var body io.Reader
	switch {
	case resp.Stream != nil:
		body = resp.Stream
		out.ContentLength = -1
	case resp.Body != nil:
		body = bytes.NewReader(resp.Body)
		out.ContentLength = int64(len(resp.Body))
	}
	if body == nil || r.Method == http.MethodHead {
		resp.settle.fire()
		out.Body = http.NoBody
		if body == nil {
			out.ContentLength = 0
		}
		return out
	}
	out.Body = &settlingBody{r: body, settle: resp.settle}
	return out
}

// settlingBody fires the response's settler at EOF or Close.
type settlingBody struct {
	r      io.Reader
	settle *settler
}

func (b *settlingBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if err != nil {
		b.settle.fire()
	}
	return n, err
}

func (b *settlingBody) Close() error {
	b.settle.fire()
	if c, ok := b.r.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// passthrough performs the request against the real network.
func (s *Server) passthrough(r *http.Request, requestID string, body []byte, fallback http.RoundTripper) (*http.Response, error) {
	req := withBody(r, r.Context(), body)
	req.ContentLength = r.ContentLength
	deletePassthroughHeader(req)
	resp, err := fallback.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if s.hasListeners("response:bypass") {
		b, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		resp.Body = io.NopCloser(bytes.NewReader(b))
		c := *resp
		c.Header = resp.Header.Clone()
		c.Body = io.NopCloser(bytes.NewReader(b))
		if statusesWithoutBody[resp.StatusCode] || r.Method == http.MethodHead {
			c.Body = http.NoBody // a Fetch response with a null body
		}
		s.emit(Event{Type: "response:bypass", RequestID: requestID, Request: r, Response: &c})
	}
	return resp, nil
}

var passthroughAccept = regexp.MustCompile(`(,\s+)?msw/passthrough`)

// deletePassthroughHeader removes the marker bypass() adds (request-utils.ts).
func deletePassthroughHeader(r *http.Request) {
	accept := headerValue(r.Header, "Accept")
	if accept == "" {
		return
	}
	next := passthroughAccept.ReplaceAllString(accept, "")
	if next != "" {
		r.Header.Set("Accept", next)
	} else {
		r.Header.Del("Accept")
	}
}

// headerValue is Headers.get(name): the values joined with ", ".
func headerValue(h http.Header, name string) string { return strings.Join(h.Values(name), ", ") }

// Bypass returns a copy of the request that the server performs as is, against the real
// network, even when a handler matches it (bypass()). Use it in a resolver to get the
// original response.
func Bypass(r *http.Request) *http.Request {
	body, _ := bufferBody(r)
	c := withBody(r, r.Context(), body)
	c.Header.Add("Accept", "msw/passthrough")
	c.Header.Del("Content-Length")
	if len(body) > 0 {
		c.ContentLength = -1 // as in MSW, the length is not sent: the body is chunked
	}
	c.RequestURI = ""
	return c
}

// GetResponse runs the handlers for a request outside a server and returns the mocked
// response, or nil when no handler answered (MSW's getResponse). It is how a handler can
// split a batched request and resolve each part with other handlers.
func GetResponse(handlers []Handler, r *http.Request) (*Response, error) {
	body, err := bufferBody(r)
	if err != nil {
		return nil, err
	}
	s := &Server{}
	var active atomic.Pointer[requestHandler]
	_, resp, err := s.executeHandlers(r, newRequestID(), body, handlers, "", &active)
	return resp, err
}
