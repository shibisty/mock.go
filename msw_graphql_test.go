package mock

// Ports of MSW's GraphQL tests: test/protocols/graphql, the GraphQL scenario of
// test/msw-api/setup-server, the GraphQL part of test/msw-api/finalize.node.test.ts and
// test/regressions/mixed-graphql-http-with-query-in-body.node.test.ts.

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"mock/internal/whatwg"
)

// object is JSON.stringify of an object literal: the keys stay in the given order.
func object(kv ...any) json.RawMessage {
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i+1 < len(kv); i += 2 {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := jsonStringify(kv[i].(string))
		v, err := jsonStringify(kv[i+1])
		if err != nil {
			panic(err)
		}
		b.WriteString(k + ":" + v)
	}
	b.WriteByte('}')
	return json.RawMessage(b.String())
}

// graphQLClient is test/support/graphql.ts createGraphQLClient: a POST request whose body is
// the whole input (query, then variables and headers when given).
func (n *network) graphQLClient(uri string, input json.RawMessage, headers ...string) *http.Response {
	n.t.Helper()
	all := append([]string{"Content-Type", "application/json"}, headers...)
	req := newFetchRequest(n.t, "POST", n.url(uri), strings.NewReader(string(input)), all...)
	resp, err := n.srv.RoundTrip(req)
	if err != nil {
		n.t.Fatalf("POST %s: %v", uri, err)
	}
	return resp
}

// gqlQuery is the "query" fixture of test/setup/vitest-helpers.ts: a POST request with a
// {query, variables} JSON body, or a GET request with the query in the URL.
func (n *network) gqlQuery(method, uri, query string, variables json.RawMessage) *http.Response {
	n.t.Helper()
	if method == "GET" {
		u := n.url(uri) + "?query=" + formEncode(query)
		if variables != nil {
			u += "&variables=" + formEncode(string(variables))
		}
		return n.fetch("GET", u, nil)
	}
	body := object("query", query)
	if variables != nil {
		body = object("query", query, "variables", variables)
	}
	return n.fetch("POST", uri, strings.NewReader(string(body)), "Content-Type", "application/json")
}

// formEncode is the application/x-www-form-urlencoded serialization URLSearchParams uses.
func formEncode(s string) string {
	return strings.ReplaceAll(whatwg.PercentEncodeString(s, whatwg.IsFormURLEncodedPercentEncode), "%20", "+")
}

// nativeJSON is the standard Response.json(): no Content-Length, no default content type
// marker.
func nativeJSON(body string) *Response {
	return FetchResponse([]byte(body), Init{Header: http.Header{"Content-Type": {"application/json"}}})
}

func captureLogs(n *network) *bytes.Buffer {
	var logs bytes.Buffer
	n.srv.Logger = log.New(&logs, "", 0)
	return &logs
}

const anonymousWarning = `Failed to intercept a GraphQL request at "POST %s": anonymous GraphQL operations are not supported.`

func TestMSWGraphQLQuery(t *testing.T) {
	const file = "test/protocols/graphql/query.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{
		api.Query("GetUserDetail", func(*Context) *Response {
			return JSON(object("data", object("user", object("firstName", "John", "lastName", "Maverick"))))
		}),
	})
	logs := captureLogs(n)
	const q = "\n      query GetUserDetail {\n        user {\n          firstName\n          lastName\n        }\n      }\n    "
	for _, method := range []string{"GET", "POST"} {
		n.mswTest(file+"mocks a GraphQL query issued with a "+method+" request", func() {
			r := n.gqlQuery(method, "/query/graphql", q, nil)
			if r.Header.Get("Content-Type") != "application/json" || r.StatusCode != 200 {
				t.Errorf("%s: %d %v", method, r.StatusCode, r.Header)
			}
			readBody(t, r)
		})
	}
	n.mswTest(file+"prints a warning when intercepted an anonymous GraphQL query", func() {
		r := n.gqlQuery("POST", "/query/graphql", "\n      query {\n        user {\n          firstName\n        }\n      }\n    ", nil)
		readBody(t, r)
		if r.StatusCode != 405 {
			t.Errorf("status %d", r.StatusCode)
		}
		if want := strings.Replace(anonymousWarning, "%s", n.url("/query/graphql"), 1); !strings.Contains(logs.String(), want) {
			t.Errorf("logs %q", logs.String())
		}
	})
}

