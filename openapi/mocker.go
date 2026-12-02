package openapi

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mock/internal/jsonv"
)

// mockConfig is IHttpOperationConfig.
type mockConfig struct {
	MediaTypes     []string
	Code           int // 0 when not forced
	ExampleKey     string
	HasExampleKey  bool
	Dynamic        bool
	Seed           string
	IgnoreExamples bool
}

// negotiation is IHttpNegotiationResult.
type negotiation struct {
	code       string
	mediaType  string
	hasMedia   bool
	example    *Example // bodyExample
	schema     *jsonv.Object
	headers    []*Param
	deprecated bool
}

// ---- InternalHelpers ----

func findFirstExample(c *Content) *Example {
	if len(c.Examples) == 0 {
		return nil
	}
	return c.Examples[0]
}

func findExampleByKey(c *Content, key string) *Example {
	for _, e := range c.Examples {
		if e.Key == key {
			return e
		}
	}
	return nil
}

func findBestContentByMediaType(contents []*Content, mediaTypes []string) (*Content, error) {
	types := make([]string, len(contents))
	for i, c := range contents {
		types[i] = c.MediaType
	}
	if best, ok := acceptsType(strings.Join(mediaTypes, ","), types); ok && best != "" {
		for _, c := range contents {
			if c.MediaType == best {
				return c, nil
			}
		}
	}
	var stripped []string
	for _, mt := range mediaTypes {
		ct, err := parseContentType(mt)
		if err != nil {
			return nil, err
		}
		other := false
		for k := range ct.Parameters {
			if k != "q" {
				other = true
			}
		}
		if !other {
			continue
		}
		params := map[string]string{}
		if q, ok := ct.Parameters["q"]; ok {
			params["q"] = q
		}
		s, err := (&contentType{Type: ct.Type, Parameters: params}).format()
		if err != nil {
			return nil, err
		}
		stripped = append(stripped, s)
	}
	if len(stripped) == 0 {
		return nil, nil
	}
	return findBestContentByMediaType(contents, stripped)
}

func findDefaultContentType(contents []*Content) *Content {
	for _, c := range contents {
		if c.MediaType == "*/*" {
			return c
		}
	}
	return nil
}

var lowest2xxRe = regexp.MustCompile(`^2(\d\d|XX)$`)
var rangeCodeRe = regexp.MustCompile(`^\dXX$`)

func normalizeRange(r *Response) *Response {
	if rangeCodeRe.MatchString(r.Code) {
		c := *r
		c.Code = r.Code[:1] + "00"
		return &c
	}
	return r
}

func findLowest2xx(responses []*Response) *Response {
	var list []*Response
	for _, r := range responses {
		if lowest2xxRe.MatchString(r.Code) {
			list = append(list, r)
		}
	}
	if len(list) == 0 {
		return nil
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Code < list[j].Code })
	return normalizeRange(list[0])
}

func findFirstResponse(responses []*Response) *Response {
	if len(responses) == 0 {
		return nil
	}
	return normalizeRange(responses[0])
}

func findResponseByStatusCode(responses []*Response, code int) *Response {
	s := strconv.Itoa(code)
	for _, r := range responses {
		if strings.ToLower(r.Code) == s {
			return r
		}
	}
	for _, r := range responses {
		if r.Code == s[:1]+"XX" {
			c := *r
			c.Code = s
			return &c
		}
	}
	return nil
}

func findDefaultResponse(responses []*Response, code int) *Response {
	for _, r := range responses {
		if r.Code == "default" {
			c := *r
			c.Code = strconv.Itoa(code)
			return &c
		}
	}
	return nil
}

func contentHasExamples(c *Content) bool { return len(c.Examples) > 0 }

// ---- NegotiatorHelpers ----

func createEmptyResponse(code string, headers []*Param, mediaTypes []string) *negotiation {
	if code == "204" {
		return &negotiation{code: code, headers: headers}
	}
	for _, mt := range mediaTypes {
		if strings.Contains(mt, "*/*") {
			return &negotiation{code: code, headers: headers}
		}
	}
	return nil
}

