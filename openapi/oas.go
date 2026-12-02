package openapi

import (
	"errors"
	"strings"

	"mock/internal/jsonv"
	"mock/internal/whatwg"
)

var defaultMethods = []string{"get", "post", "put", "delete", "options", "head", "patch", "trace"}

func isMethod(m string) bool {
	for _, d := range defaultMethods {
		if d == m {
			return true
		}
	}
	return false
}

// transformer carries what http-spec's context carries.
type transformer struct {
	doc    *jsonv.Object
	root   any
	schema *schemaConverter
}

func newTransformer(root any) (*transformer, error) {
	doc, ok := root.(*jsonv.Object)
	if !ok {
		return nil, errors.New("openapi: unsupported document format")
	}
	t := &transformer{doc: doc, root: root, schema: &schemaConverter{root: root, processed: map[*jsonv.Object]*jsonv.Object{}}}
	if d, ok := doc.Value("jsonSchemaDialect").(string); ok && doc.Has("openapi") {
		t.schema.dialect = d
	}
	return t, nil
}

// operations walks paths and the HTTP methods of each path item, in document order.
func (t *transformer) operations(transform func(path string, pathItem, op *jsonv.Object, method string) (*Operation, error)) ([]*Operation, error) {
	var out []*Operation
	for _, p := range entries(t.doc.Value("paths")) {
		item, ok := p.Value.(*jsonv.Object)
		if !ok {
			continue
		}
		for _, method := range item.Keys() {
			if !isMethod(method) {
				continue
			}
			op, ok := item.Value(method).(*jsonv.Object)
			if !ok {
				return nil, errors.New("openapi: could not find paths/" + p.Key + "/" + method + " in the provided spec")
			}
			o, err := transform(p.Key, item, op, method)
			if err != nil {
				return nil, err
			}
			o.root = t.root
			out = append(out, o)
		}
	}
	return out, nil
}

func (t *transformer) baseOperation(path, method string, op *jsonv.Object) *Operation {
	o := &Operation{Method: method, Path: path}
	if d, ok := op.Value("deprecated").(bool); ok {
		o.Deprecated = d
	}
	o.OperationID, _ = str(op, "operationId")
	return o
}

// ---- OpenAPI 3 ----

func (t *transformer) oas3Operation(path string, item, op *jsonv.Object, method string) (*Operation, error) {
	o := t.baseOperation(path, method, op)
	for _, r := range entries(op.Value("responses")) {
		if resp := t.oas3Response(r.Key, r.Value); resp != nil {
			o.Responses = append(o.Responses, resp)
		}
	}
	o.Request = t.oas3Request(item, op)
	o.Security = t.oas3Security(op.Value("security"))
	o.Servers = t.oas3Servers(item, op)
	return o, nil
}

func isResponseObject3(o *jsonv.Object) bool {
	return o.Has("description") || o.Has("headers") || o.Has("content") || o.Has("links")
}

func (t *transformer) oas3Response(code string, v any) *Response {
	ro, ok := v.(*jsonv.Object)
	if !ok || !isResponseObject3(ro) {
		return nil
	}
	if _, _, isR := isRef(ro); isR {
		return nil
	}
	r := &Response{Code: code}
	r.Description, _ = str(ro, "description")
	for _, h := range entries(ro.Value("headers")) {
		if p := t.oas3Header(h.Key, h.Value); p != nil {
			r.Headers = append(r.Headers, p)
		}
	}
	for _, c := range entries(ro.Value("content")) {
		if mc := t.oas3MediaType(c.Key, c.Value); mc != nil {
			r.Contents = append(r.Contents, mc)
		}
	}
	return r
}

func isBaseParameterObject(o *jsonv.Object) bool {
	for _, k := range []string{"description", "required", "content", "style", "examples", "example", "schema", "name"} {
		if o.Has(k) {
			return true
		}
	}
	return false
}