func TestMSWGraphQLMutation(t *testing.T) {
	const file = "test/protocols/graphql/mutation.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{
		api.Mutation("Logout", func(*Context) *Response {
			return JSON(object("data", object("logout", object("userSession", false))))
		}),
	})
	logs := captureLogs(n)
	n.mswTest(file+"sends a mocked response to a GraphQL mutation", func() {
		r := n.gqlQuery("POST", "/mutation/graphql", "\n      mutation Logout {\n        logout {\n          userSession\n        }\n      }\n    ", nil)
		readBody(t, r)
	})
	n.mswTest(file+"prints a warning when intercepted an anonymous GraphQL mutation", func() {
		r := n.gqlQuery("POST", "/mutation/graphql", "\n      mutation {\n        logout {\n          userSession\n        }\n      }\n    ", nil)
		readBody(t, r)
		if want := strings.Replace(anonymousWarning, "%s", n.url("/mutation/graphql"), 1); !strings.Contains(logs.String(), want) {
			t.Errorf("logs %q", logs.String())
		}
	})
}

// echoOperation answers with the query and the variables as sent.
func echoOperation(c *Context) *Response {
	return JSON(object("data", object("query", c.GraphQL.Query, "variables", c.GraphQL.RawVariables)))
}

func TestMSWGraphQLOperation(t *testing.T) {
	const file = "test/protocols/graphql/operation.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{api.Operation(echoOperation)})
	logs := captureLogs(n)
	n.mswTest(file+"intercepts and mocks a GraphQL query", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    query GetUser($id: String!) {\n      query\n      variables\n    }\n  ", object("id", "abc-123")))
	})
	n.mswTest(file+"intercepts and mocks an anonymous GraphQL query", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    query {\n      anonymousQuery {\n        query\n        variables\n      }\n    }\n  ", object("id", "abc-123")))
		if logs.Len() != 0 {
			t.Errorf("logs %q", logs.String())
		}
	})
	n.mswTest(file+"intercepts and mocks a GraphQL mutation", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    mutation Login($username: String!, $password: String!) {\n      mutation\n      variables\n    }\n  ", object("username", "john", "password", "super-secret")))
	})
	n.mswTest(file+"propagates parsing errors from the invalid GraphQL requests", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    # Intentionally invalid GraphQL query.\n    query GetUser() {\n      user { id\n    }\n  ", nil))
		want := `Failed to intercept a GraphQL request to "POST ` + n.url("/graphql") + `": cannot parse query. See the error message from the parser below.` + "\n\nSyntax Error: Expected \"$\", found \")\"."
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logs %q, want %q", logs.String(), want)
		}
	}, exchangeOptions{ignoreBypassBody: true})
	n.mswTest(file+"bypasses seemingly compatible REST requests", func() {
		r := n.gqlQuery("POST", "/search", "favorite books", nil)
		if body := readBody(t, r); body != `{"results":[1,2,3]}` {
			t.Errorf("body %s", body)
		}
	})
}

func TestMSWGraphQLOperationReference(t *testing.T) {
	const file = "test/protocols/graphql/operation-reference.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{api.Query("GetUser", echoOperation), api.Mutation("Login", echoOperation)})
	n.mswTest(file+"allows referencing the request body in the GraphQL query handler", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    query GetUser($id: String!) {\n      query\n      variables\n    }\n  ", object("id", "abc-123")))
	})
	n.mswTest(file+"allows referencing the request body in the GraphQL mutation handler", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n    mutation Login($username: String!, $password: String!) {\n      mutation\n      variables\n    }\n  ", object("username", "john", "password", "super-secret")))
	})
}

func TestMSWGraphQLVariables(t *testing.T) {
	const file = "test/protocols/graphql/variables.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{
		api.Query("GetGithubUser", func(c *Context) *Response {
			return JSON(object("data", object("user", object("username", c.GraphQL.Variables["username"], "firstName", "John"))))
		}),
		api.Mutation("DeletePost", func(c *Context) *Response {
			return JSON(object("data", object("deletePost", object("postId", c.GraphQL.Variables["postId"]))))
		}),
		api.Query("GetActiveUser", func(c *Context) *Response {
			if c.GraphQL.Variables == nil || len(c.GraphQL.Variables) != 0 {
				t.Errorf("variables %v, want an empty object", c.GraphQL.Variables)
			}
			return JSON(object("data", object("user", object("id", 1))))
		}),
	})
	n.mswTest(file+"can access variables from a GraphQL query", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n      query GetGithubUser($username: String!) {\n        user(login: $username) {\n          firstName\n          username\n        }\n      }\n    ", object("username", "octocat")))
	})
	n.mswTest(file+"can access variables from a GraphQL mutation", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n      mutation DeletePost($postId: String!) {\n        deletePost(id: $postId) {\n          postId\n        }\n      }\n    ", object("postId", "abc-123")))
	})
	n.mswTest(file+"returns an empty object when accessing variables from a GraphQL operation without them", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n      query GetActiveUser {\n        user {\n          id\n        }\n      }\n    ", nil))
	})
}

