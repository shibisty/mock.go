package openapi

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/internal/whatwg"
)

// Options configures a Mock. The zero value behaves like `prism mock <document>`.
type Options struct {
	// Dynamic generates responses from schemas instead of returning examples (prism -d).
	Dynamic bool
	// Errors turns response validation errors into 500 answers (prism --errors).
	Errors bool
	// NoCORS disables the CORS headers and the OPTIONS preflight answer (prism --cors=false).
	NoCORS bool
	// IgnoreExamples generates bodies even where examples exist (prism --ignore-examples).
	IgnoreExamples bool
	// Seed makes dynamic responses reproducible (prism --seed).
	Seed string
	// NoFillProperties stops dynamic generation from adding properties a schema does not
	// require (prism --json-schema-faker-fillProperties=false).
	NoFillProperties bool
}

// Mock answers HTTP requests from an OpenAPI 2/3 document the way Prism's mock server does.
type Mock struct {
	ops  []*Operation
	opts Options
	// jsfOpts are the json-schema-faker options for dynamic responses.
	jsfOpts map[string]any
}

// New loads an OpenAPI 2 or 3 document (YAML or JSON) and returns a mock server for it.
func New(document []byte, opts Options) (*Mock, error) {
	ops, err := Load(document)
	if err != nil {
		return nil, err
	}
	return FromOperations(ops, opts)
}

// FromOperations returns a mock server for operations loaded before (Load). Loading a
// large document takes time; mocks with different options can share its operations,
// which requests do not change.
func FromOperations(ops []*Operation, opts Options) (*Mock, error) {
	if len(ops) == 0 {
		return nil, errors.New("openapi: no operations found in the current file")
	}
	return &Mock{ops: ops, opts: opts, jsfOpts: configureJSF(ops[0].root, opts.NoFillProperties)}, nil
}

// Load parses and normalizes a document into its operations.
func Load(document []byte) ([]*Operation, error) {
	raw, err := parseDocument(document)
	if err != nil {
		return nil, err
	}
	deref, err := dereference(raw)
	if err != nil {
		return nil, err
	}
	root := decycle(deref)
	doc, ok := root.(*jsonv.Object)
	if !ok {
		return nil, errors.New("openapi: unsupported document format")
	}
	t, err := newTransformer(root)
	if err != nil {
		return nil, err
	}
	switch {
	case !jsonv.IsUndefined(doc.Value("swagger")):
		return t.operations(t.oas2Operation)
	case !jsonv.IsUndefined(doc.Value("openapi")):
		return t.operations(t.oas3Operation)
	case isPostmanCollection(doc):
		return t.postmanOperations()
	}
	return nil, errors.New("openapi: unsupported document format")
}

func isPostmanCollection(doc *jsonv.Object) bool {
	_, items := doc.Value("item").([]any)
	return items && !jsonv.IsUndefined(obj(doc.Value("info")).Value("name"))
}

// Operations returns the normalized operations of the document.
func (m *Mock) Operations() []*Operation { return m.ops }

// response is an answer with headers in the order Node would send them.
type response struct {
	status  int
	headers [][2]string
	body    []byte
	hasBody bool
}

func (r *response) set(name, value string) {
	for i, h := range r.headers {
		if strings.EqualFold(h[0], name) {
			r.headers[i] = [2]string{name, value}
			return
		}
	}
	r.headers = append(r.headers, [2]string{name, value})
}

func (r *response) get(name string) (string, bool) {
	for _, h := range r.headers {
		if strings.EqualFold(h[0], name) {
			return h[1], true
		}
	}
	return "", false
}

// send is micri's send followed by Node's implicit headers.
func (r *response) send(method string, status int, body any) {
	r.status = status
	switch b := body.(type) {
	case nil, jsonv.Undefined:
		if method != "head" && status != 204 && status != 304 && !(status >= 100 && status < 200) {
			r.set("Content-Length", "0")
		}
	case string:
		if _, ok := r.get("Content-Type"); !ok {
			r.set("Content-Type", "text/plain; charset=utf-8")
		}
		r.set("Content-Length", strconv.Itoa(len(b)))
		r.body, r.hasBody = []byte(b), true
	}
}

