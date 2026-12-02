// Package stripe is the Stripe API preset: a port of stripe-mock 0.206.0
// (https://github.com/stripe/stripe-mock), Stripe's own mock HTTP server, which Stripe's
// client libraries are tested against. It answers every endpoint of Stripe's OpenAPI
// specification (the bundled spec3.json, or the beta one) with the fixtures Stripe
// publishes, validates the request parameters like the real API, honors expand[] and
// echoes the IDs and parameters of the request in the response.
//
// As an http.Handler:
//
//	h, _ := stripe.New(stripe.Options{})
//	srv := httptest.NewServer(h)
//	stripe.Key = "sk_test_123"; stripe-go's BackendConfig{URL: srv.URL}
//
// In front of an http.Client, through mock.Server (requests to api.stripe.com and
// files.stripe.com never leave the process):
//
//	server := mock.NewServer(stripe.Handlers(h)...)
//	client := server.Client()
//
// From the command line, `mock stripe` takes stripe-mock's options (-http-port 12111,
// -https-port 12112, -beta, -spec, -fixtures, -strict-version-check, -verbose ...).
//
// Like stripe-mock, the preset is stateless: a created object is not stored, and
// retrieving it returns the fixture with the requested ID.
package stripe

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"

	"mock"
	"mock/presets/stripe/internal/embedded"
	"mock/presets/stripe/internal/server"
)

// Options configure New; the zero value is stripe-mock's default.
type Options struct {
	// Beta uses the beta specification and fixtures (stripe-mock -beta).
	Beta bool
	// SpecPath and FixturesPath replace the bundled specification and fixtures (JSON).
	SpecPath, FixturesPath string
	// StrictVersionCheck rejects a Stripe-Version other than the specification's.
	StrictVersionCheck bool
	// Verbose logs the details of every request.
	Verbose bool
	// Log receives stripe-mock's log lines (default: nothing). It is shared by every
	// stub of the process.
	Log io.Writer
}

// New returns stripe-mock's handler.
func New(opts Options) (http.Handler, error) {
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	server.Output = opts.Log
	server.Version = Version
	specBytes, fixtureBytes := embedded.OpenAPISpec, embedded.OpenAPIFixtures
	if opts.Beta {
		specBytes, fixtureBytes = embedded.BetaOpenAPISpec, embedded.BetaOpenAPIFixtures
	}
	var raw []byte
	if opts.SpecPath == "" {
		raw = specBytes()
	}
	spec, err := server.LoadSpec(raw, opts.SpecPath)
	if err != nil {
		return nil, err
	}
	fixtures, err := server.LoadFixtures(fixtureBytes, opts.FixturesPath)
	if err != nil {
		return nil, err
	}
	stub, err := server.NewStubServer(fixtures, spec, opts.StrictVersionCheck, opts.Verbose)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", stub.HandleRequest)
	return &server.DoubleSlashFixHandler{Mux: mux}, nil
}

// Hosts are the hosts Handlers answers for.
var Hosts = []string{"https://api.stripe.com", "https://files.stripe.com"}

// Spec is the bundled OpenAPI specification (spec3.json, or spec3.beta.sdk.json with beta).
func Spec(beta bool) []byte {
	if beta {
		return embedded.BetaOpenAPISpec()
	}
	return embedded.OpenAPISpec()
}

// Handlers returns mock handlers that answer requests to Stripe's hosts (Hosts) with h.
func Handlers(h http.Handler) []mock.Handler {
	resolver := func(c *mock.Context) *mock.Response {
		var body []byte
		if c.Request.Body != nil {
			body, _ = io.ReadAll(c.Request.Body)
		}
		req := c.Request.Clone(c.Request.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		res := rec.Result()
		out, _ := io.ReadAll(res.Body)
		return mock.NewResponse(out, mock.Init{Status: res.StatusCode, Header: res.Header})
	}
	var out []mock.Handler
	for _, host := range Hosts {
		out = append(out, mock.All(host+"/*", resolver))
	}
	return out
}