func TestMSWGraphQLErrorsAndExtensions(t *testing.T) {
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{
		api.Query("Login", func(*Context) *Response {
			return JSON(object("errors", []any{object("message", "This is a mocked error", "locations", []any{object("line", 1, "column", 2)})}))
		}),
	})
	n.mswTest("test/protocols/graphql/errors.test.ts > mocks a GraphQL error response", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", "\n      query Login {\n        user {\n          id\n        }\n      }\n    ", nil))
	})
	n.mswTest("test/protocols/graphql/extensions.test.ts > mocks a GraphQL response with both data and extensions", func() {
		n.srv.Use(api.Query("Login", func(*Context) *Response {
			return JSON(object(
				"data", object("user", object("id", 1, "name", "Joe Bloggs", "password", "HelloWorld!")),
				"extensions", object("message", "This is a mocked extension", "tracking", object("version", "0.1.2", "page", "/test/")),
			))
		}))
		readBody(t, n.gqlQuery("POST", "/graphql", "\n      query Login {\n        user {\n          id\n          name\n          password\n        }\n      }\n    ", nil))
	})
}

func TestMSWGraphQLLink(t *testing.T) {
	const file = "test/protocols/graphql/link.test.ts > "
	const id = "00000000-0000-4000-8000-000000000002" // the recording's normalized UUID
	github, stripe, fallback := GraphQL("https://api.github.com/graphql"), GraphQL("https://api.stripe.com/graphql"), GraphQL("*")
	user := func(c *Context) json.RawMessage {
		return object("data", object("user", object("id", id, "username", c.GraphQL.Variables["username"])))
	}
	n := defineTestNetwork(t, []Handler{
		github.Query("GetUser", func(c *Context) *Response { return JSON(user(c)) }),
		stripe.Mutation("Payment", func(c *Context) *Response {
			return JSON(object("data", object("bankAccount", object("totalFunds", 100+c.GraphQL.Variables["amount"].(float64)))))
		}),
		fallback.Query("GetUser", func(c *Context) *Response {
			return JSON(user(c), Init{Header: http.Header{"X-Request-Handler": {"fallback"}}})
		}),
	})
	getUser := "\n      query GetUser($username: String!) {\n        user(username: $username) {\n          id\n          username\n        }\n      }\n    "
	payment := "\n      mutation Payment($amount: Int!) {\n        bankAccount {\n          totalFunds\n        }\n      }\n    "
	n.mswTest(file+"mocks a GraphQL query to the GitHub GraphQL API", func() {
		readBody(t, n.gqlQuery("POST", "https://api.github.com/graphql", getUser, object("username", "john")))
	})
	n.mswTest(file+"mocks a GraphQL mutation to the Stripe GraphQL API", func() {
		readBody(t, n.gqlQuery("POST", "https://api.stripe.com/graphql", payment, object("amount", 350)))
	})
	n.mswTest(file+"falls through to the matching GraphQL operation to an unknown endpoint", func() {
		readBody(t, n.gqlQuery("POST", "/graphql", getUser, object("username", "john")))
	})
	n.mswTest(file+"bypasses a GraphQL operation to an unknown endpoint", func() {
		if r := n.gqlQuery("POST", "/link-bypass/graphql", payment, object("amount", 350)); r.StatusCode != 500 {
			t.Errorf("status %d", r.StatusCode)
		}
	})
}

func TestMSWGraphQLLogging(t *testing.T) {
	// The logs themselves are browser-only; the exchanges are compared.
	const file = "test/protocols/graphql/logging.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{
		api.Query("GetUserDetail", func(*Context) *Response {
			return JSON(object("data", object("user", object("firstName", "John", "lastName", "Maverick"))))
		}),
		api.Mutation("Login", func(*Context) *Response { return JSON(object("data", object("user", object("id", "abc-123")))) }),
		api.Operation(func(*Context) *Response { return JSON(object("data", object("ok", true)), Init{Status: 301}) }),
	})
	cases := map[string]string{
		"prints a log for a GraphQL query":                                                   "\n      query GetUserDetail {\n        user {\n          firstName\n          lastName\n        }\n      }\n    ",
		"prints a log for a GraphQL mutation":                                                "\n      mutation Login {\n        user {\n          id\n        }\n      }\n    ",
		`prints a log for a GraphQL query intercepted via the "operation()" link handler`:    "\n      query GetLatestPosts {\n        posts {\n          title\n        }\n      }\n    ",
		`prints a log for a GraphQL mutation intercepted via the "operation()" link handler`: "\n      mutation CreatePost {\n        post {\n          id\n        }\n      }\n    ",
	}
	for name, q := range cases {
		n.mswTest(file+name, func() { readBody(t, n.gqlQuery("POST", "/graphql", q, nil)) })
	}
}