func (t *transformer) oas3Header(name string, v any) *Param {
	h, ok := v.(*jsonv.Object)
	if !ok {
		return nil
	}
	if _, _, isR := isRef(h); isR {
		return nil
	}
	p := &Param{Name: name, Style: styleSimple}
	if !isBaseParameterObject(h) {
		return p
	}
	if s, ok := h.Value("schema").(*jsonv.Object); ok {
		p.Schema = t.schema.translate(s)
	}
	p.AllowEmptyValue = boolPtr(h.Value("allowEmptyValue"))
	p.AllowReserved = boolPtr(h.Value("allowReserved"))
	p.Explode = boolPtr(h.Value("explode"))
	p.Required = h.Value("required") == true
	p.Deprecated = h.Value("deprecated") == true
	if content, ok := h.Value("content").(*jsonv.Object); ok && content.Len() > 0 {
		if first, ok := content.Value(content.Keys()[0]).(*jsonv.Object); ok {
			p.Examples = append(p.Examples, t.oas3Examples(first.Value("examples"))...)
			if ex, ok := first.Get("example"); ok {
				p.Examples = append(p.Examples, &Example{Key: "__default_content", Value: ex})
			}
		}
	}
	p.Examples = append(p.Examples, t.oas3Examples(h.Value("examples"))...)
	if ex, ok := h.Get("example"); ok {
		p.Examples = append(p.Examples, &Example{Key: "__default", Value: ex})
	}
	return p
}

func (t *transformer) oas3Examples(v any) []*Example {
	var out []*Example
	for _, e := range entries(v) {
		eo, ok := e.Value.(*jsonv.Object)
		if !ok {
			continue
		}
		if _, _, isR := isRef(eo); isR {
			continue
		}
		if _, ext := eo.Value("externalValue").(string); ext {
			out = append(out, &Example{Key: e.Key, Value: jsonv.Undefined{}, External: true})
		} else {
			out = append(out, &Example{Key: e.Key, Value: eo.Value("value")})
		}
	}
	return out
}

var acceptableEncodingStyles = map[string]bool{styleForm: true, styleSpaceDelimited: true, stylePipeDelimited: true, styleDeepObject: true}

func (t *transformer) oas3MediaType(mediaType string, v any) *Content {
	mo, ok := v.(*jsonv.Object)
	if !ok {
		return nil
	}
	c := &Content{MediaType: mediaType}
	if s, ok := mo.Value("schema").(*jsonv.Object); ok {
		c.Schema = t.schema.translate(s)
	}
	var def any = jsonv.Undefined{}
	if ex, ok := mo.Get("example"); ok {
		def = ex
	} else if c.Schema != nil {
		if exs, ok := c.Schema.Value("examples").([]any); ok && len(exs) > 0 {
			def = exs[0]
		}
	}
	if !jsonv.IsUndefined(def) {
		c.Examples = append(c.Examples, &Example{Key: "default", Value: def})
	}
	c.Examples = append(c.Examples, t.oas3Examples(mo.Value("examples"))...)
	for _, e := range entries(mo.Value("encoding")) {
		eo, ok := e.Value.(*jsonv.Object)
		if !ok {
			continue
		}
		style, _ := str(eo, "style")
		if !acceptableEncodingStyles[style] {
			continue
		}
		enc := &Encoding{Property: e.Key, Style: style, Explode: boolPtr(eo.Value("explode")), AllowReserved: boolPtr(eo.Value("allowReserved"))}
		enc.MediaType, _ = str(eo, "contentType")
		c.Encodings = append(c.Encodings, enc)
	}
	return c
}

var oas3ParamLocations = map[string]bool{"query": true, "header": true, "path": true, "cookie": true}
var oas2ParamLocations = map[string]bool{"query": true, "header": true, "path": true, "body": true, "formData": true}

var oas3ParamStyles = map[string]bool{styleUnspecified: true, styleSimple: true, styleMatrix: true, styleLabel: true, styleForm: true, styleSpaceDelimited: true, stylePipeDelimited: true, styleDeepObject: true}

// params is http-spec's createOasParamsIterator: operation parameters, then path item
// parameters, the first of each name+location winning.
func params(item, op *jsonv.Object, valid map[string]bool) []*jsonv.Object {
	var all []any
	if a, ok := op.Value("parameters").([]any); ok {
		all = append(all, a...)
	}
	if a, ok := item.Value("parameters").([]any); ok {
		all = append(all, a...)
	}
	seen := map[string]bool{}
	var out []*jsonv.Object
	for _, p := range all {
		po, ok := p.(*jsonv.Object)
		if !ok {
			continue
		}
		if _, _, isR := isRef(po); isR {
			continue
		}
		name, okName := str(po, "name")
		in, okIn := str(po, "in")
		if !okName || !okIn || !valid[in] {
			continue
		}
		key := name + "-" + in
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, po)
	}
	return out
}