func byPartialOptionsAndContent(code string, cfg *mockConfig, c *Content) (*negotiation, error) {
	if cfg.HasExampleKey && cfg.ExampleKey != "" {
		ex := findExampleByKey(c, cfg.ExampleKey)
		if ex == nil {
			return nil, problem(tplNotFound, "Response for contentType: "+c.MediaType+" and exampleKey: "+cfg.ExampleKey+" does not exist.")
		}
		return &negotiation{code: code, mediaType: c.MediaType, hasMedia: true, example: ex, schema: c.Schema}, nil
	}
	if cfg.Dynamic {
		if c.Schema == nil {
			return nil, errors.New("Tried to force a dynamic response for: " + c.MediaType + " but schema is not defined.")
		}
		return &negotiation{code: code, mediaType: c.MediaType, hasMedia: true, schema: c.Schema}, nil
	}
	if ex := findFirstExample(c); ex != nil {
		return &negotiation{code: code, mediaType: c.MediaType, hasMedia: true, example: ex, schema: c.Schema}, nil
	}
	return &negotiation{code: code, mediaType: c.MediaType, hasMedia: true, schema: c.Schema}, nil
}

func negotiateDefaultMediaType(code string, cfg *mockConfig, r *Response) (*negotiation, error) {
	var content *Content
	if r.Contents != nil {
		content = findDefaultContentType(r.Contents)
		if content == nil {
			var err error
			content, err = findBestContentByMediaType(r.Contents, []string{"application/json", "*/*"})
			if err != nil {
				return nil, err
			}
		}
	}
	if content == nil {
		return &negotiation{code: code, mediaType: "text/plain", hasMedia: true, example: &Example{Key: "default", Value: jsonv.Undefined{}}, headers: r.Headers}, nil
	}
	n, err := byPartialOptionsAndContent(code, cfg, content)
	if err != nil {
		return nil, err
	}
	n.headers = r.Headers
	return n, nil
}

func negotiateBySpecificResponse(method string, cfg *mockConfig, r *Response) (*negotiation, error) {
	if method == "head" {
		return &negotiation{code: r.Code, headers: r.Headers}, nil
	}
	if len(cfg.MediaTypes) == 0 {
		return negotiateDefaultMediaType(r.Code, cfg, r)
	}
	var content *Content
	if r.Contents != nil {
		var err error
		content, err = findBestContentByMediaType(r.Contents, cfg.MediaTypes)
		if err != nil {
			return nil, err
		}
	}
	if content == nil {
		if len(r.Contents) > 0 {
			if n := createEmptyResponse(r.Code, r.Headers, cfg.MediaTypes); n != nil {
				return n, nil
			}
			return nil, problem(tplNotAcceptable, "Unable to find content for "+strings.Join(cfg.MediaTypes, ","))
		}
		return &negotiation{code: r.Code, headers: r.Headers}, nil
	}
	n, err := byPartialOptionsAndContent(r.Code, cfg, content)
	if err != nil {
		return nil, err
	}
	n.headers = r.Headers
	if n.mediaType == "*/*" {
		n.mediaType = "text/plain"
	}
	return n, nil
}

func negotiateForUnspecifiedCode(op *Operation, cfg *mockConfig) (*negotiation, error) {
	r := findLowest2xx(op.Responses)
	if r == nil {
		r = findDefaultResponse(op.Responses, 200)
	}
	if r == nil {
		r = findFirstResponse(op.Responses)
	}
	if r == nil {
		return nil, problem(tplNoResponseDefined, "")
	}
	return negotiateBySpecificResponse(op.Method, cfg, r)
}

func negotiateBySpecificCode(op *Operation, cfg *mockConfig, code int) (*negotiation, error) {
	r := findResponseByStatusCode(op.Responses, code)
	if r == nil {
		r = findDefaultResponse(op.Responses, code)
	}
	if r == nil {
		return nil, problem(tplNotFound, "Requested status code "+strconv.Itoa(code)+" is not defined in the document.")
	}
	n, err := negotiateBySpecificResponse(op.Method, cfg, r)
	if err == nil {
		return n, nil
	}
	n, err = negotiateForUnspecifiedCode(op, cfg)
	if err != nil {
		s := jsErrorString(err)
		return nil, errors.New(s + ". We tried default response, but we got " + s)
	}
	return n, nil
}

// jsErrorString is Error.prototype.toString.
func jsErrorString(err error) string {
	switch e := err.(type) {
	case *ProblemError:
		return e.Type + ": " + e.Title
	case *namedError:
		return e.name + ": " + e.message
	}
	return "Error: " + err.Error()
}

