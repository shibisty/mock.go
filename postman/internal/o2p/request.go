package o2p

import (
	"regexp"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// The request and response generation of libV2/CollectionGeneration/schemaUtils.js.

const (
	urlencoded     = "application/x-www-form-urlencoded"
	appJSON        = "application/json"
	appJS          = "application/javascript"
	textXML        = "text/xml"
	appXML         = "application/xml"
	textPlain      = "text/plain"
	textHTML       = "text/html"
	formData       = "multipart/form-data"
	headerJSON     = "json"
	headerXML      = "xml"
	headerInvalid  = "invalid"
	schemaSizeOpt  = 50 * 1024
	maxBodyLength  = 100 * 1024 * 1024
	compactBodyLen = 8 * 1024 * 1024
	errBodyTooBig  = "<Error: The generated body was too large to be included in the collection>"
)

var implicitHeaders = []string{"content-type", "accept", "authorization"}

// prop is v.k where JavaScript would throw for null and undefined.
func prop(v any, k string) any {
	if jsrt.IsNil(v) {
		jsrt.Throw("TypeError", "Cannot read properties of "+jsrt.ToString(v)+" (reading '"+k+"')")
	}
	return jsrt.Prop(v, k)
}

// fakeSchema is fakeSchema(context, schema, shouldGenerateFromExample).
func (ctx *context) fakeSchema(schema any, fromExample bool) any {
	if jsrt.TypeOf(schema) != "object" {
		return nil // hash(false) throws: the error is logged and null returned
	}
	key, ok := jsonv.Stringify(schema)
	if !ok {
		return nil
	}
	restrict := jsrt.UTF16Len(key) > schemaSizeOpt
	if cached, ok := ctx.fakerCache[key]; ok && jsrt.Truthy(cached) {
		return cached
	}
	f := ctx.faker
	f.UseExamplesValue = fromExample
	if restrict {
		f.DefaultMinItems, f.DefaultMaxItems = 1, 1
	} else {
		f.DefaultMinItems, f.DefaultMaxItems = 2, 2
	}
	f.ReuseIdenticalSubSchemas = restrict
	value, err := f.Generate(schema)
	f.DefaultMinItems, f.DefaultMaxItems, f.ReuseIdenticalSubSchemas = 2, 2, false
	if err != nil {
		return nil
	}
	ctx.fakerCache[key] = value
	return value
}

func hasDefined(v any, k string) bool { return !jsrt.IsUndef(jsrt.Prop(v, k)) }

// resolveValueOfParameter is resolveValueOfParameter(context, param, options).
func (ctx *context) resolveValueOfParameter(param any, xml, isResponse bool, exampleKey *string) any {
	if !jsrt.Truthy(param) || !jsrt.HasOwn(param, "schema") {
		return ""
	}
	paramSchema := jsrt.Prop(param, "schema")
	resolved := ctx.resolveSchema(paramSchema, isResponse)
	fromExample := ctx.opts.ParametersResolution == "example"
	hasExample := hasDefined(param, "example") || !jsrt.IsUndef(prop(paramSchema, "example")) ||
		hasDefined(param, "examples") || !jsrt.IsUndef(prop(paramSchema, "examples"))
	if fromExample && hasExample {
		examples := jsrt.Prop(param, "examples")
		if exampleKey != nil && jsrt.IsObject(examples) {
			for _, k := range jsrt.Keys(examples) {
				if jsrt.ToLower(k) == jsrt.ToLower(*exampleKey) {
					o := jsonv.NewObject()
					o.Set(k, jsrt.Prop(examples, k))
					return ctx.getExampleData(o)
				}
			}
		}
		if hasDefined(param, "example") {
			return jsrt.Prop(param, "example")
		}
		if ex := jsrt.Prop(paramSchema, "example"); !jsrt.IsUndef(ex) {
			if jsrt.Has(ex, "value") {
				return jsrt.Prop(ex, "value")
			}
			return ex
		}
		e := jsrt.Prop(param, "examples")
		if !jsrt.Truthy(e) {
			e = jsrt.Prop(paramSchema, "examples")
		}
		return ctx.getExampleData(e)
	}
	if props := jsrt.Prop(resolved, "properties"); jsrt.Truthy(props) {
		for _, k := range jsrt.Keys(props) {
			p := prop(props, k)
			if f := prop(p, "format"); f == "byte" || f == "decimal" {
				if o, ok := p.(*jsonv.Object); ok {
					o.Delete("format")
				}
			}
		}
	}
	var out any
	err := jsrt.Catch(func() {
		if xml {
			out = xmlFaker("", resolved, ctx.opts.IndentCharacter, ctx.opts.ParametersResolution)
			return
		}
		out = ctx.fakeSchema(resolved, fromExample)
	})
	if err != nil {
		return ""
	}
	return out
}

// ---- URLs ----

var pathVarsInURLRe = regexp.MustCompile(`/\{\{[^/{}]+\}\}`)

// sanitizeUrl is sanitizeUrl(url).
func sanitizeUrl(url any) string {
	if _, ok := url.(string); !ok {
		return ""
	}
	s := fixPathVariablesInUrl(url)
	var matches []string
	for _, loc := range pathVarsInURLRe.FindAllStringIndex(s, -1) {
		if loc[1] == len(s) || s[loc[1]] == '/' {
			matches = append(matches, s[loc[0]:loc[1]])
		}
	}
	for _, m := range matches {
		replaceWith := strings.ReplaceAll(strings.ReplaceAll(m, "{{", ":"), "}}", "")
		s = replaceFirst(s, m, replaceWith)
	}
	return s
}

// replaceFirst is String.prototype.replace(string, string), with the replacement's $
// patterns.
func replaceFirst(s, pattern, replacement string) string {
	i := strings.Index(s, pattern)
	if i < 0 {
		return s
	}
	var b strings.Builder
	for j := 0; j < len(replacement); j++ {
		c := replacement[j]
		if c == '$' && j+1 < len(replacement) {
			switch replacement[j+1] {
			case '$':
				b.WriteByte('$')
				j++
				continue
			case '&':
				b.WriteString(pattern)
				j++
				continue
			case '`':
				b.WriteString(s[:i])
				j++
				continue
			case '\'':
				b.WriteString(s[i+len(pattern):])
				j++
				continue
			}
		}
		b.WriteByte(c)
	}
	return s[:i] + b.String() + s[i+len(pattern):]
}

var collectionVarRe = regexp.MustCompile(`\{\{[^/{}]+\}\}`)

func filterCollectionAndPathVariables(url string, pathVariables []any) (collectionVars []any, pathVars []any) {
	names := map[string]bool{}
	for _, v := range collectionVarRe.FindAllString(url, -1) {
		names[strings.ReplaceAll(strings.ReplaceAll(v, "{{", ""), "}}", "")] = true
	}
	collectionVars, pathVars = []any{}, []any{}
	for _, pv := range pathVariables {
		k := jsrt.Prop(pv, "key")
		if s, ok := k.(string); ok && names[s] {
			o := jsonv.NewObject()
			if jsrt.HasOwn(pv, "key") {
				o.Set("key", k)
			}
			if jsrt.HasOwn(pv, "value") {
				o.Set("value", jsrt.Prop(pv, "value"))
			}
			collectionVars = append(collectionVars, o)
		} else {
			pathVars = append(pathVars, pv)
		}
	}
	return
}

type baseURLData struct {
	collectionVariables []any
	pathVariables       []any
	baseURL             string
}

func (ctx *context) resolveBaseURL(operation, pathItem any) baseURLData {
	servers := jsrt.Prop(operation, "servers")
	if jsrt.IsEmpty(servers) {
		servers = jsrt.Prop(pathItem, "servers")
	}
	server := jsrt.Prop(servers, "0")
	d := baseURLData{baseURL: "{{baseUrl}}", collectionVariables: []any{}, pathVariables: []any{}}
	if !jsrt.Truthy(server) {
		return d
	}
	if reg, ok := ctx.serverRegistry[getServerKey(server)]; ok {
		d.baseURL = "{{" + reg.key + "}}"
		for _, v := range reg.variables {
			d.collectionVariables = append(d.collectionVariables, jsrt.Clone(v))
		}
		return d
	}
	d.baseURL = trailingSlashes.ReplaceAllString(sanitizeUrl(jsrt.Prop(server, "url")), "")
	var serverVars []any
	vars := jsrt.Prop(server, "variables")
	for _, k := range jsrt.Keys(vars) {
		def := jsrt.Prop(jsrt.Prop(vars, k), "default")
		if !jsrt.Truthy(def) {
			def = ""
		}
		serverVars = append(serverVars, kv(k, def))
	}
	d.collectionVariables, d.pathVariables = filterCollectionAndPathVariables(d.baseURL, serverVars)
	return d
}

// ---- parameters ----

type serialisation struct {
	style, startValue, propSeparator, keyValueSeparator string
	explode, isExplodable                               bool
}

func (ctx *context) paramSerialisationInfo(param any, isResponse bool) serialisation {
	var s serialisation
	if !jsrt.IsObject(param) {
		return s
	}
	name := jsrt.ToString(jsrt.Prop(param, "name"))
	if jsrt.IsUndef(jsrt.Prop(param, "name")) {
		name = "undefined"
	}
	paramSchema := ctx.resolveSchema(jsrt.Prop(param, "schema"), isResponse)
	s.isExplodable = jsrt.Prop(paramSchema, "type") == "object"
	style := jsrt.Prop(param, "style")
	switch jsrt.Prop(param, "in") {
	case "path":
		s.style = "simple"
		if style == "matrix" || style == "label" || style == "simple" {
			s.style = style.(string)
		}
	case "query":
		s.style = "form"
		if style == "form" || style == "spaceDelimited" || style == "pipeDelimited" || style == "deepObject" {
			s.style = style.(string)
		}
	default:
		s.style = "simple"
	}
	if b, ok := jsrt.Prop(param, "explode").(bool); ok {
		s.explode = b
	} else {
		s.explode = s.style == "form" || s.style == "deepObject"
	}
	switch s.style {
	case "matrix":
		s.isExplodable = jsrt.Prop(paramSchema, "type") == "object" || s.explode
		s.startValue = ";"
		if !(jsrt.Prop(paramSchema, "type") == "object" && s.explode) {
			s.startValue += name + "="
		}
		s.propSeparator, s.keyValueSeparator = ",", ","
		if s.explode {
			s.propSeparator, s.keyValueSeparator = ";", "="
		}
	case "label":
		s.startValue = "."
		s.propSeparator = "."
		s.keyValueSeparator = "."
		if s.explode {
			s.keyValueSeparator = "="
		}
	case "form":
		s.propSeparator, s.keyValueSeparator = ",", ","
	case "simple":
		s.propSeparator = ","
		s.keyValueSeparator = ","
		if s.explode {
			s.keyValueSeparator = "="
		}
	case "spaceDelimited":
		s.explode = false
		s.propSeparator, s.keyValueSeparator = "%20", "%20"
	case "pipeDelimited":
		s.explode = false
		s.propSeparator, s.keyValueSeparator = "|", "|"
	case "deepObject":
		s.explode = true
	}
	return s
}

func (ctx *context) parameterDescription(param any) any {
	if !jsrt.IsObject(param) {
		return ""
	}
	prefix := ""
	if jsrt.Truthy(jsrt.Prop(param, "required")) {
		prefix = "(Required) "
	}
	var desc any = jsrt.Prop(param, "description")
	if !jsrt.Truthy(desc) {
		desc = ""
	}
	enumDesc := ""
	if s := jsrt.Prop(param, "schema"); jsrt.Truthy(s) {
		if e := jsrt.Prop(s, "enum"); jsrt.Truthy(e) {
			enumDesc = " (This can only be one of " + jsrt.ToString(e) + ")"
		}
	}
	return prefix + jsrt.ToString(desc) + enumDesc
}

func extractDeepObjectParams(deep any, key string) []*jsonv.Object {
	var out []*jsonv.Object
	for _, k := range jsrt.Keys(deep) {
		v := jsrt.Prop(deep, k)
		if jsrt.Truthy(v) && jsrt.TypeOf(v) == "object" {
			out = append(out, extractDeepObjectParams(v, key+"["+k+"]")...)
		} else {
			out = append(out, kv(key+"["+k+"]", v))
		}
	}
	return out
}

func pmParam(key, value, description any, disabled bool) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("key", key)
	o.Set("value", value)
	o.Set("description", description)
	o.Set("disabled", disabled)
	return o
}