func (t *transformer) oas3Request(item, op *jsonv.Object) Request {
	var r Request
	for _, po := range params(item, op, oas3ParamLocations) {
		p := t.oas3Param(po)
		switch in, _ := str(po, "in"); in {
		case "header":
			r.Headers = append(r.Headers, p)
		case "query":
			r.Query = append(r.Query, p)
		case "cookie":
			r.Cookie = append(r.Cookie, p)
		case "path":
			r.Path = append(r.Path, p)
		}
	}
	if body, ok := op.Value("requestBody").(*jsonv.Object); ok {
		if content, ok := body.Value("content").(*jsonv.Object); ok {
			if _, _, isR := isRef(body); !isR {
				rb := &RequestBody{Required: body.Value("required") == true}
				for _, c := range content.Entries() {
					if mc := t.oas3MediaType(c.Key, c.Value); mc != nil {
						rb.Contents = append(rb.Contents, mc)
					}
				}
				r.Body = rb
			}
		}
	}
	return r
}

func (t *transformer) oas3Param(po *jsonv.Object) *Param {
	name, _ := str(po, "name")
	in, _ := str(po, "in")
	p := &Param{Name: name}
	if style, ok := str(po, "style"); ok && oas3ParamStyles[style] {
		p.Style = style
	} else if in == "query" || in == "cookie" {
		p.Style = styleForm
	} else {
		p.Style = styleSimple
	}
	if s, ok := po.Value("schema").(*jsonv.Object); ok {
		src := s
		if ex, has := po.Get("example"); has {
			src = s.Clone()
			src.Set("example", ex)
		}
		p.Schema = t.schema.translate(src)
	}
	examples := t.oas3Examples(po.Value("examples"))
	hasDefault := false
	for _, e := range examples {
		if strings.Contains(e.Key, "default") {
			hasDefault = true
		}
	}
	if ex := po.Value("example"); !hasDefault && !jsonv.IsUndefined(ex) {
		p.Examples = append(p.Examples, &Example{Key: "default", Value: ex})
	}
	p.Examples = append(p.Examples, examples...)
	p.Deprecated = po.Value("deprecated") == true
	p.Required = po.Value("required") == true
	p.Explode = boolPtr(po.Value("explode"))
	p.AllowEmptyValue = boolPtr(po.Value("allowEmptyValue"))
	p.AllowReserved = boolPtr(po.Value("allowReserved"))
	return p
}

func (t *transformer) oas3Servers(item, op *jsonv.Object) []*Server {
	var list []any
	if a, ok := op.Value("servers").([]any); ok {
		list = a
	} else if a, ok := item.Value("servers").([]any); ok {
		list = a
	} else if a, ok := t.doc.Value("servers").([]any); ok {
		list = a
	}
	var out []*Server
	for _, s := range list {
		so, ok := s.(*jsonv.Object)
		if !ok {
			continue
		}
		u, ok := str(so, "url")
		if !ok {
			continue
		}
		srv := &Server{URL: u}
		for _, v := range entries(so.Value("variables")) {
			vo, ok := v.Value.(*jsonv.Object)
			if !ok {
				continue
			}
			def := vo.Value("default")
			switch def.(type) {
			case string, bool, float64:
			default:
				continue
			}
			sv := &ServerVariable{Default: jsonv.ToString(def)}
			if enum, ok := vo.Value("enum").([]any); ok {
				sv.Enum = make([]string, len(enum))
				for i, e := range enum {
					sv.Enum[i] = jsonv.ToString(e)
				}
			}
			if srv.Variables == nil {
				srv.Variables = map[string]*ServerVariable{}
			}
			srv.Variables[v.Key] = sv
		}
		out = append(out, srv)
	}
	return out
}

func (t *transformer) oas3Security(opSecurity any) [][]*SecurityScheme {
	defs, ok := obj(t.doc.Value("components")).Value("securitySchemes").(*jsonv.Object)
	if !ok {
		return nil
	}
	reqs, ok := opSecurity.([]any)
	if !ok {
		reqs, _ = t.doc.Value("security").([]any)
	}
	out := make([][]*SecurityScheme, 0, len(reqs))
	for _, req := range reqs {
		var schemes []*SecurityScheme
		for _, e := range entries(req) {
			def, ok := defs.Value(e.Key).(*jsonv.Object)
			if !ok {
				continue
			}
			typ, ok := str(def, "type")
			if !ok {
				continue
			}
			s := &SecurityScheme{Key: e.Key, Type: typ}
			switch typ {
			case "apiKey":
				s.Name, _ = str(def, "name")
				s.In, _ = str(def, "in")
			case "http":
				scheme, _ := str(def, "scheme")
				s.Scheme = strings.ToLower(scheme)
			case "oauth2", "openIdConnect", "mutualTLS":
			default:
				continue
			}
			schemes = append(schemes, s)
		}
		out = append(out, schemes)
	}
	return out
}

