package postman

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"

	"mock"
)

// Handlers returns mock handlers that answer requests under baseURL (for example
// "https://api.example.com/v1") with h — a mock from NewMock, or any handler — passing on
// the path below baseURL. Use them with mock.NewServer to intercept an http.Client.
func Handlers(baseURL string, h http.Handler) []mock.Handler {
	base := strings.TrimRight(baseURL, "/")
	prefix := ""
	if i := strings.Index(base, "://"); i != -1 {
		if j := strings.IndexByte(base[i+3:], '/'); j != -1 {
			prefix = base[i+3+j:]
		}
	}
	return []mock.Handler{mock.All(base+"/*", func(c *mock.Context) *mock.Response {
		var body []byte
		if c.Request.Body != nil {
			body, _ = io.ReadAll(c.Request.Body)
		}
		req := c.Request.Clone(c.Request.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.URL.Path = strings.TrimPrefix(req.URL.Path, prefix)
		if req.URL.Path == "" {
			req.URL.Path = "/"
		}
		req.URL.RawPath = ""
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		res := rec.Result()
		out, _ := io.ReadAll(res.Body)
		return mock.NewResponse(out, mock.Init{Status: res.StatusCode, Header: res.Header})
	})}
}
