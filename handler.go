package mock

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"mock/internal/whatwg"
)

// Handler is a request handler. Create HTTP handlers with Get, Post, Put, Patch, Delete,
// Head, Options, All or HTTP.
type Handler interface {
	// Header describes the handler, e.g. "GET https://api.example.com/user/:id".
	Header() string
	base() *requestHandler
}

// Context is what a resolver gets (MSW's resolver info): the request, the parameters the
// path captured and the request cookies.
type Context struct {
	// Request is the intercepted request. Its body can be read; the server keeps a copy.
	Request   *http.Request
	Params    Params
	Cookies   map[string]string
	RequestID string
	// GraphQL is the parsed operation for a GraphQL handler's resolver; nil for HTTP
	// handlers.
	GraphQL *GraphQLOperation

	handler *requestHandler
	logf    func(format string, args ...any)
	server  *Server
}

// Param returns the first value of a path parameter.
func (c *Context) Param(name string) string { return c.Params.Get(name) }

// Finalize schedules fn to run once the response has been fully read by the client, the
// request was aborted, or right away when the resolver produced no response. Callbacks run
// in reverse order (MSW's finalize()).
func (c *Context) Finalize(fn func()) {
	c.handler.scheduleCleanup(c.RequestID, fn)
	// Scheduled after the request was aborted: run now.
	if c.Request.Context().Err() != nil {
		c.handler.runCleanups(c.RequestID, c.logf)
	}
}

// Delay waits like MSW's delay(): Delay() waits a realistic server response time (5 ms in
// a server environment), Delay(d) waits d. It returns early with the context's error when
// the request is canceled.
func (c *Context) Delay(d ...time.Duration) error {
	wait := 5 * time.Millisecond
	if len(d) > 0 {
		wait = d[0]
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-c.Request.Context().Done():
		return c.Request.Context().Err()
	}
}

// DelayInfinite waits until the request is canceled (delay('infinite')).
func (c *Context) DelayInfinite() error {
	<-c.Request.Context().Done()
	return c.Request.Context().Err()
}

// Resolver produces the response for a matched request. Returning nil falls through to the
// next matching handler. Panicking with a *Response responds with it; panicking with
// anything else is an unhandled exception and the client gets a 500 response.
type Resolver = func(c *Context) *Response

// GeneratorResolver produces a sequence of responses, like an MSW generator resolver:
// each request gets the next value passed to yield; once the function returns, its result
// (or the last yielded response) answers every further request.
type GeneratorResolver = func(c *Context, yield func(*Response) bool) *Response

// HandlerOption configures a handler.
type HandlerOption func(*requestHandler)

// Once makes the handler answer one request only, until RestoreHandlers.
func Once() HandlerOption { return func(h *requestHandler) { h.once = true } }

// requestHandler is MSW's RequestHandler: the state shared by every kind of handler.
type requestHandler struct {
	header    string
	resolver  Resolver
	generator GeneratorResolver
	once      bool

	mu       sync.Mutex
	isUsed   bool
	gen      *generatorState
	cleanups map[string][]func()
}

func newRequestHandler(header string, resolver any, opts []HandlerOption) *requestHandler {
	h := &requestHandler{header: header, cleanups: map[string][]func(){}}
	switch r := resolver.(type) {
	case func(*Context) *Response:
		h.resolver = r
	case func(*Context, func(*Response) bool) *Response:
		h.generator = r
	case nil:
		panic("mock: a request handler needs a resolver")
	default:
		panic(fmt.Sprintf("mock: unsupported resolver type %T", resolver))
	}
	for _, o := range opts {
		o(h)
	}
	return h
}

// stderrLogf reports problems found outside a request (disposing of a handler).
func stderrLogf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[mock] "+format+"\n", args...)
}

func (h *requestHandler) scheduleCleanup(requestID string, fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cleanups[requestID] = append([]func(){fn}, h.cleanups[requestID]...)
}

func (h *requestHandler) takeCleanups(requestID string) []func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.cleanups[requestID]
	delete(h.cleanups, requestID)
	return c
}