// ---- OpenAPI 2 ----

func (t *transformer) oas2Operation(path string, item, op *jsonv.Object, method string) (*Operation, error) {
	o := t.baseOperation(path, method, op)
	produces := t.producesOrConsumes("produces", op)
	for _, r := range entries(op.Value("responses")) {
		if resp := t.oas2Response(produces, r.Key, r.Value); resp != nil {
			o.Responses = append(o.Responses, resp)
		}
	}
	o.Servers = t.oas2Servers(op)
	o.Request = t.oas2Request(item, op)
	o.Security = t.oas2Security(op.Value("security"))
	return o, nil
}

func (t *transformer) producesOrConsumes(which string, op *jsonv.Object) []string {
	v := op.Value(which)
	if !jsonv.Truthy(v) {
		v = t.doc.Value(which)
	}
	a, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	var flat func(a []any)
	flat = func(a []any) {
		for _, e := range a {
			switch x := e.(type) {
			case string:
				out = append(out, x)
			case []any:
				flat(x)
			}
		}
	}
	flat(a)
	return out
}

func isResponseObject2(o *jsonv.Object) bool {
	return o.Has("description") || o.Has("schema") || o.Has("headers") || o.Has("examples")
}

// examplesFromSchema is getExamplesFromSchema: x-examples plus "default" from example.
func examplesFromSchema(v any) *jsonv.Object {
	out := jsonv.NewObject()
	s, ok := v.(*jsonv.Object)
	if !ok {
		return out
	}
	if xe, ok := s.Value("x-examples").(*jsonv.Object); ok {
		out.Assign(xe)
	}
	if ex, ok := s.Get("example"); ok {
		out.Set("default", ex)
	}
	return out
}

func (t *transformer) oas2Response(produces []string, code string, v any) *Response {
	ro, ok := v.(*jsonv.Object)
	if !ok || !isResponseObject2(ro) {
		return nil
	}
	if _, _, isR := isRef(ro); isR {
		return nil
	}
	r := &Response{Code: code}
	r.Description, _ = str(ro, "description")
	for _, h := range entries(ro.Value("headers")) {
		ho, ok := h.Value.(*jsonv.Object)
		if !ok {
			continue
		}
		if _, _, isR := isRef(ho); isR {
			continue
		}
		// {name, in: 'header', ...value}: the value's keys win.
		param := jsonv.FromPairs(jsonv.Pair{Key: "name", Value: h.Key}, jsonv.Pair{Key: "in", Value: "header"}).Assign(ho)
		if name, ok := str(param, "name"); !ok || param.Value("in") != "header" {
			continue
		} else {
			r.Headers = append(r.Headers, t.oas2SimpleParam(name, param))
		}
	}
	var examplesSrc any = ro.Value("examples")
	if !jsonv.Truthy(examplesSrc) {
		examplesSrc = examplesFromSchema(ro.Value("schema"))
	}
	var examples []*Example
	for _, e := range entries(examplesSrc) {
		examples = append(examples, &Example{Key: e.Key, Value: e.Value})
	}
	schemaObj, hasSchema := ro.Value("schema").(*jsonv.Object)
	for _, mt := range produces {
		c := &Content{MediaType: mt}
		for _, e := range examples {
			if e.Key == mt {
				c.Examples = append(c.Examples, e)
			}
		}
		if hasSchema {
			c.Schema = t.schema.translate(schemaObj)
		}
		if c.Schema != nil || len(c.Examples) > 0 {
			r.Contents = append(r.Contents, c)
		}
	}
	var foreign []*Example
	for _, e := range examples {
		found := false
		for _, mt := range produces {
			if mt == e.Key {
				found = true
			}
		}
		if !found {
			foreign = append(foreign, e)
		}
	}
	if len(foreign) > 0 {
		if len(r.Contents) == 0 {
			r.Contents = append(r.Contents, &Content{MediaType: "", Schema: jsonv.NewObject()})
		}
		r.Contents[0].Examples = append(r.Contents[0].Examples, foreign...)
	}
	return r
}