// serialiseParams is serialiseParamsBasedOnStyle(context, param, paramValue, options).
func (ctx *context) serialiseParams(param any, value any, isResponse bool) []any {
	s := ctx.paramSerialisationInfo(param, isResponse)
	description := ctx.parameterDescription(param)
	name := jsrt.Prop(param, "name")
	disabled := !ctx.opts.EnableOptionalParameters && jsrt.Prop(param, "required") != true
	var out []any
	switch s.style {
	case "form":
		if s.explode && jsrt.IsObject(value) {
			_, isArr := value.([]any)
			for _, k := range jsrt.Keys(value) {
				v := jsrt.Prop(value, k)
				var key any = k
				if isArr {
					key = name
				}
				val := ""
				if !jsrt.IsUndef(v) {
					val = jsrt.LodashToString(v)
				}
				out = append(out, pmParam(key, val, description, disabled))
			}
			if out == nil {
				out = []any{}
			}
			return out
		}
	case "deepObject":
		if _, isArr := value.([]any); !isArr && jsrt.IsObject(value) {
			for _, p := range extractDeepObjectParams(value, jsrt.ToString(name)) {
				v := jsrt.LodashToString(p.Value("value"))
				out = append(out, pmParam(p.Value("key"), v, description, disabled))
			}
			if out == nil {
				out = []any{}
			}
			return out
		} else if isArr {
			o := jsonv.NewObject()
			o.Set("key", name)
			o.Set("value", "<Error: Not supported in OAS>")
			o.Set("disabled", disabled)
			return []any{o}
		}
	}
	serialised := ""
	if jsrt.IsObject(value) {
		for _, k := range jsrt.Keys(value) {
			v := jsrt.Prop(value, k)
			if serialised != "" {
				serialised += s.propSeparator
			}
			if s.isExplodable {
				serialised += k + s.keyValueSeparator
			}
			if !jsrt.IsUndef(v) {
				serialised += jsrt.LodashToString(v)
			}
		}
	} else if !jsrt.IsNil(value) {
		serialised += jsrt.ToString(value)
	}
	serialised = s.startValue + serialised
	return []any{pmParam(name, serialised, description, disabled)}
}