func negotiateForValidRequest(op *Operation, cfg *mockConfig) (*negotiation, error) {
	if cfg.Code != 0 {
		return negotiateBySpecificCode(op, cfg, cfg.Code)
	}
	return negotiateForUnspecifiedCode(op, cfg)
}

func findResponseForCodes(responses []*Response, codes []int) *Response {
	for _, c := range codes {
		if r := findResponseByStatusCode(responses, c); r != nil {
			return r
		}
	}
	return findDefaultResponse(responses, codes[0])
}

func negotiateForInvalidRequest(responses []*Response, codes []int, exampleKey string, hasKey bool) (*negotiation, error) {
	r := findResponseForCodes(responses, codes)
	if r == nil {
		return nil, errors.New("No 422, 400, or default responses defined")
	}
	var withExamples *Content
	for _, c := range r.Contents {
		if contentHasExamples(c) {
			withExamples = c
			break
		}
	}
	if withExamples == nil {
		for _, c := range r.Contents {
			if c.Schema != nil {
				return &negotiation{code: r.Code, mediaType: c.MediaType, hasMedia: true, schema: c.Schema, headers: r.Headers}, nil
			}
		}
		if n := createEmptyResponse(r.Code, r.Headers, []string{"*/*"}); n != nil {
			return n, nil
		}
		return nil, errors.New("Neither schema nor example defined for " + r.Code + " response.")
	}
	var ex *Example
	if !hasKey {
		ex = withExamples.Examples[0]
	} else {
		ex = findExampleByKey(withExamples, exampleKey)
		if ex == nil {
			return nil, problem(tplNotFound, "Response for contentType: "+withExamples.MediaType+" and exampleKey: "+exampleKey+" does not exist.")
		}
	}
	return &negotiation{code: r.Code, mediaType: withExamples.MediaType, hasMedia: true, headers: r.Headers, example: ex}, nil
}

// ---- mocker/index.ts ----

func findValidationByCode(vs []Diagnostic, code any) *Diagnostic {
	for i := range vs {
		if vs[i].Code == code {
			return &vs[i]
		}
	}
	return nil
}

func expectedCodesForViolations(vs []Diagnostic) []int {
	if findValidationByCode(vs, 401) != nil {
		return []int{401}
	}
	if findValidationByCode(vs, 415) != nil {
		return []int{415, 422, 400}
	}
	return []int{422, 400}
}

func createResponseForViolations(vs []Diagnostic) error {
	if sv := findValidationByCode(vs, 401); sv != nil {
		return unauthorisedProblem(sv.Tags)
	}
	if cv := findValidationByCode(vs, 415); cv != nil {
		return problem(tplInvalidContentType, cv.Message)
	}
	p := problem(tplUnprocessableEntity, "Your request is not valid and no HTTP validation response was found in the spec, so Prism is generating this error for you.")
	list := make([]any, len(vs))
	for i, d := range vs {
		list[i] = d.object(nil)
	}
	p.Additional = jsonv.FromPairs(jsonv.Pair{Key: "validation", Value: list})
	return p
}

func unauthorisedProblem(tags []string) *ProblemError {
	p := problem(tplUnauthorized, "Your request does not fullfil the security requirements and no HTTP unauthorized response was found in the spec, so Prism is generating this error for you.")
	if len(tags) > 0 {
		v := strings.Join(tags, ",")
		p.Additional = jsonv.FromPairs(jsonv.Pair{Key: "headers", Value: jsonv.FromPairs(jsonv.Pair{Key: "WWW-Authenticate", Value: v})})
		p.Headers = [][2]string{{"WWW-Authenticate", v}}
	}
	return p
}

func createInvalidInputResponse(vs []Diagnostic, responses []*Response, cfg *mockConfig) (*negotiation, error) {
	codes := expectedCodesForViolations(vs)
	fromExpected := false
	if cfg.Code != 0 {
		for _, c := range codes {
			if c == cfg.Code {
				fromExpected = true
			}
		}
	}
	n, err := negotiateForInvalidRequest(responses, codes, cfg.ExampleKey, fromExpected && cfg.HasExampleKey)
	if err != nil {
		if p, ok := err.(*ProblemError); ok && p.Status == 404 {
			return nil, p
		}
		return nil, createResponseForViolations(vs)
	}
	return n, nil
}

