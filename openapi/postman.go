package openapi

import (
	"crypto/rand"
	"fmt"
	"math"
	"regexp"
	"strings"

	"mock/internal/jsonv"
	"mock/internal/whatwg"
)

// This file ports @stoplight/http-spec's Postman collection transformer, with the parts
// of postman-collection 4.5 it relies on: variable substitution, item groups, inherited
// auth, URL parsing and json-schema-generator for JSON examples.

var postmanAuthTypes = map[string]bool{
	"apikey": true, "awsv4": true, "basic": true, "bearer": true, "digest": true, "edgegrid": true,
	"hawk": true, "noauth": true, "oauth1": true, "oauth2": true, "ntlm": true, "jwt": true, "asap": true, "akamai": true,
}

var postmanVarRe = regexp.MustCompile(`\{\{([^{}]+)\}\}`)

// substituteVariables is toObjectResolved: {{name}} becomes the collection variable's value.
func substituteVariables(v any, vars map[string]string) any {
	switch x := v.(type) {
	case string:
		if len(vars) == 0 {
			return x
		}
		return postmanVarRe.ReplaceAllStringFunc(x, func(m string) string {
			if val, ok := vars[m[2:len(m)-2]]; ok {
				return val
			}
			return m
		})
	case *jsonv.Object:
		for _, k := range x.Keys() {
			x.Set(k, substituteVariables(x.Value(k), vars))
		}
		return x
	case []any:
		for i := range x {
			x[i] = substituteVariables(x[i], vars)
		}
		return x
	}
	return v
}

type postmanItem struct {
	def     *jsonv.Object
	parents []*jsonv.Object // nearest first, ending with the collection
}

func forEachPostmanItem(group *jsonv.Object, parents []*jsonv.Object, fn func(postmanItem), groupFn func(*jsonv.Object, []*jsonv.Object)) {
	list, _ := group.Value("item").([]any)
	chain := append([]*jsonv.Object{group}, parents...)
	for _, e := range list {
		eo, ok := e.(*jsonv.Object)
		if !ok {
			continue
		}
		if _, isGroup := eo.Value("item").([]any); isGroup || jsonv.Truthy(eo.Value("item")) {
			forEachPostmanItem(eo, chain, fn, groupFn)
			if groupFn != nil {
				groupFn(eo, chain)
			}
			continue
		}
		fn(postmanItem{def: eo, parents: chain})
	}
}

func extractAuth(entity *jsonv.Object) *jsonv.Object {
	auth, ok := entity.Value("auth").(*jsonv.Object)
	if !ok {
		return nil
	}
	t, _ := str(auth, "type")
	if !postmanAuthTypes[t] {
		return nil
	}
	return auth
}

func (it postmanItem) request() *jsonv.Object {
	switch r := it.def.Value("request").(type) {
	case *jsonv.Object:
		return r
	case string:
		return jsonv.FromPairs(jsonv.Pair{Key: "url", Value: r})
	}
	return jsonv.NewObject()
}

func (it postmanItem) auth() *jsonv.Object {
	if a := extractAuth(it.request()); a != nil {
		return a
	}
	for _, p := range it.parents {
		if a := extractAuth(p); a != nil {
			return a
		}
	}
	return nil
}

// authParam reads auth[type] (a variable list) the way VariableList.get does.
func authParam(auth *jsonv.Object, key string) (any, bool) {
	t, _ := str(auth, "type")
	switch list := auth.Value(t).(type) {
	case []any:
		var found any
		ok := false
		for _, e := range list {
			eo, isObj := e.(*jsonv.Object)
			if !isObj {
				continue
			}
			if k, _ := str(eo, "key"); k == key {
				found, ok = eo.Value("value"), true
			}
		}
		return found, ok
	case *jsonv.Object:
		v, ok := list.Get(key)
		return v, ok
	}
	return nil, false
}

// postmanSecurity is http-spec's PostmanSecurityScheme.
type postmanSecurity struct {
	kind    string // securityScheme, headerParams, queryParams
	scheme  *SecurityScheme
	headers []*Param
	query   []*Param
}

func stringParamWithExample(name, style string, required bool, example any) *Param {
	p := &Param{Name: name, Style: style, Required: required}
	if example != nil && !jsonv.IsUndefined(example) {
		p.Examples = []*Example{{Key: "default", Value: example}}
	}
	return p
}