// resolvePathItemParams is resolvePathItemParams(context, operationParam, pathParam).
func (ctx *context) resolvePathItemParams(operationParam, pathParam any) []any {
	op, ok := operationParam.([]any)
	if !ok {
		op = []any{}
	}
	pp, ok := pathParam.([]any)
	if !ok {
		pp = []any{}
	}
	for i, p := range pp {
		if jsrt.Has(p, "$ref") {
			pp[i] = ctx.resolveSchema(p, false)
		}
	}
	for i, p := range op {
		if jsrt.Has(p, "$ref") {
			op[i] = ctx.resolveSchema(p, false)
		}
	}
	if len(pp) == 0 {
		return op
	}
	if len(op) == 0 {
		return pp
	}
	req := append([]any{}, op...)
	for _, p := range pp {
		dup := -1
		for i, e := range op {
			en, pn := prop(e, "name"), prop(p, "name")
			ei, pi := prop(e, "in"), prop(p, "in")
			if jsrt.StrictEqual(en, pn) && jsrt.StrictEqual(ei, pi) && jsrt.Truthy(en) && jsrt.Truthy(pn) && jsrt.Truthy(ei) && jsrt.Truthy(pi) {
				dup = i
				break
			}
		}
		if dup == -1 {
			req = append(req, p)
			continue
		}
		opParam := req[dup]
		if !jsrt.Truthy(jsrt.Get(opParam, "description")) && jsrt.Truthy(jsrt.Get(p, "description")) {
			if o, ok := opParam.(*jsonv.Object); ok {
				o.Set("description", jsrt.Prop(p, "description"))
			}
		}
	}
	return req
}