// ServeHTTP answers a request.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	res := m.respond(r)
	h := w.Header()
	for _, kv := range res.headers {
		if (res.status == 204 || res.status == 304 || r.Method == http.MethodHead) && strings.EqualFold(kv[0], "Content-Length") {
			continue
		}
		h[kv[0]] = append(h[kv[0]], kv[1])
	}
	// Prism writes "Content-type" as the mocked response spells it; net/http only knows
	// the canonical key and would add a sniffed Content-Type next to it. A nil value
	// stops that and sends nothing more.
	if _, ok := h["Content-Type"]; !ok {
		for k := range h {
			if strings.EqualFold(k, "Content-Type") {
				h["Content-Type"] = nil
				break
			}
		}
	}
	w.WriteHeader(res.status)
	if res.hasBody && r.Method != http.MethodHead && res.status != 204 && res.status != 304 {
		_, _ = w.Write(res.body)
	}
}

func (m *Mock) respond(r *http.Request) *response {
	res := &response{}
	headers := nodeHeaders(r)
	hv := func(name string) string {
		s, _ := (&request{headers: headers}).header(name)
		return s
	}
	if !m.opts.NoCORS {
		origin := hv("origin")
		if origin == "" {
			origin = "*"
		}
		reqHeaders := hv("access-control-request-headers")
		if reqHeaders == "" {
			reqHeaders = "*"
		}
		expose := hv("access-control-expose-headers")
		if expose == "" {
			expose = "*"
		}
		res.set("Access-Control-Allow-Origin", origin)
		res.set("Access-Control-Allow-Headers", reqHeaders)
		res.set("Access-Control-Allow-Credentials", "true")
		res.set("Access-Control-Expose-Headers", expose)
		if r.Method == http.MethodOptions && hv("origin") != "" && hv("access-control-request-method") != "" {
			method := hv("access-control-request-method")
			res.set("Access-Control-Allow-Methods", method)
			res.set("Vary", "origin")
			res.set("Content-Length", "0")
			res.status = 204
			return res
		}
	}
	m.handle(r, headers, res)
	return res
}

var maxSafeHeaderLength = 8*1024 - 100

func (m *Mock) handle(r *http.Request, headers *jsonv.Object, res *response) {
	method := strings.ToLower(r.Method)
	if method == "" {
		method = "get"
	}
	body, err := readBody(r, headers)
	if err != nil {
		micriError(res, method, headers, err)
		return
	}
	target := r.URL.RequestURI()
	if r.RequestURI != "" {
		target = r.RequestURI
	}
	u, perr := whatwg.ParseString(target, "http://example.com")
	if perr != nil {
		micriError(res, method, headers, perr)
		return
	}
	query := parseSearchParams(strings.TrimPrefix(u.Search(), "?"))
	req := &request{method: method, path: u.Pathname(), query: query, headers: headers, body: body}
	if s, ok := query.Value("__server").(string); ok {
		req.baseURL = s
	} else if a, ok := query.Value("__server").([]any); ok && len(a) > 0 {
		req.baseURL, _ = a[0].(string)
	}

	cfg, err := m.requestConfig(req)
	if err != nil {
		m.fail(res, method, err)
		return
	}
	out, inV, outV, err := m.request(req, cfg)
	if err != nil {
		m.fail(res, method, err)
		return
	}
	var all []*jsonv.Object
	var errorViolations []any
	for _, d := range inV {
		all = append(all, d.object([]string{"request"}))
	}
	for _, d := range outV {
		o := d.object([]string{"response"})
		all = append(all, o)
		if d.Severity == SeverityError {
			errorViolations = append(errorViolations, o)
		}
	}
	if len(all) > 0 {
		list := make([]any, len(all))
		for i, o := range all {
			list[i] = o
		}
		v, _ := jsonv.Stringify(list)
		if len(v) > maxSafeHeaderLength {
			v = "Too many violations! " + v[:maxSafeHeaderLength]
		}
		res.set("sl-violations", v)
		if m.opts.Errors && len(errorViolations) > 0 {
			p := problem(tplViolations, "Your request/response is not valid and the --errors flag is set, so Prism is generating this error for you.")
			p.Additional = jsonv.FromPairs(jsonv.Pair{Key: "validation", Value: errorViolations})
			m.fail(res, method, p)
			return
		}
	}
	for _, h := range out.headers {
		name := h[0].(string)
		switch v := h[1].(type) {
		case jsonv.Undefined:
			m.fail(res, method, &namedError{name: "TypeError", message: fmt.Sprintf("Invalid value \"undefined\" for header \"%s\"", name)})
			return
		default:
			res.set(name, jsonv.ToString(v))
		}
	}
	ct, _ := res.get("content-type")
	payload, err := serialize(out.body, ct)
	if err != nil {
		m.fail(res, method, err)
		return
	}
	res.send(method, out.status, payload)
}