func TestMSWGraphQLCustomPredicate(t *testing.T) {
	api := GraphQL("*")
	n := defineTestNetwork(t, nil)
	const file = "test/protocols/graphql/custom-predicate.test.ts > "
	byID := func(r *http.Request, op GraphQLOperation, cookies map[string]string) bool {
		return op.Variables["id"] == "abc-123"
	}
	user := func(c *Context) *Response {
		id, _ := jsonStringify(c.GraphQL.Variables["id"])
		return nativeJSON(`{"data":{"user":{"id":` + id + `}}}`)
	}
	q := "\n      query GetUser($id: String!) {\n        user(id: $id) {\n          id\n        }\n      }\n    "
	n.mswTest(file+"matches requests when the predicate function returns true", func() {
		n.srv.Use(api.Query(GraphQLPredicate(byID), user))
		readBody(t, n.gqlQuery("POST", "/irrelevant", q, object("id", "abc-123")))
	})
	n.mswTest(file+"does not match requests when the predicate function returns false", func() {
		n.srv.Use(api.Query(byID, user), api.Operation(func(*Context) *Response { return nativeJSON(`{"data":{"fallback":true}}`) }))
		readBody(t, n.gqlQuery("POST", "/irrelevant", q, object("id", "non-matching-query")))
	})

	t.Run("node", func(t *testing.T) {
		const file = "test/protocols/graphql/custom-predicate.node.test.ts > "
		api := GraphQL("http://localhost:3000/graphql")
		n := defineTestNetwork(t, nil, ListenOptions{OnUnhandledRequest: "bypass"})
		n.srv.Fallback = refuse{}
		byName := func(r *http.Request, op GraphQLOperation, cookies map[string]string) bool {
			return strings.Contains(strings.ToLower(op.OperationName), "user")
		}
		resolver := func(*Context) *Response { return JSON(object("data", object("user", 1))) }
		n.mswTest(file+"matches requests when the predicate function returns true", func() {
			n.srv.Use(api.Query(byName, resolver))
			readBody(t, n.graphQLClient("http://localhost:3000/graphql", object("query", "\n      query GetUser {\n        user {\n          firstName\n        }\n      }\n    ")))
		})
		n.mswTest(file+"does not match requests when the predicate function returns false", func() {
			n.srv.Use(api.Query(byName, resolver))
			req := newFetchRequest(t, "POST", "http://localhost:3000/graphql", strings.NewReader(string(object("query", "\n      query GetCart {\n        cart {\n          id\n        }\n      }\n    "))), "Content-Type", "application/json")
			if _, err := n.srv.RoundTrip(req); err == nil {
				t.Error("expected the request to fail")
			}
		})
	})
}

func TestMSWGraphQLContentType(t *testing.T) {
	const file = "test/protocols/graphql/content-type.node.test.ts > "
	const uri = "http://any.host.here/irrelevant"
	api := GraphQL(uri)
	n := defineTestNetwork(t, nil, ListenOptions{})
	getUser := "\n      query GetUser {\n        user {\n          name\n        }\n      }\n    "
	createPost := "\n        mutation CreatePost {\n          post {\n            id\n          }\n        }\n    "
	expectType := func(r *http.Response, want string) {
		t.Helper()
		readBody(t, r)
		if got := r.Header.Get("Content-Type"); got != want {
			t.Errorf("content-type %q, want %q", got, want)
		}
	}
	userResolver := func(*Context) *Response { return JSON(object("data", object("user", object("name", "John Maverick")))) }
	postResolver := func(*Context) *Response { return JSON(object("data", object("post", object("id", "abc-123")))) }
	withAccept := func(q, accept string) *http.Response {
		return n.graphQLClient(uri, object("query", q, "headers", object("accept", accept)), "Accept", accept)
	}
	n.mswTest(file+`responds with the "application/json" content type by default`, func() {
		n.srv.Use(api.Query("GetUser", userResolver))
		expectType(n.graphQLClient(uri, object("query", getUser)), "application/json")
	})
	n.mswTest(file+`responds with the "application/graphql-response+json" content type if the client accepts it`, func() {
		n.srv.Use(api.Mutation("CreatePost", postResolver))
		expectType(withAccept(createPost, "application/graphql-response+json"), "application/graphql-response+json")
		expectType(withAccept(createPost, "application/graphql-response+json, application/json;q=0.9"), "application/graphql-response+json")
	})
	n.mswTest(file+`respects the "Accept" request header quality`, func() {
		n.srv.Use(api.Mutation("CreatePost", postResolver))
		expectType(withAccept(createPost, " application/graphql-response+json;q=0.5, application/json"), "application/json")
	})
	n.mswTest(file+`responds with the "application/graphql-response+json" in generator responses`, func() {
		n.srv.Use(api.Query("GetForecast", func(c *Context, yield func(*Response) bool) *Response {
			yield(JSON(object("data", object("forecast", object("degrees", 25)))))
			return nil
		}))
		expectType(withAccept("\n      query GetForecast {\n        forecast {\n          degrees\n        }\n      }\n    ", "application/graphql-response+json"), "application/graphql-response+json")
	})
	n.mswTest(file+`ignores request "Accept" preferences if an explicit "content-type" is set on the mocked response`, func() {
		n.srv.Use(api.Query("GetUser", func(*Context) *Response {
			return JSON(object("data", object("user", object("name", "John Maverick"))), Init{Header: http.Header{"Content-Type": {"application/json"}}})
		}))
		expectType(withAccept(getUser, "application/graphql-response+json"), "application/json")
	})
}