func shouldResolveParamSchema(param any) bool {
	if !jsrt.Has(param, "schema") {
		return false
	}
	s := jsrt.Prop(param, "schema")
	return jsrt.Has(s, "$ref") || jsrt.Has(s, "anyOf") || jsrt.Has(s, "oneOf") || jsrt.Has(s, "allOf")
}

func (ctx *context) operationParams(operationItem any, method string) []any {
	return ctx.resolvePathItemParams(prop(prop(operationItem, method), "parameters"), jsrt.Prop(operationItem, "parameters"))
}

// expandQuerystringParameter is expandQuerystringParameter(context, param).
func (ctx *context) expandQuerystringParameter(param any) []any {
	if !jsrt.IsObject(param) {
		return []any{param}
	}
	if jsrt.Has(param, "$ref") {
		param = ctx.resolveSchema(param, false)
	}
	if !jsrt.IsObject(param) || jsrt.Prop(param, "in") != "querystring" {
		return []any{param}
	}
	if !isOpenAPI32(ctx.openapi) {
		return []any{}
	}
	mt := querystringMediaType(param)
	schema := jsrt.Prop(mt, "schema")
	if jsrt.IsObject(schema) && (jsrt.Has(schema, "$ref") || jsrt.Has(schema, "anyOf") || jsrt.Has(schema, "oneOf") || jsrt.Has(schema, "allOf")) {
		schema = ctx.resolveSchema(schema, false)
	}
	return expandQuerystringSchema(param, schema)
}

func (ctx *context) resolveParams(operationItem any, method, in string, exampleKey *string) []any {
	raw := ctx.operationParams(operationItem, method)
	params := raw
	if in == "query" {
		params = nil
		for _, p := range raw {
			params = append(params, ctx.expandQuerystringParameter(p)...)
		}
	}
	out := []any{}
	for _, param := range params {
		if !jsrt.IsObject(param) {
			continue
		}
		if jsrt.Has(param, "$ref") {
			param = ctx.resolveSchema(param, false)
		}
		if jsrt.Prop(param, "in") != in {
			continue
		}
		if in != "path" && !ctx.opts.IncludeDeprecated && jsrt.Truthy(jsrt.Prop(param, "deprecated")) {
			continue
		}
		if shouldResolveParamSchema(param) {
			if o, ok := param.(*jsonv.Object); ok {
				o.Set("schema", ctx.resolveSchema(o.Value("schema"), false))
			}
		}
		if in == "header" && !ctx.opts.KeepImplicitHeaders && jsrt.IncludesString(implicitHeaders, jsrt.ToLower(jsrt.Get(param, "name"))) {
			continue
		}
		value := ctx.resolveValueOfParameter(param, false, false, exampleKey)
		switch v := value.(type) {
		case float64:
			value = jsonv.NumberString(v)
		case bool:
			if v {
				value = "true"
			} else {
				value = "false"
			}
		}
		out = append(out, ctx.serialiseParams(param, value, false)...)
	}
	return out
}

func (ctx *context) resolveName(operationItem any, url string) any {
	var name any
	switch ctx.opts.RequestNameSource {
	case "fallback":
		name = prop(operationItem, "summary")
		if !jsrt.Truthy(name) {
			name = insertSpacesInName(jsrt.Prop(operationItem, "operationId"))
		}
		if !jsrt.Truthy(name) {
			name = jsrt.Prop(operationItem, "description")
		}
		if !jsrt.Truthy(name) {
			name = url
		}
	case "url":
		name = url
	default:
		name = prop(operationItem, ctx.opts.RequestNameSource)
		if !jsrt.Truthy(name) {
			name = ""
		}
	}
	if s, ok := name.(string); ok {
		return jsrt.Substring(s, 0, 255)
	}
	return name
}

