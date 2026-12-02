// Package openai is the OpenAI API preset: OpenAI's OpenAPI specification (the one the
// official SDKs are generated from and tested with: api_reference/openapi.transformed.yml
// of openai-python 3.62.2, specification 2.3.0) answered by mock.go's Prism engine
// (mock/openapi), as `prism mock` answers it.
//
//	m, _ := openai.New(openapi.Options{})          // an http.Handler
//	srv := mock.NewServer(openai.Handlers(m)...)   // or intercept api.openai.com
//
// From the command line, `mock openai` takes `prism mock`'s options (-p 4010, -d ...).
//
// Answers are the examples of the specification (or, with Dynamic, data generated from
// its schemas); requests are validated against it, and violations are reported in the
// sl-violations header as Prism does. Streaming responses are not generated (Prism has
// no SSE); the preset is stateless.
package openai

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"mock"
	"mock/openapi"
)

//go:embed openapi.yml.gz
var specGz []byte

// SpecVersion is the version of the bundled specification (info.version).
const SpecVersion = "2.3.0"

// Spec returns the bundled OpenAPI document (YAML).
func Spec() []byte {
	r, err := gzip.NewReader(bytes.NewReader(specGz))
	if err != nil {
		panic(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	return b
}

// operations are loaded once (the document is large: loading takes seconds).
var operations = sync.OnceValues(func() ([]*openapi.Operation, error) { return openapi.Load(Spec()) })

// New returns a mock of the OpenAI API with Prism's options.
func New(opts openapi.Options) (*openapi.Mock, error) {
	ops, err := operations()
	if err != nil {
		return nil, err
	}
	return openapi.FromOperations(ops, opts)
}

// BaseURL is the API's address (the specification's server); requests under it are
// answered by Handlers.
const BaseURL = "https://api.openai.com/v1"

// Handlers returns mock handlers that answer requests under BaseURL with h (New's mock,
// or any handler), as `prism mock` answers them: with the path below BaseURL.
func Handlers(h http.Handler) []mock.Handler {
	return []mock.Handler{mock.All(BaseURL+"/*", func(c *mock.Context) *mock.Response {
		var body []byte
		if c.Request.Body != nil {
			body, _ = io.ReadAll(c.Request.Body)
		}
		req := c.Request.Clone(c.Request.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.URL.Path = strings.TrimPrefix(req.URL.Path, "/v1")
		req.URL.RawPath = ""
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		res := rec.Result()
		out, _ := io.ReadAll(res.Body)
		return mock.NewResponse(out, mock.Init{Status: res.StatusCode, Header: res.Header})
	})}
}