// exhaustCleanups runs every cleanup; panics are collected and reported.
func (h *requestHandler) exhaustCleanups(cleanups []func(), logf func(string, ...any)) {
	var failures []string
	for _, fn := range cleanups {
		func() {
			defer func() {
				if r := recover(); r != nil {
					failures = append(failures, fmt.Sprint(r))
				}
			}()
			fn()
		}()
	}
	if len(failures) > 0 {
		if logf == nil {
			logf = stderrLogf
		}
		logf("Failed to execute cleanup for request handler %q: %s", h.header, strings.Join(failures, "; "))
	}
}

func (h *requestHandler) runCleanups(requestID string, logf func(string, ...any)) {
	if c := h.takeCleanups(requestID); c != nil {
		h.exhaustCleanups(c, logf)
	}
}

// reset closes an active generator (RequestHandler.reset).
func (h *requestHandler) reset(logf func(string, ...any)) { h.closeGenerator(logf) }

// restore makes a used "once" handler available again (RequestHandler.restore).
func (h *requestHandler) restore(logf func(string, ...any)) {
	if h.once {
		h.reset(logf)
		h.mu.Lock()
		h.isUsed = false
		h.mu.Unlock()
	}
}

// dispose is called when the handler is removed (RequestHandler.dispose).
func (h *requestHandler) dispose(logf func(string, ...any)) { h.closeGenerator(logf) }

func (h *requestHandler) closeGenerator(logf func(string, ...any)) {
	h.mu.Lock()
	g := h.gen
	h.gen = nil
	h.mu.Unlock()
	if g != nil {
		g.close(logf)
		h.runCleanups(g.requestID, logf)
	}
}

// exception is a resolver panic that is not a *Response.
type exception struct {
	value any
	stack string
}

func (e *exception) Error() string {
	if err, ok := e.value.(error); ok {
		return err.Error()
	}
	return fmt.Sprint(e.value)
}

func (e *exception) Unwrap() error {
	err, _ := e.value.(error)
	return err
}

// callResolver runs the resolver, turning panics into a thrown response or an exception.
func callResolver(fn func() *Response) (resp *Response, err error) {
	defer func() {
		if r := recover(); r != nil {
			if thrown, ok := r.(*Response); ok {
				resp, err = thrown, nil
				return
			}
			err = &exception{value: r, stack: string(debug.Stack())}
		}
	}()
	return fn(), nil
}

// exhausted reports whether a once handler has already answered (checked before parsing).
func (h *requestHandler) exhausted() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.isUsed && h.once
}

// run is RequestHandler.run for the parsed request: it returns matched=false when the
// handler does not apply.
func (h *requestHandler) run(c *Context, matches bool) (matched bool, resp *Response, err error) {
	h.mu.Lock()
	if h.isUsed && h.once {
		h.mu.Unlock()
		return false, nil, nil
	}
	if !matches {
		h.mu.Unlock()
		return false, nil, nil
	}
	h.isUsed = true
	h.mu.Unlock()

	if h.generator != nil {
		resp, err = h.runGenerator(c)
	} else {
		resp, err = callResolver(func() *Response { return h.resolver(c) })
		if err != nil {
			h.runCleanups(c.RequestID, c.logf)
			return true, nil, err
		}
		resp = h.complete(c, resp)
	}
	return true, resp, err
}

// complete attaches the scheduled cleanups to the response, or runs them now.
func (h *requestHandler) complete(c *Context, resp *Response) *Response {
	cleanups := h.takeCleanups(c.RequestID)
	if cleanups == nil {
		return resp
	}
	// Without a body to observe, the cleanups run before the response is returned.
	if resp == nil || (resp.Body == nil && resp.Stream == nil) {
		h.exhaustCleanups(cleanups, c.logf)
		return resp
	}
	resp = resp.clone()
	if resp.settle == nil {
		resp.settle = newSettler()
	}
	st := resp.settle
	st.funcs = append(st.funcs, func() { h.exhaustCleanups(cleanups, c.logf) })
	if ctx := c.Request.Context(); ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				st.fire()
			case <-st.done:
			}
		}()
	}
	return resp
}

