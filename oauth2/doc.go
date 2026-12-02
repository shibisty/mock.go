// Package oauth2 is an OAuth 2.0 / OpenID Connect authorization server for tests and
// development: a port of oauth2-mock-server 9.3.0
// (https://github.com/axa-group/oauth2-mock-server).
//
// A Server listens on a port and serves a Service, which is an http.Handler and can also
// run on its own (in an httptest.Server, next to other handlers). The Service answers:
//
//	GET  /.well-known/openid-configuration   discovery
//	GET  /jwks                               the public keys
//	POST /token                              client_credentials, password,
//	                                         authorization_code (with PKCE), refresh_token,
//	                                         urn:ietf:params:oauth:grant-type:jwt-bearer
//	GET  /authorize                          redirects with a code (or a token)
//	GET  /userinfo, POST /revoke, GET /endsession, POST /introspect
//
// Tokens are JWTs signed by the Issuer with the keys of its KeyStore: RSA (RS256, RS384,
// RS512, PS256, PS384, PS512), EC (ES256, ES384, ES512) or Ed25519 (EdDSA). Hooks (Service.On
// and Service.Once with the Before* events) change tokens, responses and redirects;
// Service.AddRoute adds endpoints.
//
// Answers follow the JavaScript server exactly — status, headers and body — and are
// checked against recordings of it (testdata/oauth2). Values in tokens and bodies follow
// JavaScript: numbers are float64 and objects are ordered (*Object).
package oauth2