func transformPostmanAuth(auth *jsonv.Object, nextKey func(string) string) *postmanSecurity {
	t, _ := str(auth, "type")
	get := func(k string) any {
		v, _ := authParam(auth, k)
		return v
	}
	switch t {
	case "oauth1":
		if jsonv.Truthy(get("addParamsToHeader")) {
			or := func(v any, def string) string {
				if jsonv.Truthy(v) {
					return jsonv.ToString(v)
				}
				return def
			}
			parts := [][2]string{
				{"realm", or(get("realm"), "a_realm")}, {"oauth_consumer_key", "a_consumer_key"}, {"oauth_token", "a_token"},
				{"oauth_signature_method", or(get("signatureMethod"), "HMAC-SHA1")}, {"oauth_timestamp", or(get("timestamp"), "0")},
				{"oauth_nonce", "a"}, {"oauth_version", jsonv.ToString(orUndefinedString(get("version")))}, {"oauth_signature", "a_signature"},
			}
			s := make([]string, len(parts))
			for i, p := range parts {
				s[i] = p[0] + `="` + p[1] + `"`
			}
			return &postmanSecurity{kind: "headerParams", headers: []*Param{stringParamWithExample("Authorization", styleSimple, true, "OAuth "+strings.Join(s, ","))}}
		}
		required := !jsonv.Truthy(get("addEmptyParamsToSign"))
		withExample := func(name, key string) *Param {
			p := &Param{Name: name, Style: styleForm, Required: required}
			if v, ok := authParam(auth, key); ok {
				p.Examples = []*Example{{Key: "default", Value: v}}
			}
			return p
		}
		ts := withExample("oauth_timestamp", "timestamp")
		ts.Schema = jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "string"})
		return &postmanSecurity{kind: "queryParams", query: []*Param{
			{Name: "oauth_consumer_key", Style: styleForm, Required: required},
			{Name: "oauth_token", Style: styleForm, Required: required},
			withExample("oauth_signature_method", "signatureMethod"),
			ts,
			{Name: "oauth_nonce", Style: styleForm, Required: required},
			withExample("oauth_version", "version"),
			{Name: "oauth_signature", Style: styleForm, Required: required},
		}}
	case "oauth2":
		if get("addTokenTo") == "queryParams" {
			return &postmanSecurity{kind: "queryParams", query: []*Param{{Name: "access_token", Style: styleForm, Required: true}}}
		}
		return &postmanSecurity{kind: "securityScheme", scheme: &SecurityScheme{Key: nextKey("oauth2"), Type: "http", Scheme: "bearer"}}
	case "apikey":
		in := "header"
		if v := get("in"); jsonv.Truthy(v) {
			in = jsonv.ToString(v)
		}
		name := ""
		if v := get("key"); !jsonv.Nullish(v) {
			name = jsonv.ToString(v)
		}
		return &postmanSecurity{kind: "securityScheme", scheme: &SecurityScheme{Key: nextKey("apiKey"), Type: "apiKey", Name: name, In: in}}
	case "basic", "digest", "bearer":
		return &postmanSecurity{kind: "securityScheme", scheme: &SecurityScheme{Key: nextKey("http"), Type: "http", Scheme: t}}
	case "hawk":
		p := &Param{Name: "Authorization", Style: styleSimple, Required: true, Schema: jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "string"}, jsonv.Pair{Key: "pattern", Value: "^Hawk .+$"})}
		return &postmanSecurity{kind: "headerParams", headers: []*Param{p}}
	case "awsv4":
		return &postmanSecurity{kind: "headerParams", headers: []*Param{
			{Name: "X-Amz-Security-Token", Style: styleSimple, Required: true},
			{Name: "X-Amz-Date", Style: styleSimple, Required: true},
			{Name: "Authorization", Style: styleSimple, Required: true},
		}}
	case "edgegrid":
		return &postmanSecurity{kind: "headerParams", headers: []*Param{{Name: "Authorization", Style: styleSimple, Required: true}}}
	case "ntlm":
		p := &Param{Name: "Authorization", Style: styleSimple, Required: true, Schema: jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "string"}, jsonv.Pair{Key: "pattern", Value: "^NTLM .+$"})}
		return &postmanSecurity{kind: "headerParams", headers: []*Param{p}}
	}
	return nil
}

func orUndefinedString(v any) any {
	if v == nil {
		return jsonv.Undefined{}
	}
	return v
}

