# Changelog

All notable changes to this project are documented in this file. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project uses
[Semantic Versioning](https://semver.org/).

## Unreleased

### Added

- `mock/presets/clickguard`: the ClickGuard Website API (clickguardforyou.com) — its own
  OpenAPI document (Website API 1.9.0) on the Prism engine, with the behaviour of its
  guide: site and read keys; leads by key, signed webhook (HMAC-SHA256) and webhook link,
  with their errors, retries by `submission_id`, test deliveries, warnings and wrapped
  bodies; online booking with state (`slot_taken` with alternatives, the 422 errors,
  cancel, `Confirm`/`Decline` for the team's part); real JPEG photos and an MP4 with range
  requests; FastAPI's 422 `{"detail": [...]}` for malformed parameters; the documented
  rate limits as an option. `mock clickguard` and `mock convert clickguard`.

### Fixed

- arm64: floating-point results identical to V8's (no fused multiply-add in
  `internal/jsf`, `postman/internal/pmjsf` and number parsing), so recorded fixtures match
  on macOS.
- Tests on Windows (toxiproxy) and on Go 1.22 (stripe timeouts); staticcheck findings.

## 0.2.0 — 2026-12-02

### Added

- `mock/postman`: Postman collections (v2.0, v2.1).
  - `FromOpenAPI` — a port of openapi-to-postmanv2 6.4.5 (Postman's OpenAPI import) with
    its json-schema-faker 0.5.0-rc15 bundle, json-schema-merge-allof 0.8.1,
    swagger2openapi 7.0.8 and the Collection SDK (postman-collection 5.3.1): OpenAPI
    3.0/3.1/3.2 and Swagger 2.0 to collections, identical to the converter's on 3685
    recorded conversions. `ConvertOptions` with the converter's options and a `Seed`.
  - `Parse`, `Collection` (`JSON`, `Indent`, `Name`, `Variables`), `ParseEnvironment`.
  - `NewMock` in two modes: `ModePostman`, a Postman mock server (the documented matching
    algorithm: `x-mock-response-code/-id/-name`, URL scoring, query parameters, header and
    body matching, ties; collection, environment, wildcard and dynamic variables; template
    helpers `$body`, `$queryParams`, `$pathSegments`, `$headers`; delay, CORS), and
    `ModePrism`, Prism's mock of a collection. `Handlers` intercepts a base URL for
    `mock.Server`. `DynamicVariables` lists Postman's dynamic variables.
- `mock postman <collection>`: a collection served as a Postman mock server
  (`-e/--environment`, `--match-body`, `--match-headers`, `--delay`, `--seed`, `--cors`).
- `mock convert <document>`: an OpenAPI/Swagger document or a preset (`openai`, `stripe`,
  `stripe:beta`, `google:<api>`) converted to a collection, with the converter's options.
- `stripe.Spec` — the bundled Stripe specification.
- `internal/jsregex`: JavaScript regular expressions with lookaround and backreferences
  (Ajv's `pattern` in the converter's example validation).
- `internal/ajv`: options `MetaSchema`, `AjvFormats`, `JSRegexp`; errors carry `SchemaPath`
  and `PropertyName`.

## 0.1.0 — 2026-12-02

### Added

- The MSW core (msw 3.0.8): request handlers (`Get`, `Post`, `Put`, `Patch`, `Delete`, `Head`,
  `Options`, `All`, `HTTP`) with string, `*regexp.Regexp` and predicate paths; resolvers with
  `Context` (params, cookies, request id, `Finalize`, `Delay`), generator resolvers and
  `Once`; responses (`Text`, `JSON`, `XML`, `HTML`, `Bytes`, `FormDataResponse`, `NewResponse`,
  `FetchResponse`, `NetworkError`, `Passthrough`); `Bypass`.
- `Server` (setupServer): an `http.RoundTripper` with `Listen`/`Close`, `Use`,
  `ResetHandlers`, `RestoreHandlers`, `ListHandlers`, `Boundary`, life-cycle events (`On`,
  `RemoveAllListeners`), unhandled request strategies ("warn", "error", "bypass", callback)
  and an optional global install over `http.DefaultTransport`.
- HTTP server mode (@mswjs/http-middleware 0.11): `*Server` is an `http.Handler`,
  `NewHTTPServer`, `Middleware` and `Server.Middleware`.
- Server-sent events (MSW's `sse`): `SSE`, `SSEContext` with `Client` (`Send`, `Dispatch`,
  `Error`, `Close`) and `Server.Connect`; `EventSource`, a Go implementation of the
  browser's EventSource for consuming streams.
- `mock/data`: a port of @msw/data 1.1.9 — collections with Standard-Schema-style
  validation (`Schema`, `JSONSchema`), queries (`Where`, `Cond`, `And`, `Or`), pagination and
  sorting, updates through drafts with mutative's patches, update/create/delete hooks,
  one/many/polymorphic relations with roles, uniqueness and cascading deletes, and
  persistence (`Persist` with memory or directory storage).
- `mock/oauth2`: a port of oauth2-mock-server 9.3.0 — an OAuth 2 / OpenID Connect server
  (`Server`, `Service` as an `http.Handler`) with discovery, JWKS, token (client
  credentials, password, authorization code with PKCE, refresh token, JWT bearer),
  authorize, userinfo, revoke, end session and introspect endpoints; a key store
  (`KeyStore.Generate`/`Add` for RSA, EC and Ed25519 keys); `Issuer.BuildToken`; service
  hooks (`On`, `Once`) and custom routes (`AddRoute`).
- `mock/google`: Google API conventions — `Status` errors (AIP-193) with the canonical codes
  and HTTP mapping, every standard error detail and the legacy `errors` list; AIP-158
  pagination (`ParsePageRequest`, `Pager`, `Paginate`) with opaque page tokens; Google-style
  JSON responses (`JSON`, `prettyPrint`).
- `mock/toxiproxy`: a port of Toxiproxy 2.13.0 — TCP proxies with latency, bandwidth,
  slow_close, timeout, reset_peer, slicer and limit_data toxics, its HTTP API and its Go
  client (`mock/toxiproxy/client`).
- `mock/ratelimit`: fixed window and token bucket policies (`Window`, `Bucket`), `Wrap` for
  resolvers, and rate limit headers (`IETF`, `GitHub`, `OpenAI`, `Anthropic`, `RetryAfter`).
- `mock/presets/stripe`: the Stripe preset, a port of stripe-mock 0.206.0 with Stripe's
  OpenAPI specification and fixtures (API version 2026-09-30.endive, and the beta ones):
  `New` (an `http.Handler`), `Handlers` (intercepts api.stripe.com and files.stripe.com)
  and `CLI`.
- `cmd/mock`: `mock stripe [options]` runs it with stripe-mock's options.
- `mock/presets/openai`: the OpenAI preset — OpenAI's specification (openai-python 3.62.2)
  on the Prism engine: `New`, `Handlers` (intercepts https://api.openai.com/v1), `Spec`;
  `mock openai [options]` with prism mock's options.
- `mock/presets/github`: the GitHub preset — the 22 recorded scenarios of @octokit/fixtures
  23.1.1 (`Scenarios`, `Fixtures`, `ParseFixtures`), `Mock` (nock-style matching: method,
  path, query, recorded headers and body; `Pending`, `Done`, `Handlers`), and a port of
  @octokit/fixtures-server 8.1.7 (`NewServer`, `CLI`, `GlobFixtures`); `mock github`.
- `mock/google/discovery`: Google Discovery documents to OpenAPI 3.0, a port of APIs-guru's
  google-discovery-to-swagger (`Convert`, `Converter`).
- `mock/presets/google`: Gmail, Drive, Calendar, Sheets, YouTube Data, FCM, Identity Toolkit,
  Places (New) and OAuth2 from their Discovery documents (google-api-go-client v0.317.0) on
  the Prism engine, with Google's errors and JSON (`New`, `API`, `APIs`, `Discovery`,
  `OpenAPI`, `Prepare`); `mock google <api>`.
- Google sign-in (`google.NewSignIn`, `mock google signin`): Google's OAuth 2.0 / OpenID
  Connect endpoints — authorization, token (code with PKCE, refresh, service account JWT,
  device), userinfo, tokeninfo, revocation, JWK set and certificates — with Google's ID
  tokens and errors.
- `openapi.FromOperations` builds mocks with different options from one `Load`.
- `cmd/mock`: `mock toxiproxy [options]` runs a Toxiproxy server with toxiproxy-server's
  options.
- `cmd/mock`: `mock oauth2 [options]` runs the OAuth 2 server with oauth2-mock-server's
  command-line options.
- `cmd/mock`: `mock serve <document>` answers an OpenAPI document or a Postman collection
  over HTTP with prism mock's options.
- `internal/urlpattern`: a port of @msw/url 0.1.3's `matchPattern`.
- `internal/whatwg`: a port of whatwg-url's URL parser (ASCII hosts), tested with
  web-platform-tests.
- `internal/js`: JavaScript string semantics (UTF-16, `decodeURIComponent`, `encodeURI`,
  `toLowerCase`), tested against Node.js.
- Replays of recorded MSW function calls and 190 ported MSW tests compared with their
  recorded request life cycle.
- `openapi`: a port of Prism 5.16's mock server (prism-http, prism-http-server) with
  @stoplight/http-spec's normalization: OpenAPI 2.0/3.x (YAML or JSON, `$ref`s, circular
  schemas) and Postman collections; routing with servers and `__server`; `Prefer` and
  `__code`/`__example`; content negotiation; static examples (json-schema-sampler);
  request validation of security, path, query, header and body (JSON, urlencoded,
  multipart); response validation with `sl-violations` and `--errors`; CORS; XML
  serialization. `Mock` is an `http.Handler`, and `Mock.Handler(baseURL)` plugs a document
  into a `mock.Server`.
- Dynamic responses in `openapi`: a port of json-schema-faker 0.5.8 (`internal/jsf`) with
  randexp, seedrandom and the `faker` keyword on faker.go, Prism's options, the document's
  `x-json-schema-faker` options, `NoFillProperties` and `Seed`.
- `testdata/prism/jsf.jsonl`: json-schema-faker as Prism runs it, recorded with seeds.
- `internal/ajv`: JSON Schema validation with Ajv 8's errors (messages, order, coercion),
  ajv-formats and drafts 7, 2019-09 and 2020-12.
- `internal/jsonv`: JavaScript-like JSON values (property order, `undefined`, number
  formatting, `JSON.stringify`/`JSON.parse`).
- GraphQL handlers (MSW's `graphql.link()`): `mock.GraphQL(endpoint)` with `Query`,
  `Mutation` and `Operation`; operation name, `*regexp.Regexp`, `GraphQLDocument` and
  `GraphQLPredicate` predicates; GET, JSON POST and multipart (file upload) requests;
  `Context.GraphQL` with the query, operation and variables;
  `application/graphql-response+json` negotiation; `mock.GetResponse`.
- `internal/graphql`: a port of graphql-js 17's lexer and parser, tested against 1,638
  documents parsed by graphql-js.
- Recordings of Prism on mock.go's own cases (`testdata/prism/extra.jsonl`), of Prism's
  schema validation (`ajv.jsonl`) and of its static sampler (`sampler.jsonl`).

- Repository: `gtr.json`, CI (tests on Linux, Windows and macOS with Go 1.22 and stable,
  85% coverage gate, staticcheck), MIT license and NOTICE for the ported projects.
- Reference recordings in `testdata/`: @msw/url `matchPattern()` calls, calls of MSW's
  pure functions and the request life cycle of MSW's Node.js tests (msw 3.0.8, @msw/url
  0.1.3), and Prism's test harness with Prism's recorded answers (Prism 5.16.0).
- Dependency: `go.yaml.in/yaml/v3` `~3.0.6` (YAML documents).
- `scripts/fixtures`: the recorders and export scripts that produce them.
- `internal/fixture`: reads the recordings, including the values JSON cannot carry
  (`undefined`, `NaN`, URLs, regular expressions, `Headers`, `Request`, `Response`, ...).
- A porting checklist test that fails when a recording contains a function or harness case
  that is not listed as ported or pending.
