package openapi

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"strings"

	"mock"
)

// Handler returns a mock.Server handler that answers the requests the document describes.
//
// baseURL is the address the API is served from ("https://api.example.com/v1"); only
// requests below it are answered, with the rest of the URL matched against the document's
// paths. An empty baseURL answers every request by its path alone. Requests whose path the
// document does not describe fall through to the next handler.
func (m *Mock) Handler(baseURL string) *mock.HTTPHandler {
	base := strings.TrimSuffix(baseURL, "/")
	return mock.All("*", func(c *mock.Context) *mock.Response {
		r := c.Request
		target := r.URL.RequestURI()
		if base != "" {
			full := r.URL.String()
			if !strings.HasPrefix(full, base) {
				return nil
			}
			rest := full[len(base):]
			if rest != "" && rest[0] != '/' && rest[0] != '?' {
				return nil // a longer path segment, not below baseURL
			}
			if rest == "" || rest[0] == '?' {
				rest = "/" + rest
			}
			target = rest
		}
		u, err := url.ParseRequestURI(target)
		if err != nil {
			return nil
		}
		if _, err := route(m.ops, strings.ToLower(r.Method), pathOnly(target), ""); err != nil {
			if p, ok := err.(*ProblemError); ok && (p.Status == 404 && p.Type != problemTypePrefix+tplNotFound.typ) {
				return nil
			}
		}
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		req := r.Clone(r.Context())
		req.URL = u
		req.RequestURI = target
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.ContentLength = int64(len(body))
		if len(body) > 0 && req.Header.Get("Content-Length") == "" {
			req.Header.Set("Content-Length", itoa(len(body)))
		}
		res := m.respond(req)
		h := http.Header{}
		for _, kv := range res.headers {
			if strings.EqualFold(kv[0], "Content-Length") {
				continue
			}
			h.Add(kv[0], kv[1])
		}
		var out any
		if res.hasBody && !strings.EqualFold(r.Method, http.MethodHead) {
			out = res.body
		}
		return mock.NewResponse(out, mock.Init{Status: res.status, Header: h})
	})
}

func pathOnly(target string) string {
	if i := strings.IndexAny(target, "?#"); i >= 0 {
		target = target[:i]
	}
	return target
}

func itoa(n int) string {
	var b [20]byte
	i := len(b)
	if n == 0 {
		return "0"
	}
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