func postmanSecurityEqual(a, b *postmanSecurity) bool {
	if a.kind != b.kind {
		return false
	}
	if a.kind == "securityScheme" {
		x, y := *a.scheme, *b.scheme
		x.Key, y.Key = "", ""
		return x == y
	}
	return fmt.Sprint(paramsSignature(a.headers), paramsSignature(a.query)) == fmt.Sprint(paramsSignature(b.headers), paramsSignature(b.query))
}

func paramsSignature(ps []*Param) string {
	var b strings.Builder
	for _, p := range ps {
		fmt.Fprintf(&b, "%s|%s|%v|", p.Name, p.Style, p.Required)
		for _, e := range p.Examples {
			s, _ := jsonv.Stringify(e.Value)
			b.WriteString(e.Key + "=" + s)
		}
		if p.Schema != nil {
			s, _ := jsonv.Stringify(p.Schema)
			b.WriteString(s)
		}
		b.WriteString(";")
	}
	return b.String()
}

// postmanURL is the part of postman-collection's Url the transformer reads.
type postmanURL struct {
	protocol, port, hash string
	hasProtocol, hasPort bool
	auth                 []string
	host                 []string
	path                 []string
	hasPath              bool
	query                [][2]any // key, value (value nil when absent)
}

func parsePostmanURL(v any) *postmanURL {
	u := &postmanURL{}
	switch x := v.(type) {
	case string:
		return parsePostmanURLString(x)
	case *jsonv.Object:
		if raw, ok := str(x, "raw"); ok && !x.Has("path") && !x.Has("host") {
			return parsePostmanURLString(raw)
		}
		if p, ok := str(x, "protocol"); ok {
			u.protocol, u.hasProtocol = p, true
		}
		switch h := x.Value("host").(type) {
		case string:
			u.host = splitHost(h)
		case []any:
			for _, e := range h {
				u.host = append(u.host, jsonv.ToString(e))
			}
		}
		if p, ok := x.Get("port"); ok && !jsonv.Nullish(p) {
			u.port, u.hasPort = jsonv.ToString(p), true
		}
		switch p := x.Value("path").(type) {
		case string:
			u.hasPath = p != ""
			p = regexp.MustCompile(`^/((.+))$`).ReplaceAllString(p, "$1")
			if p == "/" {
				u.path = []string{""}
			} else if p != "" {
				u.path = strings.Split(p, "/")
			}
		case []any:
			u.hasPath = true
			for _, e := range p {
				if eo, ok := e.(*jsonv.Object); ok {
					u.path = append(u.path, jsonv.ToString(eo.Value("value")))
				} else {
					u.path = append(u.path, jsonv.ToString(e))
				}
			}
		}
		switch q := x.Value("query").(type) {
		case []any:
			for _, e := range q {
				if eo, ok := e.(*jsonv.Object); ok {
					u.query = append(u.query, [2]any{eo.Value("key"), eo.Value("value")})
				}
			}
		case string:
			for _, s := range strings.Split(q, "&") {
				u.query = append(u.query, parseQueryParamSingle(s))
			}
		}
		if h, ok := str(x, "hash"); ok {
			u.hash = h
		}
	}
	return u
}

func splitHost(h string) []string {
	return strings.Split(h, ".")
}

func parseQueryParamSingle(s string) [2]any {
	k, v, ok := strings.Cut(s, "=")
	if !ok {
		return [2]any{s, nil}
	}
	return [2]any{k, v}
}

