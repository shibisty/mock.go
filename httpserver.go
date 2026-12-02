package mock

// HTTP server mode: a port of @mswjs/http-middleware 0.11 (createServer and
// createMiddleware). Incoming requests are resolved against the handlers the way
// getResponse resolves them, so other processes — a browser app, a service in another
// language — can use the same mocks over the network.

import (
	"bytes"
	"io"
	"net/http"
	"sync/atomic"
)

// ServeHTTP answers a request with the server's current handlers (createServer): a
// mocked response is sent as it is; a request no handler answers, or one passed through,
// gets 404 {"error":"Mock not found"}; a resolver error gets 500 with its message.
// Relative handler paths ("/user") resolve against the request's own origin.
//
//	srv := mock.NewServer(mock.Get("/user", resolver))
//	http.ListenAndServe(":9090", srv)
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serve(w, r, nil)
}

// Middleware returns middleware that answers the requests the server's handlers mock and
// hands every other request, including passed-through ones, to next (createMiddleware).
func (s *Server) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, next)
	})
}

// NewHTTPServer returns an http.Handler that resolves every request against handlers
// (createServer from @mswjs/http-middleware).
func NewHTTPServer(handlers ...Handler) http.Handler { return NewServer(handlers...) }

// Middleware returns middleware that resolves requests against handlers and calls next
// for the ones they do not mock (createMiddleware from @mswjs/http-middleware).
func Middleware(handlers ...Handler) func(next http.Handler) http.Handler {
	return NewServer(handlers...).Middleware
}

var mockNotFound = []byte(`{"error":"Mock not found"}`)

func (s *Server) serve(w http.ResponseWriter, r *http.Request, next http.Handler) {
	scheme := "http"
	if r.TLS != nil && next != nil {
		// Express reads the protocol from the connection; createServer always says http.
		scheme = "https"
	}
	origin := scheme + "://" + r.Host
	req := r.Clone(r.Context())
	u := *r.URL
	u.Scheme, u.Host = scheme, r.Host
	req.URL = &u
	req.RequestURI = ""
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		req.Body = http.NoBody
	}
	body, err := bufferBody(req)
	if err == nil {
		var active atomic.Pointer[requestHandler]
		var resp *Response
		_, resp, err = s.executeHandlers(req, newRequestID(), body, s.ListHandlers(), origin, &active)
		if err == nil {
			if resp == nil || isPassthroughResponse(resp) {
				if next != nil {
					// The handlers read the body; the next handler gets it again.
					r.Body = io.NopCloser(bytes.NewReader(body))
					next.ServeHTTP(w, r)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write(mockNotFound)
				return
			}
			sendResponse(w, r, resp)
			return
		}
	}
	// Node writes the message without a Content-Type; keep Go from sniffing one.
	w.Header()["Content-Type"] = nil
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = io.WriteString(w, err.Error())
}

// sendResponse is sendFetchResponse: status, every header value, then the body.
func sendResponse(w http.ResponseWriter, r *http.Request, resp *Response) {
	if resp.isNetworkError() {
		// Response.error() has no status to send: the connection is dropped instead.
		resp.settle.fire()
		panic(http.ErrAbortHandler)
	}
	h := w.Header()
	for name, values := range resp.Header {
		for _, v := range values {
			h.Add(name, v)
		}
	}
	if _, ok := resp.Header["Content-Type"]; !ok {
		h["Content-Type"] = nil
	}
	w.WriteHeader(resp.Status)
	defer resp.settle.fire()
	if r.Method == http.MethodHead {
		return
	}
	switch {
	case resp.Stream != nil:
		flusher, _ := w.(http.Flusher)
		buf := make([]byte, 32*1024)
		for {
			n, err := resp.Stream.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					// The client went away: cancel the stream (an SSE client closes).
					if c, ok := resp.Stream.(io.Closer); ok {
						_ = c.Close()
					}
					return
				}
				if flusher != nil {
					flusher.Flush()
				}
			}
			if err != nil {
				return
			}
		}
	case resp.Body != nil:
		_, _ = w.Write(resp.Body)
	}
}