func TestMSWGraphQLCookies(t *testing.T) {
	const file = "test/protocols/graphql/cookies.node.test.ts > "
	const uri = "http://localhost:3000/graphql"
	api := GraphQL(uri)
	n := defineTestNetwork(t, nil, ListenOptions{})
	n.mswTest(file+"intercepts request cookies", func() {
		n.srv.Use(api.Query("GetSession", func(c *Context) *Response {
			return JSON(object("data", object("session", object("id", c.Cookies["sessionId"]))))
		}))
		q := "\n      query GetSession {\n        session {\n          id\n        }\n      }\n    "
		readBody(t, n.graphQLClient(uri, object("query", q, "headers", object("cookie", "sessionId=abc123")), "Cookie", "sessionId=abc123"))
	})
	signIn := "\n      mutation SignIn($email: String!) {\n        user {\n          email\n        }\n      }\n    "
	for name, cookies := range map[string][]string{
		"mocks a single response cookie":      {"sessionId=abc-123"},
		"mocks a multi-value response cookie": {"sessionId=abc-123", "userId=123"},
	} {
		n.mswTest(file+name, func() {
			n.srv.Use(api.Mutation("SignIn", func(c *Context) *Response {
				return JSON(object("data", object("user", object("email", c.GraphQL.Variables["email"]))), Init{Header: http.Header{"Set-Cookie": cookies}})
			}))
			r := n.graphQLClient(uri, object("query", signIn, "variables", object("email", "test@example.com")))
			readBody(t, r)
			if got := strings.Join(r.Header.Values("Set-Cookie"), ", "); got != strings.Join(cookies, ", ") {
				t.Errorf("set-cookie %q", got)
			}
		})
	}
}

