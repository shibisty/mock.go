package mock

// GraphQL request handlers: MSW's graphql.link(), GraphQLHandler (graphql/graphql-handler.ts)
// and the request parsing of graphql/parse-graphql-request.ts. Subscriptions over WebSocket
// are not supported yet.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/graphql"
	"mock/internal/whatwg"
)

// GraphQLOperation is a parsed GraphQL request, as a GraphQL resolver sees it
// (MSW's GraphQL resolver extras).
type GraphQLOperation struct {
	// Query is the document source the client sent.
	Query string
	// OperationType is "query", "mutation" or "subscription".
	OperationType string
	// OperationName is the name of the executed operation; "" for an anonymous one.
	OperationName string
	// Variables are the operation variables; never nil. Files of a multipart request
	// (the GraphQL multipart request spec) are *MultipartFile values.
	Variables map[string]any
	// RawVariables is the JSON text of the variables as the client sent them, with their
	// keys in order and without files; nil when the request has no variables object.
	RawVariables json.RawMessage
}

// GraphQLPredicate decides whether a GraphQL handler applies to a request (MSW's custom
// GraphQL predicate).
type GraphQLPredicate func(r *http.Request, op GraphQLOperation, cookies map[string]string) bool

// GraphQLDocument is a GraphQL document used as a handler predicate, like a DocumentNode or
// a TypedDocumentString in MSW: the handler takes the operation type and name of the
// document's first operation.
type GraphQLDocument string

// GraphQLLink creates GraphQL handlers for one endpoint (MSW's graphql.link()).
type GraphQLLink struct {
	endpoint any
}

// GraphQL returns the GraphQL handlers for requests to endpoint, a URL pattern string
// ("https://api.example.com/graphql", "*" for any URL) or a *regexp.Regexp.
func GraphQL(endpoint any) GraphQLLink {
	switch endpoint.(type) {
	case string, *regexp.Regexp:
	default:
		panic(fmt.Sprintf("mock: unsupported GraphQL endpoint type %T (want string or *regexp.Regexp)", endpoint))
	}
	return GraphQLLink{endpoint: endpoint}
}

// Query handles GraphQL queries. predicate is an operation name, a *regexp.Regexp matched
// against the operation name, a GraphQLDocument or a GraphQLPredicate.
func (l GraphQLLink) Query(predicate any, resolver any, opts ...HandlerOption) *GraphQLHandler {
	return newGraphQLHandler("query", predicate, l.endpoint, resolver, opts)
}

// Mutation handles GraphQL mutations; predicate is as for Query.
func (l GraphQLLink) Mutation(predicate any, resolver any, opts ...HandlerOption) *GraphQLHandler {
	return newGraphQLHandler("mutation", predicate, l.endpoint, resolver, opts)
}

// Operation handles every GraphQL operation sent to the endpoint, anonymous ones included.
func (l GraphQLLink) Operation(resolver any, opts ...HandlerOption) *GraphQLHandler {
	return newGraphQLHandler("all", regexp.MustCompile(".*"), l.endpoint, resolver, opts)
}

// GraphQLHandler handles GraphQL requests (MSW's GraphQLHandler).
type GraphQLHandler struct {
	*requestHandler
	operationType string
	name          string
	nameRe        *regexp.Regexp
	predicate     GraphQLPredicate
	endpoint      any
}

func (h *GraphQLHandler) base() *requestHandler { return h.requestHandler }

// Header describes the handler, e.g. "query GetUser (origin: *)".
func (h *GraphQLHandler) Header() string { return h.header }

func endpointString(endpoint any) string {
	if re, ok := endpoint.(*regexp.Regexp); ok {
		return "/" + re.String() + "/"
	}
	return endpoint.(string)
}

func newGraphQLHandler(operationType string, predicate any, endpoint any, resolver any, opts []HandlerOption) *GraphQLHandler {
	h := &GraphQLHandler{operationType: operationType, endpoint: endpoint}
	display := ""
	switch p := predicate.(type) {
	case string:
		h.name, display = p, p
	case *regexp.Regexp:
		h.nameRe, display = p, "/"+p.String()+"/"
	case GraphQLPredicate:
		h.predicate, display = p, "[custom predicate]"
	case func(*http.Request, GraphQLOperation, map[string]string) bool:
		h.predicate, display = p, "[custom predicate]"
	case GraphQLDocument:
		doc, err := graphql.Parse(string(p))
		if err != nil {
			panic(err)
		}
		opType, opName := parseDocumentNode(doc, "")
		if opType != operationType {
			got := opType
			if got == "" {
				got = "undefined"
			}
			panic(fmt.Sprintf(`Failed to create a GraphQL handler: provided a DocumentNode with a mismatched operation type (expected "%s" but got "%s").`, operationType, got))
		}
		if opName == "" {
			panic("Failed to create a GraphQL handler: provided a DocumentNode without operation name")
		}
		h.name, display = opName, opName
	default:
		panic(fmt.Sprintf("mock: unsupported GraphQL predicate type %T (want string, *regexp.Regexp, GraphQLDocument or GraphQLPredicate)", predicate))
	}
	header := operationType + " (origin: " + endpointString(endpoint) + ")"
	if operationType != "all" {
		header = operationType
		if display != "" {
			header += " " + display
		}
		header += " (origin: " + endpointString(endpoint) + ")"
	}
	h.requestHandler = newRequestHandler(header, resolver, opts)
	return h
}