var (
	camelRe   = regexp.MustCompile(`([a-z])([A-Z])`)
	acronymRe = regexp.MustCompile(`([A-Z])([A-Z][a-z])`)
	snakeRe   = regexp.MustCompile(`(_+)([a-zA-Z0-9])`)
)

func insertSpacesInName(v any) string {
	s, ok := v.(string)
	if !ok || s == "" {
		return ""
	}
	s = camelRe.ReplaceAllString(s, "$1 $2")
	s = acronymRe.ReplaceAllString(s, "$1 $2")
	return snakeRe.ReplaceAllString(s, " $2")
}

// ---- bodies ----

func parseMediaType(str string) (string, string) {
	m := mediaTypeRe.FindStringSubmatch(str)
	if m == nil {
		return "", ""
	}
	return js.ToLower(m[1]), js.ToLower(m[2])
}

var mediaTypeRe = regexp.MustCompile(`^\s*([^\s/;]+)/([^;\s]+)\s*(?:;(.*))?$`)

func headerFamily(cType string) string {
	t, sub := parseMediaType(cType)
	if t == "application" && (sub == "json" || strings.HasSuffix(sub, "+json")) {
		return headerJSON
	}
	if (t == "application" || t == "text") && (sub == "xml" || strings.HasSuffix(sub, "+xml")) {
		return headerXML
	}
	return headerInvalid
}

func (ctx *context) xmlExampleData(exampleData, schema any) any {
	with := schema
	if jsrt.TypeOf(schema) == "object" && schema != nil {
		o := jsonv.NewObject()
		if so, ok := schema.(*jsonv.Object); ok {
			o.Assign(so)
		}
		o.Set("example", exampleData)
		with = o
	}
	return xmlFaker("", with, ctx.opts.IndentCharacter, ctx.opts.ParametersResolution)
}

type bodyExample struct {
	request            any
	hasRequest         bool
	requestContentType any
	response           any
	name               any
	exampleKey         any
	hasExampleKey      bool
}

type namedExample struct {
	key          any
	value        any
	contentType  any
	responseCode any
	hasCode      bool
}

func exampleObj(key, value any) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set(jsrt.ToString(key), value)
	return o
}

func responseExampleName(re namedExample) any {
	if v := jsrt.Get(re.value, "description"); jsrt.Truthy(v) {
		return v
	}
	if v := jsrt.Get(re.value, "summary"); jsrt.Truthy(v) {
		return v
	}
	if re.key != "_default" && jsrt.Truthy(re.key) {
		return re.key
	}
	if re.hasCode && !jsrt.IsNil(re.responseCode) {
		return jsrt.ToString(re.responseCode)
	}
	return jsrt.Undefined
}

func (ctx *context) generateExamples(responseExamples, requestExamples []namedExample, responseSchema any, isXML bool, paramKeys []string) []bodyExample {
	var out []bodyExample
	requestSide := []string{}
	for _, e := range requestExamples {
		requestSide = append(requestSide, jsrt.ToLower(e.key))
	}
	for _, k := range paramKeys {
		requestSide = append(requestSide, jsrt.ToLower(k))
	}
	var matched []any
	seen := map[string]bool{}
	for _, re := range responseExamples {
		low := jsrt.ToLower(re.key)
		if seen[low] || !jsrt.IncludesString(requestSide, low) {
			continue
		}
		seen[low] = true
		matched = append(matched, re.key)
	}
	if len(matched) > 0 {
		for _, key := range matched {
			kl := jsrt.ToLower(key)
			var matchedReq []namedExample
			for _, e := range requestExamples {
				if jsrt.ToLower(e.key) == kl {
					matchedReq = append(matchedReq, e)
				}
			}
			var resp namedExample
			for _, e := range responseExamples {
				if jsrt.ToLower(e.key) == kl {
					resp = e
					break
				}
			}
			var req *namedExample
			for i := range matchedReq {
				if jsrt.StrictEqual(matchedReq[i].contentType, resp.contentType) {
					req = &matchedReq[i]
					break
				}
			}
			if req == nil && len(matchedReq) > 0 {
				req = &matchedReq[0]
			}
			if req == nil && len(requestExamples) > 0 {
				req = &requestExamples[0]
			}
			data := ctx.getExampleData(exampleObj(resp.key, resp.value))
			if isXML {
				data = ctx.xmlExampleData(data, responseSchema)
			}
			ex := bodyExample{response: data, exampleKey: resp.key, hasExampleKey: true}
			if req != nil {
				ex.request = ctx.getExampleData(exampleObj(req.key, req.value))
				ex.hasRequest = true
				ex.requestContentType = req.contentType
			} else {
				ex.requestContentType = jsrt.Undefined
			}
			ex.name = responseExampleName(resp)
			if !jsrt.Truthy(ex.name) {
				ex.name = "Example"
			}
			out = append(out, ex)
		}
		return out
	}
	if len(responseExamples) > 0 {
		first := responseExamples[0]
		data := ctx.getExampleData(exampleObj(first.key, first.value))
		if isXML {
			data = ctx.xmlExampleData(data, responseSchema)
		}
		ex := bodyExample{response: data}
		ex.name = responseExampleName(first)
		if !jsrt.Truthy(ex.name) {
			ex.name = "Example"
		}
		if len(requestExamples) > 0 {
			r := requestExamples[0]
			ex.request = ctx.getExampleData(exampleObj(r.key, r.value))
			ex.hasRequest = true
			ex.requestContentType = r.contentType
		}
		out = append(out, ex)
	}
	return out
}