func TestMSWGraphQLAnonymousOperations(t *testing.T) {
	const file = "test/protocols/graphql/anonymous-operations.node.test.ts > "
	api := GraphQL("*")
	n := defineTestNetwork(t, []Handler{api.Query("GetUser", func(*Context) *Response { return nil })}, ListenOptions{})
	logs := captureLogs(n)
	server := func() string {
		s := routeServer(t, map[string]http.HandlerFunc{"POST /graphql": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{"user":{"id":"abc-123"}}}`))
		}})
		return s.URL + "/graphql"
	}
	n.mswTest(file+"warns on unhandled anonymous GraphQL operations", func() {
		uri := server()
		readBody(t, n.graphQLClient(uri, object("query", "\n      query {\n        user {\n          id\n        }\n      }\n    ")))
		if want := strings.Replace(anonymousWarning, "%s", uri, 1); !strings.Contains(logs.String(), want) {
			t.Errorf("logs %q", logs.String())
		}
	})
	n.mswTest(file+`does not print a warning when using anonymous operation with the "operation()" link handler`, func() {
		logs.Reset()
		uri := server()
		n.srv.Use(api.Operation(func(*Context) *Response {
			return JSON(object("data", object("pets", []any{object("name", "Tom"), object("name", "Jerry")})))
		}))
		readBody(t, n.graphQLClient(uri, object("query", "\n      query {\n        pets {\n          name\n        }\n      }\n    ")))
		if logs.Len() != 0 {
			t.Errorf("logs %q", logs.String())
		}
	})
}

func TestMSWGraphQLMultiOperationDocument(t *testing.T) {
	const file = "test/protocols/graphql/multi-operation-document.node.test.ts > "
	api := GraphQL("http://localhost/graphql")
	n := defineTestNetwork(t, nil, ListenOptions{})
	n.srv.Logger = discardLogger()
	n.srv.Fallback = refuse{}
	const document = "\n  query GetUser {\n    user {\n      id\n    }\n  }\n\n  mutation UpdateUser {\n    updateUser {\n      id\n    }\n  }\n"
	var queryCalls atomic.Int32
	handlers := func() {
		n.srv.Use(
			api.Query("GetUser", func(*Context) *Response { queryCalls.Add(1); return nil }),
			api.Mutation("UpdateUser", func(*Context) *Response { return JSON(object("data", object("updateUser", object("id", "1")))) }),
		)
	}
	expectBody := func(r *http.Response) {
		t.Helper()
		if body := readBody(t, r); body != `{"data":{"updateUser":{"id":"1"}}}` {
			t.Errorf("body %s", body)
		}
		if queryCalls.Load() != 0 {
			t.Error("the query resolver was called")
		}
	}
	n.mswTest(file+"selects the operation by name for a POST request", func() {
		handlers()
		expectBody(n.fetch("POST", "http://localhost/graphql", strings.NewReader(string(object("query", document, "operationName", "UpdateUser"))), "Content-Type", "application/json"))
	})
	n.mswTest(file+"selects the operation by name for a GET request", func() {
		handlers()
		expectBody(n.fetch("GET", "http://localhost/graphql?query="+formEncode(document)+"&operationName=UpdateUser", nil))
	})
	n.mswTest(file+"selects the operation by name for a multipart request", func() {
		handlers()
		const boundary = "----formdata-undici-000000000001"
		body := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"operations\"\r\n\r\n" +
			string(object("query", document, "operationName", "UpdateUser", "variables", object())) + "\r\n" +
			"--" + boundary + "\r\nContent-Disposition: form-data; name=\"map\"\r\n\r\n{}\r\n--" + boundary + "--\r\n"
		expectBody(n.fetch("POST", "http://localhost/graphql", strings.NewReader(body), "Content-Type", "multipart/form-data; boundary="+boundary))
	})
	n.mswTest(file+"does not match any handler given an unknown operation name", func() {
		var mutationCalls atomic.Int32
		n.srv.Use(
			api.Query("GetUser", func(*Context) *Response { queryCalls.Add(1); return nil }),
			api.Mutation("UpdateUser", func(*Context) *Response { mutationCalls.Add(1); return nil }),
		)
		req := newFetchRequest(t, "POST", "http://localhost/graphql", strings.NewReader(string(object("query", document, "operationName", "Unknown"))), "Content-Type", "application/json")
		if _, err := n.srv.RoundTrip(req); err == nil {
			t.Error("expected the request to fail")
		}
		if queryCalls.Load() != 0 || mutationCalls.Load() != 0 {
			t.Error("a resolver was called")
		}
	})
}

func TestMSWGraphQLMultipartData(t *testing.T) {
	api := GraphQL("*")
	text := func(v any) any {
		if f, ok := v.(*MultipartFile); ok {
			return f.Body
		}
		return nil
	}
	n := defineTestNetwork(t, []Handler{
		api.Mutation("UploadFile", func(c *Context) *Response {
			v := c.GraphQL.Variables
			files := []any{}
			if list, ok := v["files"].([]any); ok {
				for _, f := range list {
					files = append(files, text(f))
				}
			}
			return JSON(object("data", object("multipart", object("file1", text(v["file1"]), "file2", text(v["file2"]), "files", files, "plainText", v["plainText"]))))
		}),
	})
	n.mswTest("test/protocols/graphql/multipart-data.test.ts > accepts a file from a GraphQL mutation", func() {
		const boundary = "----formdata-undici-000000000001"
		mutation := "\n    mutation UploadFile(\n      $file1: Upload\n      $file2: Upload\n      $plainText: String\n      ) {\n      multipart(\n        file1: $file1\n        file2: $file2\n        plainText: $plainText\n        ){\n        file1\n        file2\n        plainText\n      }\n    }\n  "
		part := func(name, value string) string {
			return "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + name + "\"\r\n\r\n" + value + "\r\n"
		}
		file := func(name, filename, content string) string {
			return "--" + boundary + "\r\nContent-Disposition: form-data; name=\"" + name + "\"; filename=\"" + filename + "\"\r\nContent-Type: application/octet-stream\r\n\r\n" + content + "\r\n"
		}
		body := part("operations", string(object("query", mutation, "variables", object("file1", nil, "file2", nil, "files", []any{nil, nil}, "plainText", "text")))) +
			part("map", `{"0":["variables.file1","variables.files.0"],"1":["variables.file2","variables.files.1"]}`) +
			file("0", "file0.txt", "file1 content") + file("1", "file1.txt", "file2 content") + "--" + boundary + "--\r\n"
		r := n.fetch("POST", "/graphql", strings.NewReader(body), "Content-Type", "multipart/form-data; boundary="+boundary)
		if got := readBody(t, r); got != `{"data":{"multipart":{"file1":"file1 content","file2":"file2 content","files":["file1 content","file2 content"],"plainText":"text"}}}` {
			t.Errorf("body %s", got)
		}
	})
}

func TestMSWGraphQLTypedDocuments(t *testing.T) {
	const uri = "http://localhost:3000/graphql"
	api := GraphQL(uri)
	n := defineTestNetwork(t, nil, ListenOptions{})
	const getUser = "\n    query GetUser($id: ID!) {\n      user(id: $id) {\n        id\n        name\n      }\n    }\n  "
	for _, name := range []string{"typed-document-node.node.test.ts > supports TypedDocumentNode", "typed-document-string.node.test.ts > supports TypedDocumentString"} {
		n.mswTest("test/protocols/graphql/"+name+" as request predicate", func() {
			n.srv.Use(api.Query(GraphQLDocument(getUser), func(c *Context) *Response {
				return JSON(object("data", object("user", object("id", c.GraphQL.Variables["id"], "name", "John Doe"))))
			}))
			readBody(t, n.graphQLClient(uri, object("query", getUser, "variables", object("id", "abc-123"))))
		})
	}
}

func TestMSWGraphQLBatchedQueries(t *testing.T) {
	const file = "test/protocols/graphql/batched-queries.apollo.node.test.ts > "
	api := GraphQL("*")
	graphqlHandlers := []Handler{
		api.Query("GetUser", func(*Context) *Response { return JSON(object("data", object("user", object("id", 1)))) }),
		api.Query("GetProduct", func(*Context) *Response {
			return JSON(object("data", object("product", object("name", "Hoover 2000"))))
		}),
	}
	n := defineTestNetwork(t, graphqlHandlers, ListenOptions{})
	// batchedGraphQLQuery resolves each operation of a batched request with the GraphQL
	// handlers, or by bypassing the operation to the original server.
	batchedGraphQLQuery := func(url string) Handler {
		return Post(url, func(c *Context) *Response {
			var data []json.RawMessage
			if err := json.NewDecoder(c.Request.Body).Decode(&data); err != nil {
				return nil
			}
			results := make([]json.RawMessage, len(data))
			for i, operation := range data {
				scoped := c.Request.Clone(c.Request.Context())
				scoped.Body, scoped.ContentLength = io.NopCloser(bytes.NewReader(operation)), int64(len(operation))
				resp, err := GetResponse(graphqlHandlers, scoped)
				if err != nil {
					t.Fatal(err)
				}
				var body []byte
				if resp != nil {
					body = resp.Body
				} else {
					scoped.Body = io.NopCloser(bytes.NewReader(operation))
					r, err := n.srv.Client().Do(Bypass(scoped))
					if err != nil {
						t.Fatal(err)
					}
					body = []byte(readBody(t, r))
				}
				results[i] = body
			}
			return JSON(results)
		})
	}
	newServer := func() string {
		mux := http.NewServeMux()
		s := httptest.NewServer(mux)
		t.Cleanup(s.Close)
		mux.HandleFunc("POST /graphql", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(object("data", object("server", object("url", s.URL+"/"))))
		})
		return s.URL + "/graphql"
	}
	batch := func(names ...string) string {
		var parts []string
		for _, name := range names {
			parts = append(parts, string(object("query", name)))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	n.mswTest(file+"sends a mocked response to a batched GraphQL query", func() {
		uri := newServer()
		n.srv.Use(batchedGraphQLQuery(uri))
		body := batch("\n          query GetUser {\n            user {\n              id\n            }\n          }\n        ",
			"\n          query GetProduct {\n            product {\n              name\n            }\n          }\n        ")
		readBody(t, n.fetch("POST", uri, strings.NewReader(body), "Content-Type", "application/json"))
	})
	n.mswTest(file+"combines mocked and original responses in a single batched query", func() {
		uri := newServer()
		n.srv.Use(batchedGraphQLQuery(uri))
		body := batch("\n          query GetUser {\n            user {\n              id\n            }\n          }\n        ",
			"\n          query UnmockedQuery {\n            server {\n              url\n            }\n          }\n        ")
		readBody(t, n.fetch("POST", uri, strings.NewReader(body), "Content-Type", "application/json"))
	})
}

func TestMSWGraphQLSetupServerScenario(t *testing.T) {
	const file = "test/msw-api/setup-server/scenarios/graphql.node.test.ts > "
	api := GraphQL("http://localhost:3000")
	n := defineTestNetwork(t, []Handler{
		api.Query("GetUserDetail", func(c *Context) *Response {
			return JSON(object("data", object("user", object("id", c.GraphQL.Variables["userId"], "firstName", "John", "age", 32))))
		}),
		api.Mutation("Login", func(c *Context) *Response {
			return JSON(object("errors", []any{object("message", `User "`+c.GraphQL.Variables["username"].(string)+`" is not found`, "locations", []any{object("line", 12, "column", 4)})}))
		}),
	}, ListenOptions{})
	n.mswTest(file+"returns the mocked response for a GraphQL query", func() {
		q := "\n  query GetUserDetail($userId: String!) {\n    user {\n      id\n      firstName\n      age\n    }\n  }\n"
		readBody(t, n.graphQLClient("http://localhost:3000", object("query", q, "variables", object("userId", "abc-123"))))
	})
	n.mswTest(file+"returns the mocked response for a GraphQL mutation", func() {
		q := "\n  mutation Login($username: String!) {\n    user {\n      id\n    }\n  }\n"
		readBody(t, n.graphQLClient("http://localhost:3000", object("query", q, "variables", object("username", "john"))))
	})
}

func TestMSWGraphQLFinalize(t *testing.T) {
	const file = "test/msw-api/finalize.node.test.ts > "
	api := GraphQL("http://localhost/graphql")
	n := defineTestNetwork(t, nil, ListenOptions{})
	for name, handler := range map[string]func(Resolver) Handler{
		"runs after a GraphQL query handler returns a response":     func(r Resolver) Handler { return api.Query("GetUser", r) },
		"runs after a GraphQL operation handler returns a response": func(r Resolver) Handler { return api.Operation(r) },
	} {
		n.mswTest(file+name, func() {
			var cleanups atomic.Int32
			n.srv.Use(handler(func(c *Context) *Response {
				c.Finalize(func() { cleanups.Add(1) })
				return JSON(object("data", object("user", object("id", "1"))))
			}))
			r := n.fetch("POST", "http://localhost/graphql", strings.NewReader(`{"query":"query GetUser { user { id } }"}`), "Content-Type", "application/json")
			if body := readBody(t, r); body != `{"data":{"user":{"id":"1"}}}` {
				t.Errorf("body %s", body)
			}
			if cleanups.Load() != 1 {
				t.Errorf("cleanup ran %d times", cleanups.Load())
			}
		})
	}
}

func TestMSWGraphQLMixedWithHTTP(t *testing.T) {
	const file = "test/regressions/mixed-graphql-http-with-query-in-body.node.test.ts > "
	mswGraphql, wildcard := GraphQL("https://mswjs.com/graphql"), GraphQL("*")
	n := defineTestNetwork(t, nil, ListenOptions{})
	logs := captureLogs(n)
	httpRoute := Post("https://mswjs.com/example", func(*Context) *Response { return Text("http route") })
	data := func(*Context) *Response { return JSON(object("data", object("data", "graphql route"))) }
	run := func() {
		t.Helper()
		if body := readBody(t, n.fetch("POST", "https://mswjs.com/example", strings.NewReader(`{"query":"some query"}`))); body != "http route" {
			t.Errorf("body %s", body)
		}
		if body := readBody(t, n.fetch("POST", "https://mswjs.com/graphql", strings.NewReader(`{"query":"query GetData { id }"}`))); body != `{"data":{"data":"graphql route"}}` {
			t.Errorf("body %s", body)
		}
	}
	n.mswTest(file+"no console error occurs when the http handler is first", func() {
		logs.Reset()
		n.srv.Use(httpRoute, mswGraphql.Query("GetData", data), wildcard.Query("GetOtherUser", data))
		run()
		if logs.Len() != 0 {
			t.Errorf("logs %q", logs.String())
		}
	})
	n.mswTest(file+"no console error occurs when the http handler is first, but we apply a use after it", func() {
		logs.Reset()
		n.srv.Use(httpRoute, mswGraphql.Query("GetData", data))
		n.srv.Use(mswGraphql.Query("GetData", data))
		run()
		if logs.Len() != 0 {
			t.Errorf("logs %q", logs.String())
		}
	})
	n.mswTest(file+"no console error occurs when the http handler is second to the graphql handler", func() {
		logs.Reset()
		n.srv.Use(mswGraphql.Query("GetData", data), httpRoute)
		run()
		if logs.Len() != 0 {
			t.Errorf("logs %q", logs.String())
		}
	})
	n.mswTest(file+"a console error occurs when the http handler is second to the graphql handler, and we use a wildcard link", func() {
		logs.Reset()
		n.srv.Use(wildcard.Query("GetData", data), httpRoute)
		run()
		if !regexp.MustCompile(`cannot parse query`).MatchString(logs.String()) {
			t.Errorf("logs %q", logs.String())
		}
	})
}
