// Package openapi answers HTTP requests from an OpenAPI 2.0 or 3.x document, or a Postman
// collection, the way Prism's mock server (`prism mock`) does.
//
// It is a port of Prism 5.16 (prism-http and prism-http-server) together with the libraries
// whose behaviour shapes Prism's answers: @stoplight/http-spec (document normalization),
// @stoplight/json-schema-sampler (static examples), Ajv 8 with ajv-formats (validation,
// internal/ajv), json-schema-merge-allof, negotiator and the micri HTTP layer. The tests
// replay Prism's own test harness and further cases recorded against Prism
// (testdata/prism).
//
// A Mock routes a request to an operation, checks its security requirements and validates
// its parameters and body, then picks a response: the one asked for with
// "Prefer: code=..., example=..." (or ?__code= and ?__example=), else the lowest 2XX,
// default or first one; the media type is negotiated with the Accept header and the body is
// the example or a sample built from the schema. Errors are answered with
// application/problem+json documents identical to Prism's; validation findings that do not
// stop the answer are reported in the sl-violations header.
//
// Use a Mock as an http.Handler, or plug it into a mock.Server with Handler.
package openapi