// bodyResult is resolveBodyData's result: generated is nil when it returned its early
// array (an empty schema), whose generatedBody is undefined.
type bodyResult struct {
	generated []bodyExample
}

func (ctx *context) resolveBodyData(bodySchema any, bodyType string, isExampleBody bool, code any, requestExamples []namedExample, paramKeys []string) bodyResult {
	fromExample := ctx.opts.ParametersResolution == "example"
	family := headerFamily(bodyType)
	isXML := bodyType == appXML || bodyType == textXML || family == headerXML
	if jsrt.IsEmpty(bodySchema) {
		return bodyResult{}
	}
	if jsrt.Truthy(jsrt.Prop(bodySchema, "$ref")) {
		bodySchema = ctx.resolveSchema(bodySchema, isExampleBody)
	}
	var example any = jsrt.Undefined
	if ex := jsrt.Prop(bodySchema, "example"); !jsrt.IsUndef(ex) {
		if jsrt.Has(ex, "value") && len(jsrt.Keys(ex)) <= 1 {
			example = jsrt.Prop(ex, "value")
		} else {
			example = ex
		}
	} else if ex := jsrt.Get(bodySchema, "schema.example"); !jsrt.IsUndef(ex) {
		if jsrt.Has(ex, "value") && len(jsrt.Keys(ex)) <= 1 {
			example = jsrt.Prop(ex, "value")
		} else {
			example = ex
		}
	}
	examples := jsrt.Prop(bodySchema, "examples")
	if !jsrt.Truthy(examples) {
		examples = jsrt.Get(bodySchema, "schema.examples")
	}
	if s := jsrt.Prop(bodySchema, "schema"); jsrt.Truthy(s) {
		bodySchema = s
	}
	bodySchema = ctx.resolveSchema(bodySchema, isExampleBody)
	if jsrt.IsUndef(example) && !jsrt.IsUndef(jsrt.Get(bodySchema, "example")) {
		example = jsrt.Prop(bodySchema, "example")
	}
	var bodyData any = ""
	if fromExample && (!jsrt.IsUndef(example) || jsrt.Truthy(examples)) {
		data := example
		if !jsrt.Truthy(data) {
			data = ctx.getExampleData(examples)
		}
		if isXML {
			bodyData = ctx.xmlExampleData(data, bodySchema)
		} else {
			bodyData = data
		}
	} else if jsrt.Truthy(bodySchema) {
		if s := jsrt.Prop(bodySchema, "schema"); jsrt.Truthy(s) {
			bodySchema = s
		}
		if jsrt.Truthy(jsrt.Prop(bodySchema, "$ref")) {
			bodySchema = ctx.resolveSchema(bodySchema, isExampleBody)
		}
		if isXML {
			bodyData = xmlFaker("", bodySchema, ctx.opts.IndentCharacter, ctx.opts.ParametersResolution)
		} else {
			if props := jsrt.Prop(bodySchema, "properties"); jsrt.Truthy(props) {
				for _, k := range jsrt.Keys(props) {
					p := jsrt.Prop(props, k)
					if !jsrt.IsObject(p) {
						continue
					}
					if f := jsrt.Prop(p, "format"); f == "byte" || f == "decimal" {
						if o, ok := p.(*jsonv.Object); ok {
							o.Delete("format")
						}
					}
				}
			}
			bodyData = ctx.fakeSchema(bodySchema, fromExample)
		}
	}
	if isExampleBody && fromExample && (jsrt.Size(examples) > 0 || len(requestExamples) > 0) {
		responseExamples := []namedExample{{key: "_default", value: bodyData, contentType: bodyType, responseCode: code, hasCode: true}}
		if !jsrt.IsEmpty(examples) {
			responseExamples = nil
			for _, k := range jsrt.Keys(examples) {
				responseExamples = append(responseExamples, namedExample{key: k, value: jsrt.Prop(examples, k), contentType: bodyType})
			}
		}
		var matchedReq []namedExample
		for _, e := range requestExamples {
			if jsrt.StrictEqual(e.contentType, bodyType) {
				matchedReq = append(matchedReq, e)
			}
		}
		if len(matchedReq) == 0 {
			matchedReq = requestExamples
		}
		return bodyResult{generated: nonNilExamples(ctx.generateExamples(responseExamples, matchedReq, bodySchema, isXML, paramKeys))}
	}
	ex := bodyExample{}
	if isExampleBody {
		ex.response = bodyData
	} else {
		ex.request = bodyData
		ex.hasRequest = true
	}
	return bodyResult{generated: []bodyExample{ex}}
}