// fail answers an error as application/problem+json.
func (m *Mock) fail(res *response, method string, err error) {
	doc, status, extra := problemDocument(err)
	res.set("content-type", "application/problem+json")
	for _, h := range extra {
		res.set(h[0], h[1])
	}
	s, _ := jsonv.Stringify(doc)
	res.send(method, status, s)
}

// micriError is micri's sendError for errors thrown before Prism takes over.
func micriError(res *response, method string, headers *jsonv.Object, err error) {
	accept, _ := (&request{headers: headers}).header("accept")
	a := accept
	if a == "" {
		a = "*/*"
	}
	r := "*/*"
	if ct, perr := parseContentType(a); perr == nil {
		r = ct.Type
	}
	jsonAccept := r == "*/*" || accept == "application/json"
	status, code, message := 500, "internal_server_error", "Internal Server Error"
	var me *micriErr
	if errors.As(err, &me) {
		status, code, message = me.status, me.code, me.message
	}
	if jsonAccept {
		doc := jsonv.FromPairs(jsonv.Pair{Key: "error", Value: jsonv.FromPairs(jsonv.Pair{Key: "code", Value: code}, jsonv.Pair{Key: "message", Value: message})})
		s, _ := jsonv.Stringify(doc)
		if _, ok := res.get("Content-Type"); !ok {
			res.set("Content-Type", "application/json; charset=utf-8")
		}
		res.send(method, status, s)
		return
	}
	res.send(method, status, message)
}

type micriErr struct {
	status        int
	code, message string
}

func (e *micriErr) Error() string { return e.message }

// readBody is prism-http-server's parseRequestBody.
func readBody(r *http.Request, headers *jsonv.Object) (any, error) {
	req := &request{headers: headers}
	cl, hasCL := req.header("content-length")
	_, hasTE := req.header("transfer-encoding")
	if r.Body == nil || cl == "0" || (!hasTE && !hasCL) {
		if r.Body != nil {
			_, _ = io.Copy(io.Discard, r.Body)
		}
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 10<<20+1))
	if err != nil {
		return nil, &micriErr{400, "invalid_body", "Invalid body"}
	}
	if len(data) > 10<<20 {
		return nil, &micriErr{413, "request_entity_too_large", "Body exceeded 10mb limit"}
	}
	ct, _ := req.header("content-type")
	text := string(bytes.ToValidUTF8(data, []byte("�")))
	if typeIs(ct, "application/json", "application/*+json") != "" {
		v, err := jsonv.Parse(text)
		if err != nil {
			return nil, &micriErr{400, "invalid_json", "Invalid JSON"}
		}
		return v, nil
	}
	return text, nil
}

// requestConfig is getHttpConfigFromRequest merged into the server's mock config.
func (m *Mock) requestConfig(req *request) (*mockConfig, error) {
	cfg := &mockConfig{Dynamic: m.opts.Dynamic, IgnoreExamples: m.opts.IgnoreExamples, Seed: m.opts.Seed}
	prefs := jsonv.NewObject()
	if prefer, ok := req.header("prefer"); ok && prefer != "" {
		prefs = parsePreferHeader(prefer)
	} else {
		for _, k := range []string{"code", "dynamic", "seed", "example"} {
			if v, ok := req.query.Get("__" + k); ok {
				prefs.Set(k, v)
			}
		}
	}
	var problems []string
	decodeString := func(key string) (string, bool) {
		v, ok := prefs.Get(key)
		if !ok || jsonv.IsUndefined(v) {
			return "", false
		}
		s, isStr := v.(string)
		if !isStr {
			enc, _ := jsonv.Stringify(v)
			problems = append(problems, "optional property \""+key+"\"\n└─ cannot decode "+enc+", should be string")
			return "", false
		}
		return s, true
	}
	if s, ok := decodeString("code"); ok {
		if regexp.MustCompile(`^\d{3}$`).MatchString(s) {
			cfg.Code, _ = strconv.Atoi(s)
		} else {
			problems = append(problems, "optional property \"code\"\n└─ cannot decode "+jsonv.QuoteString(s)+", should be a number")
		}
	}
	if s, ok := decodeString("dynamic"); ok {
		switch s {
		case "true":
			cfg.Dynamic = true
		case "false":
			cfg.Dynamic = false
		default:
			problems = append(problems, "optional property \"dynamic\"\n└─ cannot decode "+jsonv.QuoteString(s)+", should be a boolean")
		}
	}
	if s, ok := decodeString("seed"); ok {
		cfg.Seed = s
	}
	if s, ok := decodeString("example"); ok {
		cfg.ExampleKey, cfg.HasExampleKey = s, true
	}
	if len(problems) > 0 {
		return nil, problem(tplUnprocessableEntity, strings.Join(problems, "\n"))
	}
	return cfg, nil
}

