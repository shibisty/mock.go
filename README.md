# mock

Emulate HTTP APIs in Go tests and during development: your own APIs, and presets of popular
services — Google, Stripe, GitHub, OpenAI and more.

mock is a port of two JavaScript projects, checked against recordings of their own test
suites:

- **[Mock Service Worker](https://github.com/mswjs/msw)** (MSW) — request handlers, request
  matching, mocked responses. In Go they plug into an `http.Client` as an `http.RoundTripper`
  (the equivalent of MSW's `setupServer`), or run as an HTTP server for other processes.
- **[Prism](https://github.com/stoplightio/prism)** — answers that follow an OpenAPI
  document: status and example selection, content negotiation, request validation, and data
  generated from JSON Schema with [faker](https://github.com/shibisty/faker.go).

State lives in `mock/data`, a port of [@msw/data](https://github.com/mswjs/data): collections
of records with queries, updates, relations and persistence.

Presets mock popular services. Where a provider has its own mock server, the preset is a
port of it (stripe-mock, @octokit/fixtures-server); otherwise it is the service's official
specification on the OpenAPI engine (OpenAI, Google's Discovery documents), plus the
behaviour the provider documents: its error format, OAuth 2.0 sign-in, rate-limit headers.
Presets are stateless, as the mock servers they port: build state on top with `mock/data`.
A seed makes generated answers repeat from run to run.

> **Status: 0.3.0.** The MSW and Prism cores, shared provider behaviour (state, OAuth 2.0,
> Google conventions, network failures, rate limits), the first wave of presets — Stripe,
> OpenAI, GitHub, Google APIs and Google sign-in — Postman (OpenAPI → collection,
> collections mocked as a Postman mock server) and HTTPS (mkcert's local CA) are done. The
> desktop and mobile app is [Mock Studio](https://github.com/shibisty/mock.go-gui); Gemini
> and the next waves are to come; see [the plan](#plan).

| Command | What it serves |
|---|---|
| `mock serve <document>` | an OpenAPI 2.0/3.x document or a Postman collection, as `prism mock` |
| `mock postman <collection>` | a Postman collection's saved examples, as a Postman mock server |
| `mock cert [hosts]` | locally-trusted development certificates and the local CA (mkcert: `-install`, `-uninstall`, `-CAROOT`, `-ecdsa`, `-client`, `-pkcs12`, `-csr`) |
| `mock convert <document>` | an OpenAPI/Swagger document or a preset (`openai`, `stripe`, `google:<api>`) converted to a Postman collection |
| `mock stripe` | the Stripe API (stripe-mock's options) |
| `mock openai` | the OpenAI API (`prism mock`'s options) |
| `mock github` | GitHub's recorded scenarios (octokit-fixtures-server's options) |
| `mock google <api>` | a Google API (`gmail:v1`, `drive:v3`, …) or `signin` |
| `mock oauth2` | an OAuth 2.0 / OpenID Connect server (oauth2-mock-server's options) |
| `mock toxiproxy` | a Toxiproxy server: TCP proxies with network failures |

## Usage

```go
srv := mock.NewServer(
	mock.Get("https://api.example.com/user/:id", func(c *mock.Context) *mock.Response {
		return mock.JSON(map[string]string{"id": c.Param("id"), "name": "John"})
	}),
)
srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"})
defer srv.Close()

client := srv.Client() // or ListenOptions{Global: true} to intercept http.DefaultTransport
resp, _ := client.Get("https://api.example.com/user/42") // 200 {"id":"42","name":"John"}
```

| MSW | mock |
|---|---|
| `http.get(path, resolver, { once: true })` | `mock.Get(path, resolver, mock.Once())`; also `Post`, `Put`, `Patch`, `Delete`, `Head`, `Options`, `All`, `HTTP(method, ...)` |
| path: string with `:params`, `*`, `?`/`+`/`*` modifiers; RegExp; predicate | `string`, `*regexp.Regexp`, `mock.Predicate` |
| resolver `({ request, params, cookies, requestId, finalize })` | `func(c *mock.Context) *mock.Response`: `c.Request` (`*http.Request`), `c.Param(name)`, `c.Params`, `c.Cookies`, `c.RequestID`, `c.Finalize(fn)` |
| return nothing to fall through | return `nil` |
| `throw response` / `throw error` | `panic(response)` / `panic(err)` (500 "Unhandled Exception") |
| generator resolver (`function*`) | `func(c *mock.Context, yield func(*mock.Response) bool) *mock.Response` |
| `HttpResponse.text/json/xml/html/arrayBuffer/formData`, `new HttpResponse()`, `new Response()` | `mock.Text`, `JSON`, `XML`, `HTML`, `Bytes`, `FormDataResponse`, `NewResponse`, `FetchResponse` with `mock.Init{Status, StatusText, Header}` |
| `HttpResponse.error()`, `passthrough()`, `bypass(request)`, `delay()` | `mock.NetworkError()`, `mock.Passthrough()`, `mock.Bypass(req)`, `c.Delay()` / `c.DelayInfinite()` |
| `setupServer(...)`, `listen({ onUnhandledFrame })`, `close()` | `mock.NewServer(...)`, `Listen(ListenOptions{OnUnhandledRequest})` (`"warn"`, `"error"`, `"bypass"`, `UnhandledFunc`), `Close()` |
| `use`, `resetHandlers`, `restoreHandlers`, `listHandlers` | `Use`, `ResetHandlers`, `RestoreHandlers`, `ListHandlers` |
| `server.boundary(fn)` | `b := srv.Boundary()`; requests with `b.Context(ctx)` or `b.Client()` use its handlers |
| `server.events.on(type, fn)` | `srv.On(type, func(mock.Event))`, `RemoveAllListeners` |

Differences that come from Go rather than from MSW: requests are `*http.Request`; requests
are intercepted where the server is the transport (or `http.DefaultTransport` with `Global`);
messages start with `[mock]`; a JSON body keeps Go's order of map keys; a `null` response body
and an empty one are the same to an `http.Client`.

## GraphQL

```go
api := mock.GraphQL("https://api.example.com/graphql") // or "*", or a *regexp.Regexp
srv := mock.NewServer(
	api.Query("GetUser", func(c *mock.Context) *mock.Response {
		id := c.GraphQL.Variables["id"]
		return mock.JSON(map[string]any{"data": map[string]any{"user": map[string]any{"id": id}}})
	}),
	api.Operation(func(c *mock.Context) *mock.Response { // any operation, anonymous ones too
		return mock.JSON(map[string]any{"errors": []any{map[string]any{"message": "not mocked"}}})
	}),
)
```

| MSW | mock |
|---|---|
| `graphql.link(url)` | `mock.GraphQL(url)` |
| `.query(name, resolver)`, `.mutation(...)`, `.operation(resolver)` | `.Query(predicate, resolver, opts...)`, `.Mutation(...)`, `.Operation(resolver, opts...)` |
| predicate: operation name, RegExp, `DocumentNode` / `TypedDocumentString`, custom function | `string`, `*regexp.Regexp`, `mock.GraphQLDocument(source)`, `mock.GraphQLPredicate` |
| resolver `({ query, operationName, variables, cookies })` | `c.GraphQL.Query`, `OperationName`, `OperationType`, `Variables` (files of multipart requests are `*mock.MultipartFile`), `RawVariables` (the variables JSON as sent); `c.Cookies` |
| `getResponse(handlers, request)` | `mock.GetResponse(handlers, req)` |

Requests are recognised the way MSW does: `GET` with `query`/`variables`/`operationName` in
the URL, `POST` with a JSON body, and multipart uploads (the GraphQL multipart request spec).
Queries are parsed with a port of graphql-js 17's parser, so a malformed query is reported
with graphql-js's syntax error. Responses made with `mock.JSON` switch to
`application/graphql-response+json` when the client prefers it. Subscriptions (GraphQL over
WebSocket) come with WebSocket support.

## HTTP server

The same handlers can answer other processes — a browser app, a service written in another
language — over HTTP, as [@mswjs/http-middleware](https://github.com/mswjs/http-middleware)
does for MSW:

```go
srv := mock.NewServer(mock.Get("/user", resolver)) // a Server is an http.Handler
http.ListenAndServe(":9090", srv)                  // unmocked requests get 404 {"error":"Mock not found"}

handler := mock.Middleware(handlers...)(yourMux)   // or mock what the handlers answer, the rest goes on
```

| @mswjs/http-middleware | mock |
|---|---|
| `createServer(...handlers)` | `mock.NewHTTPServer(handlers...)`, or any `*mock.Server` (its `Use`, `ResetHandlers`, ... apply) |
| `createMiddleware(...handlers)` | `mock.Middleware(handlers...)`, `srv.Middleware(next)` |

Relative handler paths resolve against the request's origin, so `mock.Get("/user", …)`
answers `GET /user` on any host. A resolver error answers 500 with its message; a
`mock.NetworkError()` drops the connection.

## Server-sent events

`mock.SSE` is MSW's `sse` handler: the resolver gets the client to send events to and the
server to connect to, and the stream stays open until either side closes it.

```go
mock.SSE("https://api.example.com/events", func(c *mock.SSEContext) {
	c.Client.Send(mock.SSEMessage{Event: "status", ID: "1", Data: map[string]any{"ok": true}})
	go func() { time.Sleep(time.Second); c.Client.Close() }()
})

// Or pass the real stream through, rewriting some of its events.
mock.SSE("https://api.example.com/events", func(c *mock.SSEContext) {
	src := c.Server.Connect()
	src.AddEventListener("message", func(e *mock.SSEEvent) {
		e.PreventDefault()
		c.Client.Send(mock.SSEMessage{Data: strings.ToUpper(e.Data)})
	})
})
```

A handler answers only requests with `Accept: text/event-stream`, like MSW. To consume a
stream in Go there is `mock.NewEventSource`, an implementation of the browser's EventSource
(the HTML standard's parser, `Last-Event-ID`, `retry:` and reconnection, ready states).
MSW's SSE tests run in a browser, so they are not in the recordings; `sse_test.go` ports them
to `mock.EventSource`, except the ones about the browser console.

## Data

`mock/data` is [@msw/data](https://github.com/mswjs/data) 1.1.9: collections of records
described by a schema, with a Prisma-like query syntax and Drizzle-like relations, so that
handlers keep state — what a `POST` creates, a `GET` returns.

```go
users := data.NewCollection(userSchema)   // a data.Schema: data.JSONSchema(...), or your own
posts := data.NewCollection(postSchema)
users.DefineRelations(data.Many("posts", posts))
posts.DefineRelations(data.One("author", users, data.OnDeleteCascade()))

post, _ := posts.Create(map[string]any{"title": "First"})
john, _ := users.Create(map[string]any{"id": 1, "name": "John", "posts": []any{post}})

post.Get("author.name")                                        // "John": relations resolve when read
users.FindMany(data.Where(data.Cond{"name": "John"}), data.OrderBy("id", data.Desc), data.Take(10))
users.Update(john, func(d *data.Draft) { d.Set("name", "Johnatan"); d.Push("posts", other) })
users.Delete(data.Where(data.Cond{"id": func(v any) bool { return v.(float64) > 10 }}))
```

| @msw/data | mock/data |
|---|---|
| `new Collection({ schema, extensions })` | `data.NewCollection(schema, extensions...)` |
| a Standard Schema (Zod, Valibot, ...) | `data.Schema` (`Validate(value) (any, error)`); `data.JSONSchema(doc)` validates with Ajv's semantics |
| `create`, `createMany`, `findFirst`, `findMany`, `update`, `updateMany`, `delete`, `deleteMany`, `count`, `all`, `clear` | the same methods; options are `data.Strict()`, `Take`, `Skip`, `Cursor`, `OrderBy(path, dir)` |
| `(q) => q.where({ ... }).or(...)`, `new Query(fn)` | `data.Where(data.Cond{...}).Or(...)`, `data.NewQuery(fn)` |
| `data(draft) { draft.a.b = 1; draft.list.push(x) }` | `func(d *data.Draft) { d.Set("a.b", 1); d.Push("list", x) }` (`Get`, `Delete`, `Splice`, `Len`) |
| `defineRelations(({ one, many }) => ({ ... }))` | `DefineRelations(data.One(path, c, opts...), data.Many(...))`; `Role`, `Unique`, `OnDeleteCascade` |
| `hooks.on('create' \| 'update' \| 'delete', fn)`, `earlyOn` | `Hooks.OnCreate`, `OnUpdate`, `OnDelete`, `EarlyOn...`; `PreventDefault` cancels |
| `persist()` (localStorage, on page hide) | `data.Persist(storage)` with `MemoryStorage` or `DirStorage`, saved by `Flush()` |
| `sync()` (BroadcastChannel between tabs) | — (browser only) |

Values follow JavaScript: numbers are `float64`, objects are `*data.Object` (ordered),
arrays `[]any`, and related records `*data.Record`; Go maps, structs and slices passed in
are converted (maps by sorted key). Records marshal to JSON, so `mock.JSON(record)` answers
with one. Update hooks see every change mutative would report, in its order, and preventing
one reverts it. Collections are not safe for concurrent use: guard the related ones with one
mutex, as handlers run in parallel.

What differs, besides the Go API: when an `updateMany` changes, through relational
properties, foreign records that several owners share, the order of the foreign records'
update hooks can differ from JavaScript (there those updates run without being awaited);
the records end up the same.

## OAuth 2.0 / OpenID Connect

`mock/oauth2` is [oauth2-mock-server](https://github.com/axa-group/oauth2-mock-server)
9.3.0: an OAuth 2 authorization server with OpenID Connect discovery, for tests of code that
signs users in or calls APIs with tokens. It issues signed JWTs for every grant
(`client_credentials`, `password`, `authorization_code` with PKCE, `refresh_token`,
`urn:ietf:params:oauth:grant-type:jwt-bearer`) and answers the discovery document, JWKS,
`/authorize`, `/userinfo`, `/revoke`, `/endsession` and `/introspect`.

```go
srv, _ := oauth2.NewServer(oauth2.Options{})
srv.Issuer().Keys().Generate("RS256")       // or Add(jwk) with a JSON web key
srv.Start(0, "localhost")                   // the issuer becomes http://localhost:<port>
defer srv.Stop()

token, _ := srv.Issuer().BuildToken(oauth2.TokenOptions{ScopesOrTransform: "read write"})
srv.Service().On(oauth2.BeforeTokenSigning, func(t *oauth2.Token, r *oauth2.Request) {
	t.Payload.Set("sub", "user-42")
})
```

`oauth2.Service` is an `http.Handler`, so it can also run inside an `httptest.Server` or
next to other handlers. From the command line, `mock oauth2` takes oauth2-mock-server's
options (`-a`, `-p`, `-c`, `-k`, `--jwk`, `--save-jwk`, `--issuer-url-trailing-slash`).

| oauth2-mock-server | mock/oauth2 |
|---|---|
| `new OAuth2Server(key, cert, { endpoints })` | `oauth2.NewServer(oauth2.Options{KeyFile, CertFile, Endpoints, TrailingSlash})` |
| `server.start(port, host)`, `stop()`, `address()` | `Start`, `Stop`, `Address` |
| `issuer.keys.generate(alg, { kid, crv })`, `add(jwk)`, `get(kid)`, `toJSON(private)` | `Keys().Generate(alg, oauth2.GenerateOptions{Kid, Crv})`, `Add`, `Get`, `Keys(private)` |
| `issuer.buildToken({ kid, scopesOrTransform, expiresIn })` | `BuildToken(oauth2.TokenOptions{...})` |
| `service.on('beforeTokenSigning', fn)`, `once`, other events | `Service().On(oauth2.BeforeTokenSigning, fn)`, `Once`; the handler types are checked |
| `service.addRoute(method, path, handler)` | `AddRoute(method, path, func(*oauth2.Request, *oauth2.ResponseWriter) error)` |

Keys are RSA (RS256/384/512, PS256/384/512), EC (ES256/384/512) and Ed25519 (EdDSA),
exported with jose's member order. RS256 and EdDSA tokens are byte for byte those of the
JavaScript server; ES and PS signatures are random in both.

## Google API conventions

`mock/google` is what Google's APIs share, for the Google presets and for your own
Google-style APIs: errors (AIP-193), pagination (AIP-158) and Google's JSON formatting.

```go
mock.Get("/v1/shelves/:shelf/books", func(c *mock.Context) *mock.Response {
	req, err := google.ParsePageRequest(c.Request)  // pageSize, pageToken, skip
	if err != nil {
		return err.Response(c.Request)
	}
	page, next, err := google.Paginate(google.Pager{MaxPageSize: 100}, books, req, c.Param("shelf"))
	if err != nil {
		return err.Response(c.Request)              // 400 INVALID_ARGUMENT
	}
	return google.JSON(c.Request, listBooksResponse(page, next))
})

google.Errorf(google.NotFound, "Book %q not found.", name).With(
	google.ErrorInfo{Reason: "BOOK_NOT_FOUND", Domain: "library.googleapis.com"},
).Response(c.Request)
```

- `Status` is `google.rpc.Status` as the HTTP/JSON APIs write it:
  `{"error": {"code": 404, "message": ..., "status": "NOT_FOUND", "details": [...]}}`, with
  every standard detail type (`ErrorInfo`, `RetryInfo`, `DebugInfo`, `QuotaFailure`,
  `PreconditionFailure`, `BadRequest`, `RequestInfo`, `ResourceInfo`, `Help`,
  `LocalizedMessage`, or `Any`) in the proto3 JSON mapping (int64 as strings, durations as
  `"1.500s"`, sorted map keys), and the `errors` list of the discovery-based APIs (Drive,
  Gmail, Calendar, YouTube). Codes map to HTTP statuses as Google's canonical mapping does.
- `Pager` follows AIP-158: page size 0 means the default (50), larger sizes are capped (1000),
  negative ones are `INVALID_ARGUMENT`; page tokens are opaque and URL-safe, and a token
  used with other arguments (parent, filter, order) is `INVALID_ARGUMENT`; `skip` skips
  resources; the last page has no `nextPageToken`.
- `JSON` writes like Google's front end: indented with two spaces unless the request has
  `prettyPrint=false` (the client libraries send it), `application/json; charset=UTF-8`.

The canonical code mapping and the paging error messages come from gapic-showcase (Google's
reference server for client generators); the detail types from googleapis'
`google/rpc/error_details.proto`. Google's Node.js client libraries read what this package
writes: see the recordings below. The front end's exact output could not be recorded here
(Google's hosts are not reachable from where the recordings are made), so these details
are not checked against it: the member order `code`, `message`, `errors`, `status`,
`details`, the trailing newline of indented bodies and the `Vary` header.

## Network failures (Toxiproxy)

`mock/toxiproxy` is [Toxiproxy](https://github.com/Shopify/toxiproxy) 2.13.0: TCP proxies
that add latency, limit bandwidth, cut, slice or reset connections — between your code
and a mock server — controlled through Toxiproxy's HTTP API, so Toxiproxy's clients work
with it (`mock/toxiproxy/client` is its Go client).

```sh
mock toxiproxy -port 8474 -config proxies.json    # toxiproxy-server's options
```

```go
c := client.NewClient("localhost:8474")
p, _ := c.CreateProxy("stripe", "localhost:4011", "localhost:4010")
p.AddToxic("slow", "latency", "downstream", 1, client.Attributes{"latency": 1000, "jitter": 100})
p.AddToxic("cut", "timeout", "upstream", 0.1, client.Attributes{"timeout": 0})   // 10% hang
```

The toxics are Toxiproxy's: `latency`, `bandwidth`, `slow_close`, `timeout`,
`reset_peer`, `slicer`, `limit_data`. Differences: net/http's router instead of
gorilla/mux (same routes, statuses and bodies), a small zerolog-compatible logger, no
Prometheus metrics.

## Rate limits

`mock/ratelimit` limits a resolver the way providers do and writes their headers:

```go
hourly := ratelimit.NewWindow(5000, time.Hour)           // GitHub: fixed hourly window
perMinute := ratelimit.NewBucket(60, time.Minute)        // OpenAI, Anthropic: refilling bucket

mock.Get("/user", ratelimit.Wrap(hourly, getUser, ratelimit.Options{
	Headers:  []ratelimit.HeaderFunc{ratelimit.GitHub("core")},
	Exceeded: func(c *mock.Context) *mock.Response { return githubError(c, 403, "API rate limit exceeded") },
}))
```

Headers: `IETF` (the draft's `RateLimit-Policy` / `RateLimit`, draft 12), `GitHub`
(`x-ratelimit-limit`, `-remaining`, `-used`, `-reset`, `-resource`), `OpenAI`
(`x-ratelimit-limit-requests`, `-remaining-`, `-reset-` as `"6m0s"`), `Anthropic`
(`anthropic-ratelimit-*-limit`, `-remaining`, `-reset` in RFC 3339, tokens rounded to
thousands) and `RetryAfter`. Clients are told apart by `Authorization`, or by IP address;
requests can cost more than 1 (`Options.Cost`, e.g. tokens or GitHub's points), and
`Exhaust` limits a client on demand. The token bucket is golang.org/x/time/rate
(`internal/rate`, with its tests). Each preset brings its provider's error body.

## Presets

Each preset is its own package (`mock/presets/stripe`, `.../openai`, `.../github`,
`.../google`); a binary carries only the specifications of the presets it imports.

| Preset | Source | Checked against |
|---|---|---|
| Stripe | stripe-mock 0.206.0 (port) | stripe-mock's tests; stripe-python 16.0.0's 1,029 requests |
| OpenAI | openai-python 3.62.2's specification on the Prism engine | Prism 5.16.0 on openai-python's 907 requests |
| GitHub | @octokit/fixtures 23.1.1 and @octokit/fixtures-server 8.1.7 (port) | 110 recorded fixtures-server exchanges |
| Google APIs | Discovery documents (google-api-go-client v0.317.0) on the Prism engine | googleapis-common calling all 336 methods |
| Google sign-in | Google's openid-configuration and documentation | google-auth-library 11.3.4's flows |

### Stripe

`mock/presets/stripe` is [stripe-mock](https://github.com/stripe/stripe-mock) 0.206.0,
Stripe's own mock server (the one Stripe's client libraries are tested against), with
Stripe's OpenAPI specification and fixtures for API version `2026-09-30.endive` bundled.
Every endpoint answers with Stripe's fixture objects; request parameters are validated
like the real API (form encoding, types, required parameters, `Authorization` with a test
key); `expand[]` expands; IDs from the path and parameters from the request are echoed.

```go
h, _ := stripe.New(stripe.Options{})            // an http.Handler (Beta, SpecPath, FixturesPath, ...)
srv := mock.NewServer(stripe.Handlers(h)...)     // or intercept api.stripe.com and files.stripe.com
srv.Listen()
client := srv.Client()
```

```sh
mock stripe -http-port 12111                     # stripe-mock's options: -https-port, -beta, -spec, ...
```

Like stripe-mock, the preset is stateless: creating an object does not store it. It passes
stripe-mock's own tests, and gives stripe-mock's answer to every request stripe-python
16.0.0's test suite sends (1,029 distinct requests); stripe-python's 4,223 tests pass
against `mock stripe` as against stripe-mock. Differences: stripe-mock's log lines go to
`Options.Log` (nothing by default) instead of standard output, `CLI` stops with its context,
and the bundled specifications are stored gzipped.

### OpenAI

`mock/presets/openai` is OpenAI's OpenAPI specification — the one the official SDKs are
generated from and tested with (`api_reference/openapi.transformed.yml` of openai-python
3.62.2, specification 2.3.0) — answered by mock.go's Prism engine, as `prism mock`
answers it: the specification's examples (or generated data with `Dynamic`), request
validation with `sl-violations`.

```go
m, _ := openai.New(openapi.Options{})          // an http.Handler (*openapi.Mock)
srv := mock.NewServer(openai.Handlers(m)...)   // or intercept https://api.openai.com/v1
```

```sh
mock openai -p 4010                            # prism mock's options
```

Prism's answers to every request of openai-python's API tests (907 distinct requests) are
recorded, and the preset gives the same status, headers and body for all of them;
openai-python's API tests pass and fail against `mock openai` exactly as against Prism.
OpenAI's SDKs are now tested against Steady, Stainless's mock server, rather than Prism:
110 of those 8,842 tests expect Steady's behaviour and fail against both. There are no
streamed (SSE) answers, as in Prism; the specification loads in a few seconds, once per
process.

### GitHub

`mock/presets/github` plays GitHub's own recorded API traffic: the 22 scenarios of
@octokit/fixtures 23.1.1 (real requests to api.github.com and their responses, normalized;
Octokit's SDKs are tested with them) — repositories, issues and labels, pagination,
releases and binary assets, search, Git refs, errors, renamed repositories and more.

```go
fixtures, _ := github.Fixtures("get-repository")
m := github.NewMock(fixtures, nil)              // @octokit/fixtures' mock (nock)
srv := mock.NewServer(m.Handlers()...)          // intercepts https://api.github.com
// ... the code under test ...
err := m.Done()                                 // "Mocks not yet satisfied: ..." if not
```

```sh
mock github --port 3000                         # octokit-fixtures-server's options
curl -XPOST localhost:3000/fixtures -H 'content-type: application/json' \
  -d '{"scenario":"get-repository"}'            # {"id":"…","url":"http://localhost:3000/api.github.com/…"}
```

As with nock, each recorded request is answered once, in any order, when its method, path,
query, recorded request headers and body match. `NewServer` (and `mock github`) is a port
of @octokit/fixtures-server 8.1.7, which serves the scenarios to clients in any language:
load a scenario, then send its requests in order under the returned URL; URLs in the
responses point back to the server. Its answers — loaded scenarios, every request of every
scenario, and its errors (unknown scenario, missing `Accept`, wrong next request, no
match) — are recorded, and the preset gives the same status, headers and body for all 110.

### Google

`mock/presets/google` serves Google's REST APIs from Google's own Discovery documents
(those of google-api-go-client v0.317.0): Gmail (`gmail:v1`), Drive (`drive:v3`),
Calendar (`calendar:v3`), Sheets (`sheets:v4`), YouTube Data (`youtube:v3`), Firebase
Cloud Messaging (`fcm:v1`), Firebase Authentication (`identitytoolkit:v1`), Places (New)
(`places:v1`) and OAuth2 userinfo (`oauth2:v2`). Each document is converted to OpenAPI
3.0 by `mock/google/discovery` and answered by the Prism engine, with Google's conventions
on top: `google.rpc.Status` errors (401 UNAUTHENTICATED with an `ErrorInfo` for a missing
credential, 400 INVALID_ARGUMENT with a `BadRequest` for an invalid request, 404
NOT_FOUND), and JSON indented unless the request says `prettyPrint=false`.

```go
api, _ := google.New("gmail:v1", google.Options{})   // an http.Handler
srv := mock.NewServer(api.Handlers()...)              // intercepts https://gmail.googleapis.com/
```

```sh
mock google drive:v3 -p 4010                          # prism mock's options; --prism-errors
```

What the preset adds to a document, and why: methods whose path has a reserved parameter
(`v1/{+name}`, which holds slashes) use their `flatPath` (`v1/places/{placesId}`); inline
request and response schemas get a name (Identity Toolkit has one, which the converter
rejects); API keys (`key=`, `X-Goog-Api-Key`) are accepted wherever OAuth 2 is; media
upload methods accept JSON metadata; and where Prism's sampler gives up on a large schema
(Sheets' `Spreadsheet`) the answer is generated from the required properties. Media
upload (`/upload/...`) and download bodies, `fields` and batch requests are not modelled.

Google's own Node.js client (googleapis-common 9.3, which builds the client from the same
Discovery document) calls every method of the nine APIs — 336 — against `mock google`, and
every call succeeds; the recorded requests are replayed in the tests.

Google sign-in (`google.NewSignIn`, `mock google signin`) is Google's OAuth 2.0 and OpenID
Connect: the openid-configuration Google publishes, the authorization endpoint (consent is
given at once: it redirects back with `code`, `state`, `iss` and the granted scopes;
implicit, fragment and form_post responses too), the token endpoint (authorization code
with PKCE, refresh tokens, service account JWT assertions — for an access token, or an ID
token with `target_audience` — and the device flow), userinfo (OpenID Connect and oauth2
v2), tokeninfo, revocation, and the signing keys as a JWK set (`oauth2/v3/certs`) and as
certificates (`oauth2/v1/certs`). ID tokens are RS256 with Google's claims (`iss`, `azp`,
`aud`, `sub`, `at_hash`, `hd`, `email`, `email_verified`, `nonce`, profile claims, `iat`,
`exp`); error codes and messages follow Google's documentation.

```go
signin := google.NewSignIn(google.SignInOptions{Users: []google.User{{Sub: "42", Email: "a@example.com", EmailVerified: true}}})
srv := mock.NewServer(signin.Handlers()...)      // accounts.google.com, oauth2.googleapis.com ...
idToken := signin.IDToken(google.DefaultUser, "client-id", []string{"openid", "email"}, "", "") // no flow
```

There is no official mock to port, so the check is Google's own library: google-auth-library
11.3 runs its flows against `mock google signin` with its default endpoints (sign-in URL,
code exchange with PKCE, `verifyIdToken` against the certificates, the JWK set, tokeninfo,
userinfo, refresh, revocation, service account access and ID tokens, and the errors), and
every step passes.

`mock/google/discovery` is a port of APIs-guru's google-discovery-to-swagger (the converter
behind APIs.guru's googleapis.com specifications): for all 654 Discovery documents of
google-api-go-client it writes the same OpenAPI document, byte for byte, and rejects the
same three with the same error.

## OpenAPI

`mock/openapi` answers requests from an OpenAPI 2.0 or 3.x document (YAML or JSON) or a
Postman collection the way `prism mock` does: it picks the route, validates the request
(security, path, query, header and body against the schemas), selects the response by
`Prefer: code=…, example=…` (or `?__code=`, `?__example=`), negotiates the media type and
returns the example, or a sample built from the schema. Invalid requests get Prism's
`application/problem+json` answers; response violations are reported in `sl-violations`.

```go
m, err := openapi.New(spec, openapi.Options{}) // Options mirror prism's flags: Errors, NoCORS, ...
srv := mock.NewServer(m.Handler("https://petstore.example.com/v1"))
srv.Listen()
resp, _ := srv.Client().Get("https://petstore.example.com/v1/pets/7")
```

`*openapi.Mock` is also an `http.Handler`, for running it as a server. The `mock` command
does that with prism's options:

```sh
go install mock/cmd/mock    # or: go run ./cmd/mock
mock serve petstore.yaml                       # http://127.0.0.1:4010, like prism mock
mock serve -d --seed 42 -p 8080 https://example.com/openapi.yaml
```

Options: `-p/--port`, `-h/--host`, `-d/--dynamic`, `--cors` (`--cors=false`), `--errors`,
`--seed`, `--ignore-examples`, `--json-schema-faker-fillProperties=false`, `-v/--verboseLevel`
(`info`, `silent`); `-m/--multiprocess` is accepted and ignored.

Dynamic answers (`Options{Dynamic: true}`, `Prefer: dynamic=true`) are generated from the
schema by a port of json-schema-faker 0.5.8 with Prism's options: random strings for
patterns (randexp), formats, `x-faker` / `faker` keywords answered by
[faker](https://github.com/shibisty/faker.go), the document's `x-json-schema-faker` options
and `NoFillProperties`. `Options{Seed: "…"}` (prism's `--seed`) makes every dynamic answer
the same from run to run.

Differences from Prism:

- requests that would crash Prism's process (a missing optional array header, a
  `label`/`matrix` value without its prefix) skip the validation that failed; a request
  with invalid JSON gets micri's 400 answer instead of no answer;
- the document's `x-json-schema-faker` options and `NoFillProperties` are applied. Prism
  5.16 sets them on a second copy of json-schema-faker (its CLI pins 0.5.9, the mocker
  0.5.8), so they have no effect there; the harness cases that describe them pass here;
- with a seed, faker is seeded too (Prism leaves it random), so `x-faker` values repeat as
  well; faker results that are dates become ISO strings;
- an untyped top-level schema is copied without Prism's internal `__bundled__` key.

## Postman

`mock/postman` works with Postman collections (v2.0 and v2.1).

**OpenAPI → collection.** `postman.FromOpenAPI` is a port of
[openapi-to-postmanv2](https://github.com/postmanlabs/openapi-to-postman) 6.4.5, the converter
behind Postman's OpenAPI import, with the libraries that decide its output (its patched
json-schema-faker 0.5.0-rc15, json-schema-merge-allof, swagger2openapi 7.0.8 for Swagger 2.0,
js-yaml's loading rules, Ajv for example validation, the Collection SDK). Checked against
recordings: 3685 conversions of its test documents and mock.go's own (OpenAPI 3.0, 3.1, 3.2,
Swagger 2.0; five option sets, `Math.random` seeded) give the same collection, byte for
byte, and the same errors. That also turns a mock into a collection: `mock convert openai`,
`mock convert stripe`, `mock convert google:gmail:v1`, or any document.

```go
c, err := postman.FromOpenAPI(spec, postman.ConvertOptions{FolderStrategy: "Tags", Seed: "42"})
os.WriteFile("api.postman_collection.json", c.Indent("\t"), 0o644)
```

```sh
mock convert petstore.yaml -o petstore.postman_collection.json --folder-strategy Tags
```

`ConvertOptions` are the converter's options (folder strategy, request names, parameters from
schemas or examples, optional parameters, webhooks, …); `Seed` makes generated values and IDs
repeat from run to run.

**Collection → mock.** `postman.Parse` reads a collection (or the Postman API's
`{"collection": …}`), `postman.NewMock` mocks it in one of two modes:

- `ModePostman` (`mock postman <collection>`) answers with the saved examples, as a Postman
  mock server: by method, `x-mock-response-code`, `x-mock-response-id`,
  `x-mock-response-name`, then by URL — 100 points, minus 5 for a trailing slash, 10 for case,
  15 for both, 20 for wildcard variables, 21 for alphanumeric IDs, 25 for IDs and a trailing
  slash, 30 for a "document distance" match — query parameters, and header and body matching
  (`MatchBody`, `MatchHeaders`, or the `x-mock-match-request-body` and
  `x-mock-match-request-headers` request headers); the highest score wins, ties go to the
  lowest ID with status 200. Collection and environment variables (`-e env.json`) are filled
  in; variables that are neither (`{{userId}}` in `/users/{{userId}}`) capture a path
  segment and can be echoed in the response; dynamic variables (`{{$randomFullName}}`,
  `{{$guid}}`, `{{$timestamp}}`, all 118 of them) are drawn from faker for every response; the
  template helpers `{{$body 'a.b' 'default'}}`, `{{$queryParams 'q'}}`, `{{$pathSegments '1'}}`
  and `{{$headers 'name'}}` fill in parts of the request. No match is Postman's 404
  `mockRequestNotFoundError`. Options: `Delay` (a fixed network delay), `NoCORS`, `Seed`.
- `ModePrism` answers as `prism mock <collection>` (`mock serve <collection>`): request
  validation, examples and data generated from the examples' JSON schemas.

```go
c, _ := postman.Parse(data)
m, _ := postman.NewMock(c, postman.MockOptions{Environment: map[string]string{"baseUrl": "https://api.test"}})
srv := mock.NewServer(postman.Handlers("https://api.test", m)...)
```

```sh
mock postman api.postman_collection.json -e dev.postman_environment.json --match-body --delay 200ms
```

Postman's mock service is not open source and its documentation gives no numbers for some
steps, so `ModePostman` follows the documented algorithm and makes these choices (tested,
but not against Postman's service):

- query parameters cost up to 10 points: 10 × (1 − matches ÷ (matches + partial matches +
  missing parameters));
- a matching request body adds 5 points when body matching is off;
- "alphanumeric IDs" are UUIDs and segments of letters, digits, `_` and `-` with at least one
  digit; "document distance" matches paths with the same number of segments where at most
  half differ, each in place of a placeholder (`<long>`, `{id}`, `:id`) or with an ID in the
  request (`/pets/7` for an example saved as `/pets/string`);
- an example chosen by `x-mock-response-name` or `-id` is returned whatever its URL; when
  several share the name, the URL ranks them;
- dynamic variables come from faker.go (faker.js 10.6.0 data) where Postman uses faker.js
  5.5.3: the same kinds of values, from newer data; dates print as JavaScript's
  `Date.toString()` in UTC;
- a template helper that finds nothing and has no default stays in the response as written,
  like an unknown variable;
- CORS: the request's `Origin` (or `*`) is allowed, preflight requests get 204.

## HTTPS

`mock/tlscert` is a port of [mkcert](https://github.com/FiloSottile/mkcert) v1.4.4: a local
certificate authority (CAROOT: `rootCA.pem` and `rootCA-key.pem`, created on first use) that
issues certificates for host names, IP addresses, e-mail addresses and URIs, and that
`Install` adds to the system trust store (macOS keychain, Windows root store, the Linux
distribution's store), to NSS (Firefox; Chrome on Linux) and to Java's cacerts. The layout
and the certificates are mkcert's, and the default CAROOT is mkcert's: a CA made and
trusted with mkcert serves mock's HTTPS mocks, and the other way round.

```sh
mock cert -install                 # once: trust the local CA (may ask for sudo)
mock serve --https petstore.yaml   # https://127.0.0.1:4010, a certificate for localhost, 127.0.0.1 and ::1
mock postman --cert c.pem --key k.pem api.postman_collection.json
mock cert example.test localhost   # example.test+1.pem and example.test+1-key.pem
```

`serve`, `postman`, `openai` and `google` take `--https` (a certificate from the local CA,
issued at start-up for localhost, 127.0.0.1, ::1 and `--host`) or `--cert`/`--key`. In Go:

```go
ca, err := tlscert.Load(tlscert.DefaultRoot(), tlscert.LoadOptions{})
cfg, err := ca.ServerConfig(tlscert.ServerHosts("127.0.0.1")...)
srv := &http.Server{Handler: m, TLSConfig: cfg}
client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.Pool()}}}
```

`mock cert` is mkcert's command line; its messages say `mock cert` where mkcert's say
`mkcert`. Checked against recordings of mkcert v1.4.4 (`scripts/fixtures/mkcert`): in 40
scenarios — host names, IPs, e-mails, URIs, wildcards, IDNs, invalid names, `-ecdsa`,
`-client`, `-pkcs12`, custom files, CSRs, a CA without its key, broken CA files, and
`-install`/`-uninstall` with stand-ins for keytool and NSS certutil — the output, exit codes,
files, modes and certificates (all fields but keys, serial numbers and dates) are the same.
Installing into the real system store is not replayed (it needs root and changes the
machine). Differences: errors are returned by the library instead of exiting; trust
stores and tools are detected on each use instead of once at start-up; mkcert has no
build for other systems, where the system store is left alone.

## Plan

| Stage | Content |
|---|---|
| 0 | Repository, recordings of MSW, @msw/url and Prism (`testdata/`) — **done** |
| 1 | MSW core: handlers, request matching, `HttpResponse`, cookies, the `http.RoundTripper` and the server — **done** |
| 2 | Prism: OpenAPI 2.0/3.x and Postman loading, routing, response selection, request validation, JSON Schema data generation (json-schema-faker); MSW GraphQL handlers; HTTP server mode and `mock serve` — **done** |
| 3 | Shared provider behaviour: server-sent events, stateful resources (`mock/data`), OAuth 2.0 / OpenID Connect (`mock/oauth2`), Google API conventions (`mock/google`), network failures (`mock/toxiproxy`), rate limits (`mock/ratelimit`) — **done** |
| 4 | Presets, first wave: Stripe (`mock/presets/stripe`), OpenAI (`mock/presets/openai`), GitHub (`mock/presets/github`), Google APIs and sign-in (`mock/presets/google`) — **done**; Gemini |
| 5 | CLI for presets, documentation, release 0.1.0 — **done**; then Gemini and the next preset waves |
| 6 | Postman (0.2.0): OpenAPI/Swagger → collection (openapi-to-postmanv2), the Collection SDK, collections mocked as a Postman mock server or by Prism, `mock postman`, `mock convert` — release 0.2.0 — **done**; then the desktop and mobile app (Fyne) |
| 7 | HTTPS (0.3.0): mkcert's local CA and certificates (`mock/tlscert`, `mock cert`), `--https` for the serving commands — **done** |

### Presets

| Wave | Services |
|---|---|
| 1 | Google (sign-in, Gmail, Drive, Calendar, Sheets, YouTube Data, FCM, Firebase Auth, Places, Gemini), Stripe, GitHub REST, OpenAI |
| 2 | Microsoft Graph, PayPal, Twilio, SendGrid, WhatsApp Cloud API, Discord, Cloudflare, Slack, Shopify Admin (GraphQL) |
| 3 | AWS S3, Anthropic, Telegram Bot API, Monobank, LiqPay, Nova Poshta |

## Reference recordings

`testdata/` holds what the reference implementations actually do; the Go port is tested
against it, the same way [faker](https://github.com/shibisty/faker.go) is tested against
faker.js.

| File | Content |
|---|---|
| `testdata/msw/url-calls.jsonl` | every `matchPattern()` call of @msw/url's test suite |
| `testdata/msw/calls.jsonl` | calls of MSW's URL matching, cookie, MIME type, multipart, GraphQL parsing and `HttpResponse` functions made by its unit and Node.js tests |
| `testdata/msw/exchanges.jsonl` | every request MSW's Node.js integration tests sent through `setupServer()`, with what happened to it: mocked response, passthrough, unhandled, exception |
| `testdata/prism/harness/` | Prism's black-box test harness: an OpenAPI document, a request and the expected answer per file |
| `testdata/prism/recorded.jsonl` | Prism's full recorded answer to each harness file |
| `testdata/prism/extra.jsonl` | Prism's answers to mock.go's own harness-style cases (`scripts/fixtures/prism/specs/`): servers, parameter styles, forms, every security scheme, Postman features, output violations |
| `testdata/prism/ajv.jsonl` | Prism's schema validation (Ajv 8 with Prism's options and formats) on 144 schema/data pairs |
| `testdata/prism/sampler.jsonl` | Prism's static examples (@stoplight/json-schema-sampler) for 42 schemas |
| `testdata/prism/jsf.jsonl` | json-schema-faker 0.5.8 as Prism runs it, seeded: generated data or errors for every schema of its test suite and for Prism-style cases; randexp and JavaScript number/date results |
| `internal/graphql/testdata/parse.json` | graphql-js 17.0.2 `parse()` on 1,638 documents: definitions, or syntax error and position |
| `testdata/data/collections.jsonl` | 240 random scenarios (7,200 steps) run with @msw/data 1.1.9: one-to-one, one-to-many, many-to-many, self-referencing and plain collections; each step's result, error, update/create/delete hook events and every collection's records |
| `testdata/data/mutative.jsonl` | mutative 1.3.0's next state, patches, inverse patches and `apply` for 2,000 random draft changes |
| `testdata/oauth2/exchanges.jsonl` | 197 requests to oauth2-mock-server 9.3.0 in 9 scenarios (RS256, EdDSA, ES256, key rotation, issuer URL with and without trailing slash, no issuer, no keys, custom endpoints), with a fixed clock: status, headers and body, tokens included |
| `testdata/google/discovery.jsonl` | google-discovery-to-swagger (master 289cd4b) on the 654 Discovery documents of google-api-go-client v0.317.0: the SHA-256 of each OpenAPI document (JSON, 2-space indent), or its error |
| `testdata/google/discovery-cases.jsonl` | google-discovery-to-swagger on 27 small documents that reach every branch (draft 3 schemas, defaults, media upload, merged resources, every error), and ICU's `localeCompare` order of 2,000 ASCII keys |
| `testdata/google/api-calls.jsonl` | the requests googleapis-common 9.3 sends for every method (336) of the Google preset's APIs, and their answers |
| `testdata/google/signin.jsonl` | google-auth-library 11.3.4's sign-in flows against Google sign-in: each step and the requests it sent |
| `testdata/google/openid-configuration.json` | Google's openid-configuration (accounts.google.com), read on 2026-12-02 |
| `testdata/google/clients.jsonl` | 31 `mock/google` error responses (every detail type, legacy `errors`, every code, paging errors) and what google-gax 6.17 (`GoogleError.parseHttpError`, with proto3-json-serializer) and googleapis-common 9.3 (gaxios) read from them |
| `testdata/stripe/exchanges.jsonl` | stripe-mock 0.206.0's answers to the 1,029 distinct requests stripe-python 16.0.0's test suite sends (API version 2026-09-30.endive) |
| `testdata/github/exchanges.jsonl` | @octokit/fixtures-server 8.1.7's answers (express, nock 13.5) to every request of the 22 scenarios of @octokit/fixtures 23.1.1 and to its error cases |
| `testdata/openai/exchanges.jsonl` | Prism 5.16.0's answers, on OpenAI's specification, to the 907 distinct requests of openai-python 3.62.2's API tests |
| `testdata/data/sort.jsonl` | V8's `Array.prototype.sort` (Node.js 22) with @msw/data's comparator on 300 arrays, with undefined keys that compare inconsistently |
| `testdata/postman/openapi-to-postman.jsonl` | openapi-to-postmanv2 6.4.5's collections (SHA-256, UUIDs masked) or errors for 756 documents × 5 option sets, `Math.random` seeded with seedrandom and `Date` fixed; the documents are in `openapi-to-postman-specs.tar.gz` (its test data and mock.go's own specs) |
| `testdata/postman/jsf-calls.jsonl.gz`, `jsf-cases.jsonl` | the converter's json-schema-faker calls (2645 harvested from conversions, 190 crafted) with their results |
| `testdata/postman/merge-calls.jsonl.gz`, `merge-cases.jsonl` | json-schema-merge-allof 0.8.1 calls and results |
| `testdata/postman/sdk.jsonl`, `sdk-corpus.jsonl` | postman-collection 5.3.1's `toJSON` of collections, URLs and query strings |
| `testdata/mkcert/mkcert.jsonl` | mkcert v1.4.4 in the 40 scenarios of `scenarios.json`: output, exit codes, files, modes and a summary of every certificate and key (no keys, serial numbers or dates) |

`testdata/*/SOURCE` names the exact versions. `TestMSWFixtures` and `TestPrismFixtures`
keep a checklist: every recorded function and harness directory is listed as ported or
pending, so a new recording cannot be ignored silently.

How the port is checked today:

- every recorded call of `matchPattern` (1,224) and of 20 more MSW functions (URL
  normalization and matching, cookies, MIME types, multipart, GraphQL request parsing,
  `HttpResponse.*`) is replayed and must give the same result;
- 190 of MSW's Node.js HTTP and GraphQL tests are ported to Go (`msw_*_test.go`); each compares the
  server's events — requests, matches, mocked and passed-through responses with status,
  headers and body — with the recording of the same MSW test. `go test -v` prints how many
  are ported; the rest (mostly browser-style variants of the same scenarios) follow;
- the URL parser passes all 864 ASCII cases of web-platform-tests' `urltestdata.json`; the
  32 cases with non-ASCII host names (UTS #46) are pending;
- `decodeURIComponent`, `decodeURI`, `encodeURI(Component)` and `toLowerCase` match ~3,000
  inputs recorded from Node.js (`scripts/fixtures/js/export.mjs`), and `Number#toString`,
  `Number()`, `JSON.stringify` match Node.js too (`scripts/fixtures/js/jsonv.mjs`);
- the GraphQL parser accepts and rejects 1,638 documents (hand-written ones and random
  mutations of them) exactly like graphql-js 17.0.2, with the same syntax error message and
  position (`scripts/fixtures/js/graphql.mjs`);
- all 301 of Prism's harness cases give Prism's exact answer — status, headers in order,
  body; dynamic bodies are random in Prism, so there `sl-violations` shows the body
  follows its schema, and 3 cases about json-schema-faker options are checked against
  their own expectation (see above). All 27 extra cases, 144 validation cases and 42
  sampler cases match too;
- json-schema-faker gives the recorded data, value for value, for 1,166 of 1,170
  generations (every schema of its own test suite and Prism-style cases, in Prism's setup
  and with its own options, two seeds each), with faker.go 0.3.0 (faker.js 10.6.0 data);
  the other 4 call `date.between` without a date, where faker.js 10.6.0 crashes with a
  TypeError and faker.go reports "Invalid from date: undefined". randexp, `toFixed`, `toExponential`,
  `toString(36)` and date parsing match 630 recorded values;
- all 162 of @msw/data's Node.js tests are ported (`data/*_test.go`), and 7 of its 10
  browser tests of persistence (the others need tabs or an asynchronous schema); all 7,200 steps of
  the recorded scenarios give the same results, errors, hook events (paths, values, previous
  and next records) and records, key order included; the drafts give mutative's patches for
  all 2,000 recorded changes, and sorting gives V8's order for all 300 arrays;
- oauth2-mock-server's unit tests (key store, issuer, service, hooks, routes, PKCE, JWT
  bearer assertions, server, CLI) are ported (`oauth2/*_test.go`); all 197 recorded
  exchanges give the same status, headers and body, with RS256 and EdDSA tokens identical
  and ES256 tokens with the same header and payload and a valid signature;
- Google's Node.js client libraries read every recorded `mock/google` error as intended:
  the code, message, `ErrorInfo` (reason, domain, metadata), the other details, the legacy
  `errors`; gapic-showcase's error and code mapping tests are ported;
- stripe-mock's tests are ported and pass, and all 1,029 recorded stripe-python requests
  get stripe-mock's answer (status, headers, body; random IDs aside);
- all 907 recorded openai-python requests get Prism's answer from the OpenAI preset;
- `mock/google/discovery` converts all 654 recorded Discovery documents and all edge cases
  as google-discovery-to-swagger does (the corpus test needs `GOOGLE_DISCOVERY_DIR`, set
  by `scripts/fixtures/google/discovery.sh`); the 336 recorded googleapis-common calls get
  a successful answer from the Google preset; Google sign-in serves Google's
  openid-configuration, and google-auth-library's 16 recorded sign-in steps pass;
- all 110 recorded @octokit/fixtures-server exchanges get the same answer from the GitHub
  preset (request headers in nock's "no match" detail compared as a map), and every
  scenario plays through `Mock.Handlers` in front of an `http.Client`;
- Toxiproxy's tests (119, all but the 2 about Prometheus metrics) and golang.org/x/time/rate's
  tests are ported and pass.

To record again (Node.js ≥ 22.12, pnpm, npm, git; a few minutes each):

```sh
gtr run fixtures:msw     # scripts/fixtures/msw/export.sh
gtr run fixtures:prism   # scripts/fixtures/prism/export.sh
gtr run fixtures:data    # scripts/fixtures/data/export.sh
gtr run fixtures:oauth2  # scripts/fixtures/oauth2/export.sh
gtr run fixtures:google  # scripts/fixtures/google/export.sh (needs Go too): also discovery.sh, apis.sh, signin.sh
gtr run fixtures:stripe  # scripts/fixtures/stripe/export.sh (needs Go and Python too)
gtr run fixtures:openai  # scripts/fixtures/openai/export.sh (needs Python too)
gtr run fixtures:github  # scripts/fixtures/github/export.sh (also copies the scenarios)
```

The versions are pinned in `scripts/fixtures/versions.sh`. Tests of the references that need
the internet fail offline and are left out of the recordings; Prism's proxy mode
(forwarding to httpbin.org) is not recorded.

## Development

```sh
gtr install
go test ./...
```

Go 1.22 or later. Dependencies: [faker](https://github.com/shibisty/faker.go) and
`go.yaml.in/yaml/v3`.

## License

MIT. Code and recordings derived from MSW, @msw/data, oauth2-mock-server, Toxiproxy and
stripe-mock (MIT), Prism and gapic-showcase (Apache-2.0) and Go's x/time (BSD) keep their licenses;
see [NOTICE](NOTICE).