func nonNilExamples(e []bodyExample) []bodyExample {
	if e == nil {
		return []bodyExample{}
	}
	return e
}

func (r bodyResult) requestData() (any, bool) {
	if len(r.generated) == 0 {
		return jsrt.Undefined, false
	}
	if !r.generated[0].hasRequest {
		return jsrt.Undefined, true
	}
	return r.generated[0].request, true
}

func getTypeOfContent(v any) string {
	if _, ok := v.([]any); ok {
		return "array"
	}
	return jsrt.TypeOf(v)
}

// bodyResultObject is the {body, headers} object the request body resolvers return.
func bodyResultObject(body any, headers []any) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("body", body)
	o.Set("headers", headers)
	return o
}

func contentTypeHeader(v any) []any { return []any{kv("Content-Type", v)} }

func (ctx *context) urlencodedBody(content any) any {
	params := []any{}
	data := jsonv.NewObject()
	data.Set("mode", "urlencoded")
	data.Set("urlencoded", params)
	if jsrt.IsEmpty(content) {
		return data
	}
	if jsrt.Has(content, "schema.$ref") {
		content.(*jsonv.Object).Set("schema", ctx.resolveSchema(jsrt.Prop(content, "schema"), false))
	}
	res := ctx.resolveBodyData(jsrt.Prop(content, "schema"), "", false, nil, nil, nil)
	var bodyData any = ""
	if d, ok := res.requestData(); ok {
		bodyData = d
	}
	encoding := jsrt.Prop(content, "encoding")
	if !jsrt.Truthy(encoding) {
		encoding = jsonv.NewObject()
	}
	schema := jsrt.Prop(content, "schema")
	for _, key := range jsrt.Keys(bodyData) {
		value := jsrt.Prop(bodyData, key)
		var description, required any = jsrt.Undefined, jsrt.Undefined
		if jsrt.Truthy(schema) {
			description = jsrt.GetPath(content, "schema", "properties", key, "description")
			if jsrt.IsUndef(description) {
				description = ""
			}
			if jsrt.Has(schema, "required") {
				req, _ := jsrt.Prop(schema, "required").([]any)
				required = jsrt.IndexOf(req, key) != -1
			} else {
				required = false
			}
		}
		var param *jsonv.Object
		if p, ok := jsrt.Prop(encoding, key).(*jsonv.Object); ok && p != nil {
			param = p
		} else {
			param = jsonv.NewObject()
		}
		param.Set("name", key)
		t := jsonv.NewObject()
		t.Set("type", getTypeOfContent(value))
		param.Set("schema", t)
		param.Set("in", "query")
		param.Set("description", description)
		param.Set("required", required)
		params = append(params, ctx.serialiseParams(param, value, false)...)
	}
	data.Set("urlencoded", params)
	return bodyResultObject(data, contentTypeHeader(urlencoded))
}

func (ctx *context) formDataBody(content any) any {
	params := []any{}
	data := jsonv.NewObject()
	data.Set("mode", "formdata")
	data.Set("formdata", params)
	if jsrt.IsEmpty(content) {
		return data
	}
	res := ctx.resolveBodyData(jsrt.Prop(content, "schema"), "", false, nil, nil, nil)
	var bodyData any = ""
	if d, ok := res.requestData(); ok {
		bodyData = d
	}
	encoding := jsrt.GetOr(content, "encoding", jsonv.NewObject())
	for _, key := range jsrt.Keys(bodyData) {
		value := jsrt.Prop(bodyData, key)
		var bodySchema any
		if jsrt.Has(content, "schema.$ref") {
			bodySchema = ctx.resolveSchema(jsrt.Prop(content, "schema"), false)
		} else {
			bodySchema = jsrt.Get(content, "schema")
		}
		ps := jsrt.GetPath(bodySchema, "properties", key)
		if jsrt.IsUndef(ps) {
			ps = jsonv.NewObject()
		}
		req, _ := prop(bodySchema, "required").([]any)
		if o, ok := ps.(*jsonv.Object); ok {
			if !o.Has("required") {
				o.Set("required", jsrt.IndexOf(req, key) != -1)
			}
		}
		description := ctx.parameterDescription(ps)
		var contentType any
		if ct, ok := jsrt.GetPath(encoding, key, "contentType").(string); ok {
			contentType = ct
		}
		param := jsonv.NewObject()
		param.Set("key", key)
		if jsrt.Truthy(ps) && jsrt.Prop(ps, "type") == "string" && jsrt.Prop(ps, "format") == "binary" {
			param.Set("value", "")
			param.Set("type", "file")
		} else {
			param.Set("value", jsrt.LodashToString(value))
			param.Set("type", "text")
		}
		param.Set("description", description)
		if jsrt.Truthy(contentType) {
			param.Set("contentType", contentType)
		}
		params = append(params, param)
	}
	data.Set("formdata", params)
	return bodyResultObject(data, contentTypeHeader(formData))
}