// parsePreferHeader is the parse-prefer-header package.
func parsePreferHeader(prefer string) *jsonv.Object {
	result := jsonv.NewObject()
	for _, pref := range splitUnquoted(prefer, ',') {
		var base *string
		for _, seg := range splitUnquoted(pref, ';') {
			token, value := "", ""
			if i := strings.IndexByte(seg, '='); i < 0 {
				token = strings.ToLower(strings.TrimSpace(seg))
			} else {
				token = strings.ToLower(strings.TrimSpace(seg[:i]))
				value = strings.TrimSpace(seg[i+1:])
				if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
					value = value[1 : len(value)-1]
				} else if value == `"` {
					value = ""
				}
			}
			if base == nil {
				b := token
				base = &b
			} else {
				token = *base + "-" + token
			}
			key := camelCase(token)
			if v, ok := result.Get(key); !ok || jsonv.Nullish(v) {
				if value != "" {
					result.Set(key, value)
				} else {
					result.Set(key, true)
				}
			}
		}
	}
	return result
}

func splitUnquoted(s string, sep byte) []string {
	var out []string
	start, quote := 0, false
	for i := 0; i <= len(s); i++ {
		c := sep
		if i < len(s) {
			c = s[i]
		}
		if c == '"' {
			quote = !quote
		} else if c == sep && !quote {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return out
}

var camelWordRe = regexp.MustCompile(`[A-Z]{2,}(?:[a-z]|$)|[A-Z]?[a-z]+|[A-Z]+|[0-9]+`)

// camelCase is lodash.camelcase for the ASCII tokens a Prefer header carries.
func camelCase(s string) string {
	words := camelWordRe.FindAllString(s, -1)
	var b strings.Builder
	for i, w := range words {
		w = strings.ToLower(w)
		if i > 0 && w != "" {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		b.WriteString(w)
	}
	return b.String()
}

// serialize is prism-http-server's serialize.
func serialize(payload any, ct string) (any, error) {
	if ct == "" && !jsonv.Truthy(payload) {
		return jsonv.Undefined{}, nil
	}
	if ct != "" {
		switch {
		case typeIs(ct, "application/json", "application/*+json") != "":
			s, ok := jsonv.Stringify(payload)
			if !ok {
				return jsonv.Undefined{}, nil
			}
			return s, nil
		case typeIs(ct, "application/xml", "application/*+xml") != "":
			if s, ok := payload.(string); ok {
				return s, nil
			}
			return buildXML(jsonv.FromPairs(jsonv.Pair{Key: "xml", Value: payload})), nil
		case typeIs(ct, "text/*") != "":
			switch payload.(type) {
			case string, jsonv.Undefined:
				return payload, nil
			}
			return nil, &namedError{name: "https://stoplight.io/prism/errors#NO_COMPLEX_OBJECT_TEXT", message: "Cannot serialise complex objects as text", detail: "Cannot serialise complex objects as text", status: 500}
		}
	}
	if s, ok := payload.(string); ok {
		return s, nil
	}
	if ct == "" {
		return nil, errors.New("Cannot find serializer for undefined")
	}
	return nil, errors.New("Cannot find serializer for " + ct)
}

// request runs Prism's pipeline: route, validate the input, mock, validate the output.
func (m *Mock) request(req *request, cfg *mockConfig) (*mockResponse, []Diagnostic, []Diagnostic, error) {
	op, err := route(m.ops, req.method, req.path, req.baseURL)
	if err != nil {
		return nil, nil, nil, err
	}
	var inV []Diagnostic
	inV = append(inV, validateSecurity(op, req)...)
	inV = append(inV, validateInput(op, req)...)
	out, err := m.mock(op, req, inV, cfg)
	if err != nil {
		return nil, nil, nil, err
	}
	outV := validateOutput(op, out)
	return out, inV, outV, nil
}
