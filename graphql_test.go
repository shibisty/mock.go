package mock

import (
	"net/http"
	"regexp"
	"strings"
	"testing"

	"mock/internal/whatwg"
)

func TestGraphQLHandlerHeader(t *testing.T) {
	api := GraphQL("https://api.example.com/graphql")
	nop := func(*Context) *Response { return nil }
	cases := map[string]Handler{
		"query GetUser (origin: https://api.example.com/graphql)":            api.Query("GetUser", nop),
		"mutation /^Create/ (origin: https://api.example.com/graphql)":       api.Mutation(regexp.MustCompile("^Create"), nop),
		"all (origin: https://api.example.com/graphql)":                      api.Operation(nop),
		"query [custom predicate] (origin: /graphql$/)":                      GraphQL(regexp.MustCompile("graphql$")).Query(GraphQLPredicate(func(*http.Request, GraphQLOperation, map[string]string) bool { return true }), nop),
		"query GetUser (origin: https://api.example.com/graphql) (document)": api.Query(GraphQLDocument("fragment F on User { id } query GetUser { ...F }"), nop),
	}
	for want, h := range cases {
		want = strings.TrimSuffix(want, " (document)")
		if h.Header() != want {
			t.Errorf("got %q, want %q", h.Header(), want)
		}
	}
}

func TestGraphQLHandlerPanics(t *testing.T) {
	nop := func(*Context) *Response { return nil }
	api := GraphQL("*")
	cases := map[string]func(){
		`provided a DocumentNode with a mismatched operation type (expected "mutation" but got "query")`: func() {
			api.Mutation(GraphQLDocument("query GetUser { id }"), nop)
		},
		`(expected "query" but got "undefined")`:         func() { api.Query(GraphQLDocument("fragment F on T { id }"), nop) },
		"provided a DocumentNode without operation name": func() { api.Query(GraphQLDocument("{ id }"), nop) },
		"Syntax Error: Unexpected <EOF>.":                func() { api.Query(GraphQLDocument(""), nop) },
		"unsupported GraphQL predicate type int":         func() { api.Query(1, nop) },
		"unsupported GraphQL endpoint type int":          func() { GraphQL(1) },
	}
	for want, fn := range cases {
		func() {
			defer func() {
				r := recover()
				msg := ""
				if err, ok := r.(error); ok {
					msg = err.Error()
				} else if s, ok := r.(string); ok {
					msg = s
				}
				if !strings.Contains(msg, want) {
					t.Errorf("panic %v, want %q", r, want)
				}
			}()
			fn()
		}()
	}
}

func TestGraphQLRequestEdgeCases(t *testing.T) {
	parse := func(method, rawURL, contentType, body string) (*GraphQLOperation, error) {
		r, _ := http.NewRequest(method, rawURL, strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		u, err := whatwg.Parse(rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return parseGraphQLRequest(r, u, []byte(body))
	}
	multipart := func(operations, fileMap string) string {
		const b = "--x\r\nContent-Disposition: form-data; name=\""
		return b + "operations\"\r\n\r\n" + operations + "\r\n" + b + "map\"\r\n\r\n" + fileMap + "\r\n" +
			b + "0\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\nA\r\n--x--\r\n"
	}
	const mp = "multipart/form-data; boundary=x"

	if op, err := parse("PUT", "http://x/graphql", "application/json", `{"query":"{ a }"}`); op != nil || err != nil {
		t.Errorf("PUT: %v %v", op, err)
	}
	op, err := parse("GET", "http://x/graphql?query=%7B+a+%7D&variables=%7B%22b%22%3A1%7D", "", "")
	if err != nil || op.OperationType != "query" || string(op.RawVariables) != `{"b":1}` {
		t.Errorf("GET: %+v %v", op, err)
	}
	if op, err := parse("POST", "http://x/graphql", mp, "garbage"); op != nil || err != nil {
		t.Errorf("bad multipart: %v %v", op, err)
	}
	if op, err := parse("POST", "http://x/graphql", mp, multipart(`{"variables":{}}`, `{}`)); op != nil || err != nil {
		t.Errorf("multipart without query: %v %v", op, err)
	}
	if _, err := parse("POST", "http://x/graphql", mp, multipart(`{"query":"{ a }","variables":{"f":null}}`, `{"9":["variables.f"]}`)); err == nil || err.Error() != "Given files do not have a key '9' ." {
		t.Errorf("missing file: %v", err)
	}
	if _, err := parse("POST", "http://x/graphql", mp, multipart(`{"query":"{ a }","variables":{"f":null}}`, `{"0":["variables.g.h"]}`)); err == nil || err.Error() != "Property 'g' is not in operations." {
		t.Errorf("missing property: %v", err)
	}
	op, err = parse("POST", "http://x/graphql", mp, multipart(`{"query":"{ a }","variables":{"l":[null]}}`, `{"0":["variables.l.0","variables.l.5"]}`))
	if err != nil || op.Variables["l"].([]any)[0].(*MultipartFile).Body != "A" || string(op.RawVariables) != `{"l":[null]}` {
		t.Errorf("list file: %+v %v", op, err)
	}
	if _, err := parse("POST", "http://x/graphql", mp, multipart(`{"query":"{ a }","variables":{"l":[null]}}`, `{"0":["variables.l.01.x"]}`)); err == nil {
		t.Error("a non-canonical index must not resolve")
	}
}