// parseDocumentNode returns the type and name of the operation called operationName, or
// of the first operation (graphql/parse-graphql-request.ts).
func parseDocumentNode(doc *graphql.Document, operationName string) (opType, opName string) {
	var def *graphql.Definition
	for i := range doc.Definitions {
		d := &doc.Definitions[i]
		if d.Kind != "OperationDefinition" {
			continue
		}
		if operationName == "" || d.Name == operationName {
			def = d
			break
		}
	}
	if def != nil {
		opType, opName = def.Operation, def.Name
	}
	if opName == "" {
		opName = operationName
	}
	return opType, opName
}

// graphQLInput is what a request carries: the query, the variables and the operation name.
type graphQLInput struct {
	query         string
	variables     map[string]any
	rawVariables  json.RawMessage
	operationName string
}

// rawObject returns the JSON text of the member name of a JSON object text, when the
// member is an object itself.
func rawObject(objectText []byte, name string) json.RawMessage {
	var members map[string]json.RawMessage
	if json.Unmarshal(objectText, &members) != nil {
		return nil
	}
	raw := members[name]
	if len(raw) == 0 || raw[0] != '{' {
		return nil
	}
	return raw
}

// parsedGraphQL is a parsed GraphQL request; nil when the request is not one.
type parsedGraphQL = GraphQLOperation

// getGraphQLInput reads the GraphQL input of a GET or POST request; nil when there is none.
func getGraphQLInput(r *http.Request, u *whatwg.URL, body []byte) (*graphQLInput, error) {
	switch {
	case strings.EqualFold(r.Method, http.MethodGet):
		query, _ := u.SearchParam("query")
		in := &graphQLInput{query: query}
		in.operationName, _ = u.SearchParam("operationName")
		variables, _ := u.SearchParam("variables")
		if v, ok := jsonParse(variables); ok {
			if in.variables, _ = v.(map[string]any); in.variables != nil {
				in.rawVariables = json.RawMessage(strings.TrimSpace(variables))
			}
		}
		return in, nil
	case strings.EqualFold(r.Method, http.MethodPost):
		if contentType := headerValue(r.Header, "Content-Type"); strings.Contains(contentType, "multipart/form-data") {
			form := parseMultipartData(string(body), contentType)
			if form == nil {
				return nil, nil
			}
			field := func(name string) any {
				switch v := form[name]; len(v) {
				case 0:
					return nil
				case 1:
					return v[0]
				default:
					return v
				}
			}
			operations, _ := field("operations").(string)
			ops, _ := jsonParse(operations)
			opsObj, _ := ops.(map[string]any)
			query, _ := opsObj["query"].(string)
			if query == "" {
				return nil, nil
			}
			in := &graphQLInput{query: query, variables: map[string]any{}}
			in.operationName, _ = opsObj["operationName"].(string)
			if vars, ok := opsObj["variables"].(map[string]any); ok && vars != nil {
				mapText, _ := field("map").(string)
				m, _ := jsonParse(mapText)
				mapObj, _ := m.(map[string]any)
				files := map[string]any{}
				for name := range form {
					if name != "operations" && name != "map" {
						files[name] = field(name)
					}
				}
				if err := extractMultipartVariables(vars, mapObj, files); err != nil {
					return nil, err
				}
				in.variables = vars
				in.rawVariables = rawObject([]byte(operations), "variables")
			}
			return in, nil
		}
		v, ok := jsonParse(string(body))
		obj, _ := v.(map[string]any)
		if !ok || obj == nil {
			return nil, nil
		}
		query, _ := obj["query"].(string)
		if query == "" {
			return nil, nil
		}
		in := &graphQLInput{query: query}
		if in.variables, _ = obj["variables"].(map[string]any); in.variables != nil {
			in.rawVariables = rawObject(body, "variables")
		}
		in.operationName, _ = obj["operationName"].(string)
		return in, nil
	}
	return nil, nil
}

// extractMultipartVariables puts the files of a multipart GraphQL request where the map
// says they go (the GraphQL multipart request spec).
func extractMultipartVariables(variables map[string]any, fileMap map[string]any, files map[string]any) error {
	operations := map[string]any{"variables": variables}
	for key, paths := range fileMap {
		file, ok := files[key]
		if !ok {
			return fmt.Errorf("Given files do not have a key '%s' .", key)
		}
		list, _ := paths.([]any)
		for _, p := range list {
			dotPath, _ := p.(string)
			parts := strings.Split(dotPath, ".")
			last := parts[len(parts)-1]
			var target any = operations
			for _, path := range parts[:len(parts)-1] {
				next, ok := property(target, path)
				if !ok {
					return fmt.Errorf("Property '%s' is not in operations.", path)
				}
				target = next
			}
			switch t := target.(type) {
			case map[string]any:
				t[last] = file
			case []any:
				if i, err := strconv.Atoi(last); err == nil && i >= 0 && i < len(t) {
					t[i] = file
				}
			}
		}
	}
	return nil
}