// parsePostmanURLString is postman-url-encoder's parser.
func parsePostmanURLString(s string) *postmanURL {
	u := &postmanURL{}
	s = strings.TrimLeft(s, " \t\n\r\v\f\u00a0\ufeff")
	if i := strings.IndexByte(s, '#'); i >= 0 {
		u.hash = s[i+1:]
		s = s[:i]
	}
	if i := strings.IndexByte(s, '?'); i >= 0 {
		for _, q := range strings.Split(s[i+1:], "&") {
			u.query = append(u.query, parseQueryParamSingle(q))
		}
		s = s[:i]
	}
	s = strings.ReplaceAll(s, `\`, "/")
	if i := strings.Index(s, "://"); i >= 0 {
		u.protocol, u.hasProtocol = s[:i], true
		s = s[i+3:]
		if strings.EqualFold(u.protocol, "file") {
			s = regexp.MustCompile(`^/+`).ReplaceAllString(s, "/")
		} else {
			s = strings.TrimLeft(s, "/")
		}
	}
	if i := strings.IndexByte(s, '/'); i >= 0 {
		u.path = strings.Split(s[i+1:], "/")
		u.hasPath = true
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		a := s[:i]
		if j := strings.IndexByte(a, ':'); j >= 0 {
			u.auth = []string{a[:j], a[j+1:]}
		} else {
			u.auth = []string{a}
		}
		s = s[i+1:]
	}
	if i := strings.LastIndexByte(s, ':'); i >= 0 && !strings.Contains(s[i+1:], "]") {
		u.port, u.hasPort = s[i+1:], true
		s = s[:i]
	}
	if s != "" {
		u.host = strings.Split(s, ".")
	}
	return u
}

// String is Url.toString().
func (u *postmanURL) String() string {
	var b strings.Builder
	if u.hasProtocol && u.protocol != "" {
		b.WriteString(strings.TrimSuffix(u.protocol, "://") + "://")
	}
	if len(u.auth) > 0 {
		b.WriteString(strings.Join(u.auth, ":") + "@")
	}
	if len(u.host) > 0 {
		b.WriteString(strings.Join(u.host, "."))
	}
	if u.hasPort {
		b.WriteString(":" + u.port)
	}
	if u.path != nil {
		b.WriteString("/" + strings.Join(u.path, "/"))
	}
	if len(u.query) > 0 {
		var parts []string
		for _, q := range u.query {
			k := ""
			if !jsonv.Nullish(q[0]) {
				k = jsonv.ToString(q[0])
			}
			if jsonv.Nullish(q[1]) {
				parts = append(parts, k)
			} else {
				parts = append(parts, k+"="+jsonv.ToString(q[1]))
			}
		}
		b.WriteString("?" + strings.Join(parts, "&"))
	}
	if u.hash != "" {
		b.WriteString("#" + u.hash)
	}
	return b.String()
}

func (u *postmanURL) operationPath() string {
	if u.path == nil {
		return "/"
	}
	segs := make([]string, len(u.path))
	for i, s := range u.path {
		if strings.HasPrefix(s, ":") {
			segs[i] = "{" + s[1:] + "}"
		} else {
			segs[i] = s
		}
	}
	return "/" + strings.Join(segs, "/")
}

func randomID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// postmanHeaders reads a header list (array of {key, value} or a raw header string).
func postmanHeaders(v any) [][2]any {
	var out [][2]any
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if eo, ok := e.(*jsonv.Object); ok {
				out = append(out, [2]any{eo.Value("key"), eo.Value("value")})
			}
		}
	case string:
		for _, line := range strings.Split(x, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			k, val, _ := strings.Cut(line, ":")
			out = append(out, [2]any{strings.TrimSpace(k), strings.TrimSpace(val)})
		}
	}
	return out
}

func headerGet(h [][2]any, name string) (string, bool) {
	for _, kv := range h {
		if strings.EqualFold(jsonv.ToString(kv[0]), name) {
			if jsonv.Nullish(kv[1]) {
				return "", true
			}
			return jsonv.ToString(kv[1]), true
		}
	}
	return "", false
}

func transformStringValue(p *Param, value any) {
	if jsonv.Truthy(value) {
		p.Examples = []*Example{{Key: "default", Value: value}}
		p.Schema = jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "string"})
	}
}

func postmanHeaderParam(kv [2]any) *Param {
	p := &Param{Name: strings.ToLower(jsonv.ToString(kv[0])), Style: styleSimple, Required: true}
	transformStringValue(p, kv[1])
	return p
}

func (t *transformer) postmanRawBody(raw string, mediaType string) *Content {
	if mediaType == "" {
		mediaType = "text/plain"
	}
	if typeIs(mediaType, "application/json", "application/*+json") != "" {
		if parsed, err := jsonv.Parse(raw); err == nil {
			schema := (&schemaConverter{processed: map[*jsonv.Object]*jsonv.Object{}}).convert(generateJSONSchema(parsed))
			schema.Set("$schema", "http://json-schema.org/draft-07/schema#")
			return &Content{MediaType: mediaType, Examples: []*Example{{Key: "default", Value: parsed}}, Schema: schema}
		}
	}
	return &Content{MediaType: mediaType, Examples: []*Example{{Key: "default", Value: raw}}}
}

func postmanParamsBody(list []any, mediaType string) *Content {
	props := jsonv.NewObject()
	values := jsonv.NewObject()
	for _, e := range list {
		eo, ok := e.(*jsonv.Object)
		if !ok {
			continue
		}
		name := jsonv.ToString(eo.Value("key"))
		if !jsonv.Truthy(eo.Value("key")) {
			name = randomID()
		}
		schema := jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "string"})
		switch d := eo.Value("description").(type) {
		case string:
			schema.Set("description", d)
		case *jsonv.Object:
			schema.Set("description", d.Value("content"))
		}
		props.Set(name, schema)
		values.Set(name, eo.Value("value"))
	}
	return &Content{
		MediaType: mediaType,
		Schema:    jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "object"}, jsonv.Pair{Key: "properties", Value: props}),
		Examples:  []*Example{{Key: "default", Value: values}},
	}
}

func (t *transformer) postmanOperations() ([]*Operation, error) {
	vars := map[string]string{}
	if list, ok := t.doc.Value("variable").([]any); ok {
		for _, e := range list {
			if eo, ok := e.(*jsonv.Object); ok {
				k := eo.Value("key")
				if jsonv.Truthy(k) && eo.Value("disabled") != true {
					vars[jsonv.ToString(k)] = jsonv.ToString(orEmpty(eo.Value("value")))
				}
			}
		}
	}
	substituteVariables(t.doc, vars)

	// security schemes of the whole collection
	var schemes []*postmanSecurity
	idx := 0
	next := func(typ string) string {
		k := fmt.Sprintf("%s-%d", typ, idx)
		idx++
		return k
	}
	add := func(s *postmanSecurity) {
		for _, p := range schemes {
			if postmanSecurityEqual(p, s) {
				return
			}
		}
		schemes = append(schemes, s)
	}
	forEachPostmanItem(t.doc, nil, func(it postmanItem) {
		if a := it.auth(); a != nil {
			if s := transformPostmanAuth(a, next); s != nil {
				add(s)
			}
		}
	}, nil)
	forEachPostmanItem(t.doc, nil, func(postmanItem) {}, func(g *jsonv.Object, _ []*jsonv.Object) {
		if a, ok := g.Value("auth").(*jsonv.Object); ok {
			if s := transformPostmanAuth(a, next); s != nil {
				add(s)
			}
		}
	})

	var ops []*Operation
	forEachPostmanItem(t.doc, nil, func(it postmanItem) {
		op := t.postmanItem(it, schemes)
		ops = mergeOperations(ops, op)
	}, nil)
	return ops, nil
}

func orEmpty(v any) any {
	if jsonv.Nullish(v) {
		return ""
	}
	return v
}

func (t *transformer) postmanItem(it postmanItem, schemes []*postmanSecurity) *Operation {
	req := it.request()
	method := "GET"
	if m, ok := str(req, "method"); ok && m != "" {
		method = m
	}
	u := parsePostmanURL(req.Value("url"))
	headers := postmanHeaders(req.Value("header"))
	op := &Operation{Method: strings.ToLower(method), Path: u.operationPath()}
	for _, q := range u.query {
		p := &Param{Name: "", Style: styleForm, Required: true}
		if jsonv.Truthy(q[0]) {
			p.Name = jsonv.ToString(q[0])
		}
		transformStringValue(p, q[1])
		op.Request.Query = append(op.Request.Query, p)
	}
	for _, h := range headers {
		op.Request.Headers = append(op.Request.Headers, postmanHeaderParam(h))
	}
	for _, seg := range u.path {
		if strings.HasPrefix(seg, ":") {
			op.Request.Path = append(op.Request.Path, &Param{Name: seg[1:], Style: styleSimple, Required: true})
		}
	}
	if raw, ok := req.Value("body").(string); ok {
		req.Set("body", jsonv.FromPairs(jsonv.Pair{Key: "mode", Value: "raw"}, jsonv.Pair{Key: "raw", Value: raw}))
	}
	if body, ok := req.Value("body").(*jsonv.Object); ok {
		ct, _ := headerGet(headers, "content-type")
		ct = strings.ToLower(ct)
		switch body.Value("mode") {
		case "raw":
			if raw, ok := body.Value("raw").(string); ok && raw != "" {
				op.Request.Body = &RequestBody{Contents: []*Content{t.postmanRawBody(raw, ct)}}
			}
		case "formdata":
			if list, ok := body.Value("formdata").([]any); ok {
				mt := ct
				if mt == "" {
					mt = "multipart/form-data"
				}
				op.Request.Body = &RequestBody{Contents: []*Content{postmanParamsBody(list, mt)}}
			}
		case "urlencoded":
			if list, ok := body.Value("urlencoded").([]any); ok {
				mt := ct
				if mt == "" {
					mt = "application/x-www-form-urlencoded"
				}
				op.Request.Body = &RequestBody{Contents: []*Content{postmanParamsBody(list, mt)}}
			}
		}
	}
	if auth := it.auth(); auth != nil {
		if found := transformPostmanAuth(auth, func(string) string { return "1" }); found != nil {
			for _, s := range schemes {
				if postmanSecurityEqual(s, found) {
					switch s.kind {
					case "securityScheme":
						op.Security = [][]*SecurityScheme{{s.scheme}}
					case "headerParams":
						op.Request.Headers = append(op.Request.Headers, s.headers...)
					case "queryParams":
						op.Request.Query = append(op.Request.Query, s.query...)
					}
					break
				}
			}
		}
	}
	if origin := postmanOrigin(u); origin != "" {
		op.Servers = []*Server{{URL: origin}}
	}
	responses, _ := it.def.Value("response").([]any)
	for _, r := range responses {
		ro, ok := r.(*jsonv.Object)
		if !ok {
			continue
		}
		op.Responses = mergeResponses(op.Responses, t.postmanResponse(ro))
	}
	op.root = t.root
	return op
}

func postmanOrigin(u *postmanURL) string {
	parsed, err := whatwg.ParseString(u.String(), "")
	if err != nil {
		return ""
	}
	return parsed.Origin()
}

func (t *transformer) postmanResponse(r *jsonv.Object) *Response {
	code := jsonv.ToString(r.Value("code"))
	if jsonv.IsUndefined(r.Value("code")) {
		code = "200"
	}
	res := &Response{Code: code}
	headers := postmanHeaders(r.Value("header"))
	for _, h := range headers {
		res.Headers = append(res.Headers, postmanHeaderParam(h))
	}
	if cookies, ok := r.Value("cookie").([]any); ok {
		for _, c := range cookies {
			if co, ok := c.(*jsonv.Object); ok {
				res.Headers = append(res.Headers, postmanCookie(co))
			}
		}
	}
	if mt, ok := headerGet(headers, "content-type"); ok && mt != "" {
		if body, ok := r.Value("body").(string); ok && body != "" {
			res.Contents = []*Content{t.postmanRawBody(body, mt)}
		}
	}
	return res
}

func postmanCookie(c *jsonv.Object) *Param {
	params := []string{jsonv.ToString(orEmpty(c.Value("name"))) + "=" + jsonv.ToString(orEmpty(c.Value("value")))}
	if v, ok := c.Get("maxAge"); ok && !jsonv.IsUndefined(v) {
		params = append(params, "Max-Age="+jsonv.ToString(v))
	}
	if d := c.Value("domain"); jsonv.Truthy(d) {
		params = append(params, "Domain="+jsonv.ToString(d))
	}
	if p := c.Value("path"); jsonv.Truthy(p) {
		params = append(params, "Path="+jsonv.ToString(p))
	}
	if jsonv.Truthy(c.Value("secure")) {
		params = append(params, "Secure")
	}
	if jsonv.Truthy(c.Value("httpOnly")) {
		params = append(params, "HttpOnly")
	}
	return &Param{Name: "set-cookie", Style: styleSimple, Examples: []*Example{{Key: "default", Value: strings.Join(params, "; ")}}}
}

// ---- json-schema-generator ----

func jsgType(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if !math.IsInf(x, 0) && x == math.Trunc(x) {
			return "integer"
		}
		return "number"
	case *jsonv.Object:
		return "object"
	case []any:
		return "array"
	}
	return ""
}

type jsgTree struct {
	types       []string
	children    *jsonv.Object // name → *jsgTree
	childType   string        // array of primitives: the element type
	hasChildMap bool
}

func (n *jsgTree) child(k string) *jsgTree {
	if n.children == nil {
		n.children = jsonv.NewObject()
	}
	c, ok := n.children.Value(k).(*jsgTree)
	if !ok {
		c = &jsgTree{}
		n.children.Set(k, c)
	}
	return c
}

func jsgPrimitive(tree *jsgTree, node any) {
	t := jsgType(node)
	if len(tree.types) > 0 {
		for _, x := range tree.types {
			if x == t {
				return
			}
		}
		tree.types = append(tree.types, t)
		sortStrings(tree.types)
		return
	}
	tree.types = []string{t}
}

func sortStrings(a []string) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func jsgObject(tree *jsgTree, node any) {
	if tree.types == nil {
		tree.types = []string{jsgType(node)}
	}
	if tree.children == nil && !tree.hasChildMap {
		tree.children = jsonv.NewObject()
	}
	tree.hasChildMap = true
	o, ok := node.(*jsonv.Object)
	if !ok {
		return
	}
	for _, k := range o.Keys() {
		v := o.Value(k)
		c := tree.child(k)
		switch x := v.(type) {
		case *jsonv.Object:
			jsgObject(c, v)
		case []any:
			jsgArray(c, x)
		default:
			jsgPrimitive(c, v)
		}
	}
}

func jsgArray(tree *jsgTree, node []any) {
	reduced := node
	if len(node) > 3 {
		reduced = []any{node[0], node[len(node)/2], node[len(node)-1]}
	}
	tree.types = []string{"array"}
	if tree.children == nil && tree.childType == "" {
		tree.children = jsonv.NewObject()
		tree.hasChildMap = true
	}
	for _, e := range reduced {
		switch x := e.(type) {
		case *jsonv.Object:
			jsgObject(tree, x)
		case []any:
			jsgArray(tree, x)
		default:
			tree.children = nil
			tree.hasChildMap = false
			tree.childType = jsgType(e)
		}
	}
}

func jsgTypeValue(types []string) any {
	if len(types) > 1 {
		out := make([]any, len(types))
		for i, t := range types {
			out[i] = t
		}
		return out
	}
	return types[0]
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func jsgGenerate(tree *jsgTree, schema *jsonv.Object) {
	for _, k := range tree.children.Keys() {
		c := tree.children.Value(k).(*jsgTree)
		s := jsonv.FromPairs(jsonv.Pair{Key: "type", Value: jsgTypeValue(c.types)})
		schema.Set(k, s)
		switch {
		case contains(c.types, "object"):
			props := jsonv.NewObject()
			jsgGenerate(c, props)
			s.Set("properties", props)
		case contains(c.types, "array"):
			items := jsonv.NewObject()
			s.Set("items", items)
			if c.hasChildMap {
				items.Set("type", "object")
				props := jsonv.NewObject()
				jsgGenerate(c, props)
				items.Set("properties", props)
			} else if c.childType != "" {
				items.Set("type", c.childType)
			}
		}
	}
}

// generateJSONSchema is @stoplight/json-schema-generator.
func generateJSONSchema(v any) *jsonv.Object {
	tree := &jsgTree{}
	if a, ok := v.([]any); ok {
		jsgArray(tree, a)
	} else {
		jsgObject(tree, v)
	}
	schema := jsonv.NewObject()
	if len(tree.types) > 1 {
		schema.Set("types", jsgTypeValue(tree.types))
	} else {
		schema.Set("type", tree.types[0])
	}
	switch {
	case contains(tree.types, "object"):
		props := jsonv.NewObject()
		schema.Set("properties", props)
		jsgGenerate(tree, props)
	case contains(tree.types, "array"):
		items := jsonv.NewObject()
		schema.Set("items", items)
		if tree.hasChildMap {
			items.Set("type", "object")
			props := jsonv.NewObject()
			items.Set("properties", props)
			jsgGenerate(tree, props)
		} else if tree.childType != "" {
			items.Set("type", tree.childType)
		}
	}
	return schema
}

// ---- http-spec merge ----

func mergeSchemas(a, b *jsonv.Object) *jsonv.Object {
	onlyAnyOf := func(s *jsonv.Object) ([]any, bool) {
		l, ok := s.Value("anyOf").([]any)
		return l, ok && s.Len() == 1
	}
	var list []any
	if l, ok := onlyAnyOf(a); ok {
		list = append(list, l...)
	} else {
		list = []any{a}
	}
	var add []any
	if l, ok := onlyAnyOf(b); ok {
		add = l
	} else {
		add = []any{b}
	}
	for _, s := range add {
		dup := false
		for _, x := range list {
			if jsonv.Equal(x, s) {
				dup = true
			}
		}
		if !dup {
			list = append(list, s)
		}
	}
	if len(list) == 1 {
		return list[0].(*jsonv.Object)
	}
	return jsonv.FromPairs(jsonv.Pair{Key: "anyOf", Value: list})
}

func mergeTwoSchemas(a, b *jsonv.Object) *jsonv.Object {
	switch {
	case a != nil && b != nil:
		return mergeSchemas(a, b)
	case a != nil:
		return a
	}
	return b
}

func mergeParams(p1, p2 []*Param) []*Param {
	var out []*Param
	for _, a := range p1 {
		var match *Param
		for _, b := range p2 {
			if strings.EqualFold(a.Name, b.Name) {
				match = b
				break
			}
		}
		c := *a
		if match != nil {
			c.Required = a.Required && match.Required
			c.Schema = mergeTwoSchemas(a.Schema, match.Schema)
		} else {
			c.Required = false
		}
		out = append(out, &c)
	}
	for _, b := range p2 {
		found := false
		for _, a := range p1 {
			if strings.EqualFold(a.Name, b.Name) {
				found = true
			}
		}
		if !found {
			c := *b
			c.Required = false
			out = append(out, &c)
		}
	}
	return out
}

func exampleEqual(a, b *Example) bool {
	return a.Key == b.Key && a.External == b.External && jsonv.Equal(a.Value, b.Value)
}

func mergeContents(c1, c2 []*Content) []*Content {
	out := append([]*Content(nil), c1...)
	for _, b := range c2 {
		idx := -1
		for i, a := range out {
			if strings.EqualFold(a.MediaType, b.MediaType) {
				idx = i
				break
			}
		}
		if idx < 0 {
			out = append(out, b)
			continue
		}
		a := out[idx]
		m := &Content{MediaType: a.MediaType, Schema: mergeTwoSchemas(a.Schema, b.Schema)}
		m.Examples = append(m.Examples, a.Examples...)
		for _, e := range b.Examples {
			dup := false
			for _, x := range m.Examples {
				if exampleEqual(x, e) {
					dup = true
				}
			}
			if !dup {
				m.Examples = append(m.Examples, e)
			}
		}
		m.Encodings = append(append([]*Encoding(nil), a.Encodings...), b.Encodings...)
		out[idx] = m
	}
	return out
}

func mergeResponses(list []*Response, r *Response) []*Response {
	for i, x := range list {
		if x.Code == r.Code {
			m := *x
			m.Headers = mergeParams(x.Headers, r.Headers)
			m.Contents = mergeContents(x.Contents, r.Contents)
			out := append([]*Response(nil), list...)
			out[i] = &m
			return out
		}
	}
	return append(list, r)
}

func mergeOperations(list []*Operation, op *Operation) []*Operation {
	for i, x := range list {
		if x.Path == op.Path && strings.EqualFold(x.Method, op.Method) {
			m := *x
			m.Request.Path = mergeParamLists(x.Request.Path, op.Request.Path)
			m.Request.Query = mergeParamLists(x.Request.Query, op.Request.Query)
			m.Request.Headers = mergeParamLists(x.Request.Headers, op.Request.Headers)
			switch {
			case x.Request.Body != nil && op.Request.Body != nil:
				m.Request.Body = &RequestBody{Required: x.Request.Body.Required && op.Request.Body.Required, Contents: mergeContents(x.Request.Body.Contents, op.Request.Body.Contents)}
			case op.Request.Body != nil:
				m.Request.Body = op.Request.Body
			}
			m.Responses = x.Responses
			for _, r := range op.Responses {
				m.Responses = mergeResponses(m.Responses, r)
			}
			m.Servers = append([]*Server(nil), x.Servers...)
			for _, s := range op.Servers {
				dup := false
				for _, y := range m.Servers {
					if y.URL == s.URL {
						dup = true
					}
				}
				if !dup {
					m.Servers = append(m.Servers, s)
				}
			}
			out := append([]*Operation(nil), list...)
			out[i] = &m
			return out
		}
	}
	return append(list, op)
}

func mergeParamLists(a, b []*Param) []*Param {
	switch {
	case a != nil && b != nil:
		return mergeParams(a, b)
	case a != nil:
		return a
	}
	return b
}