func negotiateResponse(op *Operation, cfg *mockConfig, validations []Diagnostic) (*negotiation, error) {
	hasErrors := false
	for _, v := range validations {
		if v.Severity == SeverityError {
			hasErrors = true
		}
	}
	if hasErrors {
		return createInvalidInputResponse(validations, op.Responses, cfg)
	}
	return negotiateForValidRequest(op, cfg)
}

// mockResponse is IHttpResponse.
type mockResponse struct {
	status  int
	headers [][2]any // name and value (string, number or null; Undefined for none)
	body    any      // jsonv value; Undefined for none
}

func (m *Mock) mock(op *Operation, req *request, validations []Diagnostic, cfg *mockConfig) (*mockResponse, error) {
	if len(cfg.MediaTypes) == 0 {
		if accept, ok := req.header("accept"); ok && accept != "" {
			cfg.MediaTypes = strings.Split(accept, ",")
		}
	}
	gen := func(schema *jsonv.Object) (any, error) {
		if cfg.Dynamic {
			return m.generateDynamic(op, schema, cfg.Seed)
		}
		return sample(schema, op.root)
	}
	n, err := negotiateResponse(op, cfg, validations)
	if err != nil {
		return nil, err
	}
	if op.Deprecated {
		n.deprecated = true
	}
	body, err := computeBody(n, gen, cfg.IgnoreExamples)
	if err != nil {
		return nil, err
	}
	headers, err := computeHeaders(n.headers, gen)
	if err != nil {
		return nil, err
	}
	code, _ := strconv.Atoi(n.code)
	if code == 0 {
		code = int(jsonv.StringToNumber(n.code))
	}
	res := &mockResponse{status: code, headers: headers, body: body}
	if n.hasMedia && n.mediaType != "" {
		res.headers = setHeaderValue(res.headers, "Content-type", n.mediaType)
	}
	if n.deprecated {
		res.headers = setHeaderValue(res.headers, "deprecation", "true")
	}
	return res, nil
}

// setHeaderValue sets a key of the response's header object (keys compare exactly, as
// object keys do).
func setHeaderValue(h [][2]any, name string, v any) [][2]any {
	for i := range h {
		if h[i][0] == name {
			h[i][1] = v
			return h
		}
	}
	return append(h, [2]any{name, v})
}

func mapGeneratorError(err error, source string) error {
	if errors.Is(err, errSchemaTooComplex) {
		return problem(tplSchemaTooComplex, "Unable to generate "+source+" for response. The schema is too complex to generate.")
	}
	return err
}

func computeBody(n *negotiation, gen func(*jsonv.Object) (any, error), ignoreExamples bool) (any, error) {
	if !ignoreExamples && n.example != nil && !n.example.External && !jsonv.IsUndefined(n.example.Value) {
		return n.example.Value, nil
	}
	if n.schema != nil {
		v, err := gen(n.schema)
		if err != nil {
			return nil, mapGeneratorError(err, "body")
		}
		return v, nil
	}
	return jsonv.Undefined{}, nil
}

func computeHeaders(headers []*Param, gen func(*jsonv.Object) (any, error)) ([][2]any, error) {
	var out [][2]any
	// keyBy name (the last header of a name wins), then fp-ts Record.sequence, which
	// visits keys in sorted order.
	byName := map[string]*Param{}
	var names []string
	for _, h := range headers {
		if _, seen := byName[h.Name]; !seen {
			names = append(names, h.Name)
		}
		byName[h.Name] = h
	}
	sort.Strings(names)
	sorted := make([]*Param, len(names))
	for i, n := range names {
		sorted[i] = byName[n]
	}
	for _, h := range sorted {
		var v any = nil
		if h.Schema != nil {
			if len(h.Examples) > 0 {
				if ex := h.Examples[0]; !ex.External {
					v = ex.Value
				}
			} else {
				g, err := gen(h.Schema)
				if err != nil {
					return nil, mapGeneratorError(err, "header")
				}
				switch g.(type) {
				case float64, string:
					v = g
				}
			}
		}
		out = setHeaderValue(out, h.Name, v)
	}
	return out, nil
}