func property(target any, name string) (any, bool) {
	switch t := target.(type) {
	case map[string]any:
		v, ok := t[name]
		return v, ok
	case []any:
		if i, err := strconv.Atoi(name); err == nil && i >= 0 && i < len(t) && strconv.Itoa(i) == name {
			return t[i], true
		}
	}
	return nil, false
}

// parseGraphQLRequest parses a GraphQL request; nil when the request is not one. A query
// that does not parse is an error.
func parseGraphQLRequest(r *http.Request, u *whatwg.URL, body []byte) (*parsedGraphQL, error) {
	in, err := getGraphQLInput(r, u, body)
	if err != nil {
		return nil, err
	}
	if in == nil || in.query == "" {
		return nil, nil
	}
	doc, err := graphql.Parse(in.query)
	if err != nil {
		return nil, fmt.Errorf("Failed to intercept a GraphQL request to \"%s %s\": cannot parse query. See the error message from the parser below.\n\n%s",
			r.Method, toPublicUrl(u, ""), err.Error())
	}
	opType, opName := parseDocumentNode(doc, in.operationName)
	return &parsedGraphQL{Query: in.query, OperationType: opType, OperationName: opName, Variables: in.variables, RawVariables: in.rawVariables}, nil
}

// graphQLRequest caches the parsed GraphQL request for all the handlers that look at one
// request (GraphQLHandler.parsedRequestCache).
type graphQLRequest struct {
	done   bool
	parsed *parsedGraphQL
}

func (c *graphQLRequest) get(r *http.Request, u *whatwg.URL, body []byte, logf func(string, ...any)) *parsedGraphQL {
	if !c.done {
		c.done = true
		parsed, err := parseGraphQLRequest(r, u, body)
		if err != nil {
			logf("%s", err)
		}
		c.parsed = parsed
	}
	return c.parsed
}

// match is GraphQLHandler.parse and predicate: whether the handler applies, and the
// operation its resolver gets.
func (h *GraphQLHandler) match(r *http.Request, u *whatwg.URL, body []byte, cookies map[string]string, cache *graphQLRequest, logf func(string, ...any)) (bool, *GraphQLOperation) {
	var m match
	if re, ok := h.endpoint.(*regexp.Regexp); ok {
		m = matchRequestUrlRegexp(u, re)
	} else {
		var err error
		if m, err = matchRequestUrl(u, h.endpoint.(string), "", ""); err != nil {
			m.Matches = false
		}
	}
	if !m.Matches {
		return false, nil
	}
	parsed := cache.get(r, u, body, logf)
	if parsed == nil {
		return false, nil
	}
	op := *parsed
	if op.Variables == nil {
		op.Variables = map[string]any{}
	}
	if op.OperationType == "" {
		return false, &op
	}
	if op.OperationName == "" && h.operationType != "all" {
		logf("Failed to intercept a GraphQL request at \"%s %s\": anonymous GraphQL operations are not supported.\n\n"+
			"Consider naming this operation or using the \"Operation()\" request handler of \"mock.GraphQL()\" to intercept GraphQL requests regardless of their operation name/type. "+
			"Read more: https://mswjs.io/docs/api/graphql/#graphqloperationresolver", r.Method, toPublicUrl(u, ""))
		return false, &op
	}
	typeMatches := h.operationType == "all" || op.OperationType == h.operationType
	// The name is matched even when the type is not, so a custom predicate always runs.
	var nameMatches bool
	switch {
	case h.predicate != nil:
		nameMatches = h.predicate(withBody(r, r.Context(), body), op, cookies)
	case h.nameRe != nil:
		nameMatches = h.nameRe.MatchString(op.OperationName)
	default:
		nameMatches = op.OperationName == h.name
	}
	return typeMatches && nameMatches, &op
}

// adjustContentType answers with application/graphql-response+json when the client prefers
// it to application/json and the resolver used a shortcut's default Content-Type
// (GraphQLHandler.run).
func adjustGraphQLContentType(r *http.Request, resp *Response) *Response {
	if resp == nil || !resp.defaultContentType {
		return resp
	}
	values := r.Header.Values("Accept")
	if len(values) == 0 {
		return resp
	}
	accept := strings.Join(values, ", ")
	types := getAllAcceptedMimeTypes(&accept)
	gql, js := indexOf(types, "application/graphql-response+json"), indexOf(types, "application/json")
	if gql != -1 && (js == -1 || gql <= js) {
		resp = resp.clone()
		resp.Header.Set("Content-Type", "application/graphql-response+json")
	}
	return resp
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}