// rawBodyType is getRawBodyType(content).
func rawBodyType(content any) string {
	for _, t := range []string{appJS, appJSON, textHTML, textPlain, appXML, textXML} {
		if jsrt.HasOwn(content, t) {
			return t
		}
	}
	for _, k := range jsrt.Keys(content) {
		if headerFamily(k) == headerJSON {
			return k
		}
	}
	keys := jsrt.Keys(content)
	if len(keys) > 0 {
		return keys[0]
	}
	return ""
}

var xmlDeclRe = regexp.MustCompile(`([<\?xml]+[\s{1,}]+[version="\d.\d"]+[\sencoding="]+.{1,15}"\?>)`)

// xmlVersionContent is getXmlVersionContent(bodyContent).
func xmlVersionContent(body any) any {
	s, ok := body.(string)
	if !ok {
		if jsrt.IsNil(body) {
			jsrt.Throw("TypeError", "Cannot read properties of undefined (reading 'match')")
		}
		return body
	}
	if !xmlDeclRe.MatchString(s) {
		return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" + s
	}
	return s
}

// serialiseGeneratedBody is serialiseGeneratedBody(context, bodyData, indentCharacter).
func serialiseGeneratedBody(data any, indent string) any {
	switch x := data.(type) {
	case string:
		if jsrt.UTF16Len(x) > maxBodyLength {
			return errBodyTooBig
		}
		return x
	case float64, bool:
		return jsrt.ToString(x)
	}
	compact, ok := jsonv.Stringify(data)
	if !ok {
		return jsrt.Undefined
	}
	if jsrt.UTF16Len(compact) > maxBodyLength {
		return errBodyTooBig
	}
	if jsrt.UTF16Len(compact) > compactBodyLen {
		return compact
	}
	indented, _ := jsonv.StringifyIndent(data, indent)
	if jsrt.UTF16Len(indented) > maxBodyLength {
		return compact
	}
	return indented
}

func (ctx *context) rawBody(content any) any {
	bodyType := rawBodyType(content)
	family := headerFamily(bodyType)
	data := jsonv.NewObject()
	co, _ := content.(*jsonv.Object)
	if ctx.concrete.isBinaryContentType(bodyType, co) {
		data.Set("mode", "file")
	} else {
		res := ctx.resolveBodyData(jsrt.Prop(content, bodyType), bodyType, false, nil, nil, nil)
		var bodyData any = jsrt.Undefined
		if d, ok := res.requestData(); ok {
			bodyData = d
		}
		if bodyType == textXML || bodyType == appXML || family == headerXML {
			bodyData = xmlVersionContent(bodyData)
		}
		data.Set("mode", "raw")
		data.Set("raw", serialiseGeneratedBody(bodyData, ctx.opts.IndentCharacter))
	}
	if family != headerInvalid {
		raw := jsonv.NewObject()
		raw.Set("headerFamily", family)
		raw.Set("language", family)
		opts := jsonv.NewObject()
		opts.Set("raw", raw)
		data.Set("options", opts)
	}
	return bodyResultObject(data, contentTypeHeader(bodyType))
}

// resolveRequestBody is resolveRequestBodyForPostmanRequest(context, operationItem): the
// JavaScript value it returns (undefined, a {body, headers} object or a body object).
func (ctx *context) resolveRequestBody(operation any) any {
	body := jsrt.Prop(operation, "requestBody")
	if !jsrt.Truthy(body) {
		return body
	}
	if jsrt.Truthy(jsrt.Prop(body, "$ref")) {
		body = ctx.resolveSchema(body, false)
	}
	content := jsrt.Prop(body, "content")
	if !jsrt.IsObject(content) {
		return bodyResultObject("", []any{})
	}
	preferred := ctx.opts.PreferredRequestBodyType
	if preferred == "" {
		preferred = "first-listed"
	}
	var enc, form, raw any = jsrt.Undefined, jsrt.Undefined, jsrt.Undefined
	for _, ct := range jsrt.Keys(content) {
		switch ct {
		case urlencoded:
			enc = ctx.urlencodedBody(jsrt.Prop(content, ct))
			if preferred == "first-listed" {
				return enc
			}
		case formData:
			form = ctx.formDataBody(jsrt.Prop(content, ct))
			if preferred == "first-listed" {
				return form
			}
		default:
			raw = ctx.rawBody(content)
			if preferred == "first-listed" {
				return raw
			}
		}
	}
	if preferred == "x-www-form-urlencoded" && jsrt.Truthy(enc) {
		return enc
	}
	if preferred == "form-data" && jsrt.Truthy(form) {
		return form
	}
	return raw
}