var oas2SchemaKeys = []string{"type", "format", "default", "enum", "exclusiveMaximum", "exclusiveMinimum", "maxItems", "maxLength", "maximum", "minItems", "minimum", "minLength", "title", "items", "pattern", "uniqueItems", "multipleOf"}

// oas2ParamSchema is buildSchemaForParameter.
func (t *transformer) oas2ParamSchema(param *jsonv.Object) (*jsonv.Object, bool) {
	s := jsonv.NewObject()
	for _, k := range oas2SchemaKeys {
		if v, ok := param.Get(k); ok {
			s.Set(k, v)
		}
	}
	if v, ok := param.Get("allowEmptyValue"); ok && v == false {
		s.Set("minLength", 1.0)
	}
	if s.Len() == 0 {
		return nil, param.Value("x-deprecated") == true
	}
	return t.schema.translate(s), param.Value("x-deprecated") == true
}

func (t *transformer) oas2SimpleParam(name string, param *jsonv.Object) *Param {
	p := &Param{Name: name, Style: styleSimple}
	p.Schema, p.Deprecated = t.oas2ParamSchema(param)
	p.Required = param.Value("required") == true
	return p
}

var formDataConsumes = map[string]bool{"application/x-www-form-urlencoded": true, "multipart/form-data": true}

func (t *transformer) oas2Request(item, op *jsonv.Object) Request {
	consumes := t.producesOrConsumes("consumes", op)
	var r Request
	var body *RequestBody
	var formData []*jsonv.Object
	for _, po := range params(item, op, oas2ParamLocations) {
		name, _ := str(po, "name")
		switch in, _ := str(po, "in"); in {
		case "query":
			p := &Param{Name: name, Style: styleUnspecified}
			if po.Value("type") == "array" {
				switch po.Value("collectionFormat") {
				case "ssv":
					p.Style = styleSpaceDelimited
				case "tsv":
					p.Style = styleTabDelimited
				case "pipes":
					p.Style = stylePipeDelimited
				case "multi":
					p.Style = styleForm
					tr := true
					p.Explode = &tr
				default:
					p.Style = styleCommaDelimited
				}
			}
			p.Schema, p.Deprecated = t.oas2ParamSchema(po)
			p.AllowEmptyValue = boolPtr(po.Value("allowEmptyValue"))
			p.Required = po.Value("required") == true
			r.Query = append(r.Query, p)
		case "path":
			r.Path = append(r.Path, t.oas2SimpleParam(name, po))
		case "header":
			r.Headers = append(r.Headers, t.oas2SimpleParam(name, po))
		case "body":
			body = t.oas2Body(po, consumes)
		case "formData":
			formData = append(formData, po)
		}
	}
	if body != nil {
		r.Body = body
	} else if len(formData) > 0 {
		r.Body = t.oas2FormData(formData, consumes)
	}
	return r
}

func (t *transformer) oas2Body(param *jsonv.Object, consumes []string) *RequestBody {
	var src any = param.Value("x-examples")
	if !jsonv.Truthy(src) {
		src = examplesFromSchema(param.Value("schema"))
	}
	var examples []*Example
	for _, e := range entries(src) {
		examples = append(examples, &Example{Key: e.Key, Value: e.Value})
	}
	rb := &RequestBody{Required: param.Value("required") == true}
	for _, mt := range consumes {
		if formDataConsumes[mt] {
			continue
		}
		c := &Content{MediaType: mt, Examples: examples}
		if s, ok := param.Value("schema").(*jsonv.Object); ok {
			c.Schema = t.schema.translate(s)
		}
		rb.Contents = append(rb.Contents, c)
	}
	return rb
}