// generatorState drives a GeneratorResolver in its own goroutine, one step per request.
type generatorState struct {
	requestID string
	next      chan struct{}
	out       chan genStep
	stop      chan struct{}
	exited    chan struct{}
	stopOnce  sync.Once
	finished  bool
	result    *Response
	mu        sync.Mutex
	// lateErr is a panic raised after close (a failing cleanup in the generator).
	lateErr error
	header  string
}

type genStep struct {
	resp *Response
	done bool
	err  error
}

// close stops the generator like iterator.return(): yield returns false, and close waits
// until the generator function has returned, so its deferred cleanups have run.
func (g *generatorState) close(logf func(string, ...any)) {
	g.stopOnce.Do(func() { close(g.stop) })
	<-g.exited
	if g.lateErr != nil {
		if logf == nil {
			logf = stderrLogf
		}
		logf("Failed to execute cleanup for request handler %q: %v", g.header, g.lateErr)
		g.lateErr = nil
	}
}

// step advances the generator.
func (g *generatorState) step() genStep {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.finished {
		return genStep{done: true}
	}
	select {
	case g.next <- struct{}{}:
	case <-g.stop:
		g.finished = true
		return genStep{done: true}
	}
	var s genStep
	select {
	case s = <-g.out:
	case <-g.exited:
		s = genStep{done: true}
	}
	if s.done || s.err != nil {
		g.finished = true
	}
	return s
}

func (h *requestHandler) startGenerator(c *Context) *generatorState {
	g := &generatorState{
		requestID: c.RequestID,
		header:    h.header,
		next:      make(chan struct{}),
		out:       make(chan genStep),
		stop:      make(chan struct{}),
		exited:    make(chan struct{}),
	}
	go func() {
		defer close(g.exited)
		select {
		case <-g.next:
		case <-g.stop:
			return
		}
		yield := func(r *Response) bool {
			select {
			case g.out <- genStep{resp: r}:
			case <-g.stop:
				return false
			}
			select {
			case <-g.next:
				return true
			case <-g.stop:
				return false
			}
		}
		var ret *Response
		resp, err := callResolver(func() *Response {
			ret = h.generator(c, yield)
			return ret
		})
		select {
		case g.out <- genStep{resp: resp, done: true, err: err}:
		case <-g.stop:
			g.lateErr = err
		}
	}()
	return g
}

// runGenerator is the generator branch of RequestHandler.wrapResolver.
func (h *requestHandler) runGenerator(c *Context) (*Response, error) {
	h.mu.Lock()
	g := h.gen
	if g == nil {
		g = h.startGenerator(c)
		h.gen = g
	}
	h.isUsed = false
	h.mu.Unlock()

	s := g.step()
	if s.err != nil {
		h.mu.Lock()
		if h.gen == g {
			h.gen = nil
		}
		h.mu.Unlock()
		h.runCleanups(g.requestID, c.logf)
		return nil, s.err
	}
	if s.resp != nil {
		g.result = s.resp.clone()
	}
	if s.done {
		var resp *Response
		if g.result != nil {
			resp = g.result.clone()
		}
		h.mu.Lock()
		active := h.gen == g
		if active {
			h.isUsed = true
		}
		h.mu.Unlock()
		if !active {
			return resp, nil
		}
		return h.complete(&Context{Request: c.Request, RequestID: g.requestID, handler: h, logf: c.logf}, resp), nil
	}
	return s.resp, nil
}

// HTTPHandler handles HTTP requests (MSW's HttpHandler).
type HTTPHandler struct {
	*requestHandler
	method    string
	methodRe  *regexp.Regexp
	path      string
	pathRe    *regexp.Regexp
	predicate Predicate
	// accept is an extra condition of handlers built on HTTP ones (SSE's Accept check).
	accept func(*http.Request) bool
}

// Predicate is a custom request predicate: it decides whether a handler applies and may
// capture parameters.
type Predicate func(r *http.Request, cookies map[string]string) (matches bool, params Params)

func (h *HTTPHandler) base() *requestHandler { return h.requestHandler }

// Header describes the handler, e.g. "GET /user/:id".
func (h *HTTPHandler) Header() string { return h.header }

var anyMethod = regexp.MustCompile(`.+`)

