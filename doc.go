// Package mock emulates HTTP APIs for tests and development: your own APIs and presets of
// popular services (Google, Stripe, GitHub, OpenAI, ...).
//
// mock is a port of two JavaScript projects, checked against recordings of their own test
// suites (testdata/):
//
//   - Mock Service Worker (MSW): HTTP, GraphQL and server-sent event handlers (Get, Post,
//     ..., GraphQL, SSE), request matching and mocked responses. In Go they plug into an
//     http.Client as an http.RoundTripper (like MSW's setupServer), or answer other
//     processes as an http.Handler (like @mswjs/http-middleware).
//   - Prism: answers that follow an OpenAPI document — status and example selection,
//     content negotiation, request validation and data generated from JSON Schema with the
//     faker package.
//
// The postman package (mock/postman) converts OpenAPI documents to Postman collections (a
// port of openapi-to-postmanv2) and mocks collections as a Postman mock server does.
//
// The tlscert package (mock/tlscert) is mkcert: a local certificate authority and
// locally-trusted certificates for HTTPS mocks.
//
// The data package (mock/data) keeps state for handlers: a port of @msw/data, with
// collections, queries, relations and persistence. The oauth2 package (mock/oauth2) is an
// OAuth 2.0 / OpenID Connect server for the sign-in and token flows: a port of
// oauth2-mock-server. The google package (mock/google) holds Google's API conventions
// (AIP-193 errors, AIP-158 pagination), the ratelimit package rate limits with the
// providers' headers, and the toxiproxy package network failures (a port of Toxiproxy).
//
// Presets mock popular services (mock/presets/...): a port of the provider's own mock server
// where there is one (Stripe's stripe-mock, GitHub's @octokit/fixtures-server), otherwise
// the provider's official specification on the OpenAPI engine (OpenAI; Google's Discovery
// documents, converted by mock/google/discovery), with the conventions the provider
// documents (error format, OAuth 2.0 sign-in). Presets are stateless, as those servers.
//
// See README.md for the commands of the mock tool, the reference recordings and the plan.
package mock