func (t *transformer) oas2FormData(params []*jsonv.Object, consumes []string) *RequestBody {
	rb := &RequestBody{}
	for _, mt := range consumes {
		if !formDataConsumes[mt] {
			continue
		}
		c := &Content{MediaType: mt}
		// A fresh object per content: translateSchemaObject of a new literal.
		c.Schema = t.schema.translate(jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "object"}, jsonv.Pair{Key: "properties", Value: jsonv.NewObject()}))
		rb.Contents = append(rb.Contents, c)
	}
	for _, param := range params {
		name, _ := str(param, "name")
		ps, _ := t.oas2ParamSchema(param)
		var schema *jsonv.Object
		if ps != nil {
			schema = ps
		} else {
			schema = jsonv.NewObject()
		}
		schema.Delete("$schema")
		schema.Delete("x-stoplight")
		desc, _ := str(param, "description")
		for _, c := range rb.Contents {
			if desc != "" {
				schema.Set("description", desc)
			}
			c.Schema.Value("properties").(*jsonv.Object).Set(name, schema)
			if param.Value("required") == true {
				req, _ := c.Schema.Value("required").([]any)
				c.Schema.Set("required", append(req, name))
			}
			var enc *Encoding
			f := false
			tr := true
			switch param.Value("collectionFormat") {
			case "csv":
				enc = &Encoding{Property: name, Style: styleCommaDelimited, Explode: &f}
			case "pipes":
				enc = &Encoding{Property: name, Style: stylePipeDelimited, Explode: &f}
			case "multi":
				enc = &Encoding{Property: name, Style: styleForm, Explode: &tr}
			case "ssv":
				enc = &Encoding{Property: name, Style: styleSpaceDelimited, Explode: &f}
			}
			if enc != nil {
				c.Encodings = append(c.Encodings, enc)
			}
		}
	}
	return rb
}

func (t *transformer) oas2Servers(op *jsonv.Object) []*Server {
	schemes, ok := op.Value("schemes").([]any)
	if !ok {
		schemes, ok = t.doc.Value("schemes").([]any)
		if !ok {
			return nil
		}
	}
	host, _ := str(t.doc, "host")
	if host == "" {
		return nil
	}
	basePath, _ := str(t.doc, "basePath")
	var out []*Server
	for _, s := range schemes {
		scheme, ok := s.(string)
		if !ok || (scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss") {
			continue
		}
		u, err := whatwg.ParseString(scheme+"://"+host, "")
		if err != nil {
			continue
		}
		href := u.Href()
		if basePath != "" {
			p := basePath
			if !strings.HasPrefix(p, "/") {
				p = "/" + p
			}
			if pu, err := whatwg.ParseString(strings.TrimSuffix(href, "/")+p, ""); err == nil {
				href = pu.Href()
			}
		}
		out = append(out, &Server{URL: strings.TrimSuffix(href, "/")})
	}
	return out
}

func (t *transformer) oas2Security(opSecurity any) [][]*SecurityScheme {
	defs, ok := t.doc.Value("securityDefinitions").(*jsonv.Object)
	if !ok || defs.Len() == 0 {
		return nil
	}
	security := opSecurity
	if !jsonv.Truthy(security) {
		security = t.doc.Value("security")
	}
	reqs, ok := security.([]any)
	if !ok {
		return nil
	}
	var out [][]*SecurityScheme
	optional := false
	for _, req := range reqs {
		ro, ok := req.(*jsonv.Object)
		if !ok || ro.Len() == 0 {
			if len(reqs) > 1 && (!ok || ro.Len() == 0) {
				optional = true
			}
			continue
		}
		var schemes []*SecurityScheme
		for _, key := range ro.Keys() {
			def, ok := defs.Value(key).(*jsonv.Object)
			if !ok {
				continue
			}
			typ, ok := str(def, "type")
			if !ok {
				continue
			}
			s := &SecurityScheme{Key: key}
			switch typ {
			case "basic":
				s.Type, s.Scheme = "http", "basic"
			case "apiKey":
				in, _ := str(def, "in")
				if in != "query" && in != "header" {
					continue
				}
				s.Type, s.In = "apiKey", in
				s.Name, _ = str(def, "name")
			case "oauth2":
				switch def.Value("flow") {
				case "implicit", "password", "application", "accessCode":
				default:
					continue
				}
				s.Type = "oauth2"
			default:
				continue
			}
			schemes = append(schemes, s)
		}
		// getSecurity drops requirements that resolve to nothing before translation.
		if len(schemes) == 0 && !hasSchemeType(ro, defs) {
			continue
		}
		out = append(out, schemes)
	}
	if optional {
		out = append(out, []*SecurityScheme{})
	}
	return out
}

func hasSchemeType(req, defs *jsonv.Object) bool {
	for _, key := range req.Keys() {
		if def, ok := defs.Value(key).(*jsonv.Object); ok {
			if _, ok := str(def, "type"); ok {
				return true
			}
		}
	}
	return false
}