func newHTTPHandler(method any, path any, resolver any, opts []HandlerOption) *HTTPHandler {
	h := &HTTPHandler{}
	methodText := ""
	switch m := method.(type) {
	case string:
		h.method, methodText = m, m
	case *regexp.Regexp:
		h.methodRe, methodText = m, "/"+m.String()+"/"
	}
	display := ""
	switch p := path.(type) {
	case string:
		h.path, display = p, p
	case *regexp.Regexp:
		h.pathRe, display = p, "/"+p.String()+"/"
	case Predicate:
		h.predicate, display = p, "[custom predicate]"
	case func(*http.Request, map[string]string) (bool, Params):
		h.predicate, display = p, "[custom predicate]"
	default:
		panic(fmt.Sprintf("mock: unsupported path type %T (want string, *regexp.Regexp or Predicate)", path))
	}
	header := methodText
	if display != "" {
		header += " " + display
	}
	h.requestHandler = newRequestHandler(header, resolver, opts)
	return h
}

// HTTP creates a handler for requests with the given method (case-insensitive) and path.
// path is a string pattern ("https://api.example.com/user/:id", "/users/*"), a
// *regexp.Regexp or a Predicate. resolver is a Resolver or a GeneratorResolver.
func HTTP(method string, path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(method, path, resolver, opts)
}

// All handles requests of any method (http.all).
func All(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(anyMethod, path, resolver, opts)
}

// Get handles GET requests (http.get).
func Get(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodGet, path, resolver, opts)
}

// Head handles HEAD requests (http.head).
func Head(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodHead, path, resolver, opts)
}

// Post handles POST requests (http.post).
func Post(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodPost, path, resolver, opts)
}

// Put handles PUT requests (http.put).
func Put(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodPut, path, resolver, opts)
}

// Patch handles PATCH requests (http.patch).
func Patch(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodPatch, path, resolver, opts)
}

// Delete handles DELETE requests (http.delete).
func Delete(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodDelete, path, resolver, opts)
}

// Options handles OPTIONS requests (http.options).
func Options(path any, resolver any, opts ...HandlerOption) *HTTPHandler {
	return newHTTPHandler(http.MethodOptions, path, resolver, opts)
}

func (h *HTTPHandler) matchMethod(method string) bool {
	if h.methodRe != nil {
		return h.methodRe.MatchString(method)
	}
	return isStringEqual(h.method, method)
}

// parse is HttpHandler.parse: the URL match and the cookies.
func (h *HTTPHandler) parse(r *http.Request, u *whatwg.URL, baseURL string) (match, map[string]string, error) {
	if isStringEqual(r.Method, "CONNECT") {
		return match{Params: Params{}}, map[string]string{}, nil
	}
	cookies := requestCookies(r)
	switch {
	case h.predicate != nil:
		ok, params := h.predicate(r, cookies)
		if params == nil {
			params = Params{}
		}
		return match{Matches: ok, Params: params}, cookies, nil
	case h.pathRe != nil:
		return matchRequestUrlRegexp(u, h.pathRe), cookies, nil
	case h.path != "":
		m, err := matchRequestUrl(u, h.path, baseURL, "")
		return m, cookies, err
	}
	return match{Params: Params{}}, cookies, nil
}

// requestCookies is getAllRequestCookies in a server environment: the Cookie header.
func requestCookies(r *http.Request) map[string]string {
	if v := r.Header.Values("Cookie"); len(v) > 0 {
		return parseCookies(strings.Join(v, ", "))
	}
	return map[string]string{}
}

// bufferBody reads the request body into memory so that resolvers, logs and a passthrough
// can all read it.
func bufferBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	b, err := io.ReadAll(r.Body)
	r.Body.Close()
	if err != nil {
		return nil, err
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	r.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
	return b, nil
}

// withBody returns a shallow copy of r with a fresh reader over body.
func withBody(r *http.Request, ctx context.Context, body []byte) *http.Request {
	c := r.Clone(ctx)
	if body != nil {
		c.Body = io.NopCloser(bytes.NewReader(body))
		c.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		c.ContentLength = int64(len(body))
	} else {
		c.Body = http.NoBody
	}
	return c
}
