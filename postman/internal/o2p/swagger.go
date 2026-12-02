package o2p

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// swaggerToOpenAPI is swagger2openapi 7.0.8's convertObj(swagger, { patch: true,
// anchors: true, warnOnly: true }) as openapi-to-postmanv2 calls it: the OpenAPI 3.0.0
// document. The Microsoft extensions (x-ms-*) are not converted.
func swaggerToOpenAPI(spec any) (result any, err *Error) {
	if e := jsrt.Catch(func() { result = s2oConvert(spec) }); e != nil {
		return nil, &Error{e.Message}
	}
	return result, nil
}

type s2o struct {
	openapi        *jsonv.Object
	refmap         *jsonv.Object
	componentNames map[string]string
}

var (
	parameterTypeProperties = []string{"format", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "minLength", "maxLength", "multipleOf", "minItems", "maxItems", "uniqueItems", "minProperties", "maxProperties", "additionalProperties", "pattern", "enum", "default"}
	s2oArrayProperties      = []string{"items", "minItems", "maxItems", "uniqueItems"}
	s2oHTTPMethods          = []string{"get", "post", "put", "delete", "patch", "head", "options", "trace"}
	sanitiseRe              = regexp.MustCompile(`[^A-Za-z0-9_\-.]+|\s+`)
	camelRe2                = regexp.MustCompile(`[-_ /.](.)`)
)

func sanitise(s string) string {
	s = strings.Replace(s, "[]", "Array", 1)
	parts := strings.Split(s, "/")
	parts[0] = sanitiseRe.ReplaceAllString(parts[0], "_")
	return strings.Join(parts, "/")
}

func sanitiseAll(s string) string { return sanitise(strings.Join(strings.Split(s, "/"), "_")) }

func toCamelCase(s string) string {
	return camelRe2.ReplaceAllStringFunc(js.ToLower(s), func(m string) string {
		return strings.ToUpper(m[1:])
	})
}

func jpescape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}
func jpunescape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

func encodeURIComponentJS(s string) string {
	e, err := js.EncodeURIComponent(js.S(s))
	if err != nil {
		jsrt.Throw("URIError", "URI malformed")
	}
	return e.String()
}

func decodeURIComponentJS(s string) string {
	d, err := js.DecodeURIComponent(js.S(s))
	if err != nil {
		jsrt.Throw("URIError", "URI malformed")
	}
	return d.String()
}

// jptr is reftools' jptr(obj, prop, newValue); set is false for a read. It returns false
// (the bool) when the pointer does not resolve.
func jptr(obj any, prop string, newValue any, set bool) any {
	if jsrt.IsUndef(obj) {
		return false
	}
	if prop == "" || prop == "#" {
		if set {
			return newValue
		}
		return obj
	}
	if strings.Contains(prop, "#") {
		parts := strings.SplitN(prop, "#", 2)
		if parts[0] != "" {
			return false
		}
		prop = decodeURIComponentJS(strings.ReplaceAll(jsrt.Substring(parts[1], 1, jsrt.UTF16Len(parts[1])), "+", " "))
	}
	prop = strings.TrimPrefix(prop, "/")
	comps := strings.Split(prop, "/")
	for i := range comps {
		comps[i] = jpunescape(comps[i])
		last := set && i == len(comps)-1
		arr, isArr := obj.([]any)
		index := -1
		if isArr {
			if n, e := strconv.Atoi(comps[i]); e == nil && strconv.Itoa(n) == comps[i] {
				index = n
			} else if comps[i] == "-" {
				index = -2
			}
		}
		if index != -1 || jsrt.HasOwn(obj, comps[i]) {
			switch {
			case index >= 0:
				if last && index < len(arr) {
					arr[index] = newValue
				}
				obj = jsrt.Prop(obj, comps[i])
			case index == -2:
				return jsrt.Undefined
			default:
				if last {
					if o, ok := obj.(*jsonv.Object); ok {
						o.Set(comps[i], newValue)
					}
				}
				obj = jsrt.Prop(obj, comps[i])
			}
			continue
		}
		o, ok := obj.(*jsonv.Object)
		if set && ok && o != nil {
			if last {
				o.Set(comps[i], newValue)
			} else if i+1 < len(comps) && (comps[i+1] == "0" || comps[i+1] == "-") {
				o.Set(comps[i], []any{})
			} else {
				o.Set(comps[i], jsonv.NewObject())
			}
			obj = o.Value(comps[i])
			continue
		}
		return false
	}
	return obj
}

// cloneJSON is reftools' clone: JSON.parse(JSON.stringify(obj)).
func cloneJSON(v any) any {
	s, ok := jsonv.Stringify(v)
	if !ok {
		jsrt.Throw("SyntaxError", `"undefined" is not valid JSON`)
	}
	out, err := jsonv.Parse(s)
	if err != nil {
		jsrt.Throw("SyntaxError", err.Error())
	}
	return out
}

type recurseState struct {
	path        string
	pkey        string
	parent      any
	identity    bool
	identDetect bool
	seen        map[*jsonv.Object]string
}

// recurse is reftools' recurse(object, state, callback).
func recurse(object any, st *recurseState, cb func(obj any, key string, st *recurseState)) {
	if st.seen == nil {
		st.seen = map[*jsonv.Object]string{}
	}
	if jsrt.TypeOf(object) != "object" || object == nil {
		return
	}
	oPath := st.path
	for _, key := range jsrt.Keys(object) {
		if !jsrt.HasOwn(object, key) {
			continue
		}
		st.path = oPath + "/" + encodeURIComponentJS(jpescape(key))
		child := jsrt.Prop(object, key)
		_, st.identity = st.seen[asObj(child)]
		if asObj(child) == nil {
			st.identity = false
		}
		cb(object, key, st)
		child = jsrt.Prop(object, key)
		if jsrt.TypeOf(child) == "object" && child != nil && !st.identity {
			if st.identDetect {
				if o := asObj(child); o != nil {
					st.seen[o] = st.path
				}
			}
			next := &recurseState{parent: object, path: st.path, pkey: key, seen: st.seen, identDetect: st.identDetect}
			recurse(child, next, cb)
		}
		st.path = oPath
	}
}

func asObj(v any) *jsonv.Object {
	o, _ := v.(*jsonv.Object)
	return o
}

func setProp(parent any, key string, v any) {
	switch p := parent.(type) {
	case *jsonv.Object:
		p.Set(key, v)
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && i < len(p) {
			p[i] = v
		}
	}
}

func s2oConvert(swaggerV any) any {
	swagger, ok := swaggerV.(*jsonv.Object)
	if !ok {
		swagger = jsonv.NewObject()
	}
	// detectObjectReferences with anchors: repeated objects are cloned
	seen := map[*jsonv.Object]bool{}
	recurse(swagger, &recurseState{path: "#", identDetect: true}, func(obj any, key string, st *recurseState) {
		child := asObj(jsrt.Prop(obj, key))
		if child == nil {
			return
		}
		if seen[child] {
			setProp(obj, key, cloneJSON(child))
		} else {
			seen[child] = true
		}
	})
	if v := swagger.Value("swagger"); jsrt.ToString(v) != "2.0" || !jsrt.Truthy(v) {
		jsrt.Throw("S2OError", "Unsupported swagger/OpenAPI version: "+jsrt.ToString(v))
	}
	openapi := jsonv.NewObject()
	openapi.Set("openapi", "3.0.0")
	openapi.Assign(jsrt.CloneDeep(swagger).(*jsonv.Object))
	openapi.Delete("swagger")
	recurse(openapi, &recurseState{path: "#"}, func(obj any, key string, st *recurseState) {
		if jsrt.Prop(obj, key) == nil && !strings.HasPrefix(key, "x-") && key != "default" && !strings.Contains(st.path, "/example") {
			if o := asObj(obj); o != nil {
				o.Delete(key)
			}
		}
	})
	if host := swagger.Value("host"); jsrt.Truthy(host) {
		schemes := []any{""}
		if s, ok := swagger.Value("schemes").([]any); ok {
			schemes = s
		}
		for _, s := range schemes {
			basePath := ""
			if bp := swagger.Value("basePath"); jsrt.Truthy(bp) {
				basePath = jsrt.ToString(bp)
			}
			basePath = strings.TrimSuffix(basePath, "/")
			u := ""
			if jsrt.Truthy(s) {
				u = jsrt.ToString(s) + ":"
			}
			server := jsonv.NewObject()
			server.Set("url", u+"//"+jsrt.ToString(host)+basePath)
			extractServerParameters(server)
			appendServer(openapi, server)
		}
	} else if bp := swagger.Value("basePath"); jsrt.Truthy(bp) {
		server := jsonv.NewObject()
		server.Set("url", bp)
		extractServerParameters(server)
		appendServer(openapi, server)
	}
	openapi.Delete("host")
	openapi.Delete("basePath")
	if xs, ok := openapi.Value("x-servers").([]any); ok {
		openapi.Set("servers", xs)
		openapi.Delete("x-servers")
	}
	fixInfo(openapi)
	if jsrt.IsUndef(openapi.Value("paths")) {
		openapi.Set("paths", jsonv.NewObject())
	}
	if s, ok := openapi.Value("consumes").(string); ok {
		openapi.Set("consumes", []any{s})
	}
	if s, ok := openapi.Value("produces").(string); ok {
		openapi.Set("produces", []any{s})
	}
	components := jsonv.NewObject()
	if v := openapi.Value("x-callbacks"); jsrt.Truthy(v) {
		components.Set("callbacks", v)
		openapi.Delete("x-callbacks")
	}
	components.Set("examples", jsonv.NewObject())
	components.Set("headers", jsonv.NewObject())
	if v := openapi.Value("x-links"); jsrt.Truthy(v) {
		components.Set("links", v)
		openapi.Delete("x-links")
	}
	or := func(k string) any {
		if v := openapi.Value(k); jsrt.Truthy(v) {
			return v
		}
		return jsonv.NewObject()
	}
	components.Set("parameters", or("parameters"))
	components.Set("responses", or("responses"))
	components.Set("requestBodies", jsonv.NewObject())
	components.Set("securitySchemes", or("securityDefinitions"))
	components.Set("schemas", or("definitions"))
	openapi.Set("components", components)
	openapi.Delete("definitions")
	openapi.Delete("responses")
	openapi.Delete("parameters")
	openapi.Delete("securityDefinitions")
	c := &s2o{openapi: openapi, componentNames: map[string]string{}}
	c.main()
	return openapi
}

func appendServer(openapi *jsonv.Object, server *jsonv.Object) {
	servers, _ := openapi.Value("servers").([]any)
	openapi.Set("servers", append(servers, server))
}

var serverParamRe = regexp.MustCompile(`\{(.+?)\}`)

func extractServerParameters(server *jsonv.Object) {
	u, ok := server.Value("url").(string)
	if !ok || u == "" {
		return
	}
	u = strings.Join(strings.Split(u, "{{"), "{")
	u = strings.Join(strings.Split(u, "}}"), "}")
	server.Set("url", u)
	for _, m := range serverParamRe.FindAllStringSubmatch(u, -1) {
		vars, ok := server.Value("variables").(*jsonv.Object)
		if !ok {
			vars = jsonv.NewObject()
			server.Set("variables", vars)
		}
		d := jsonv.NewObject()
		d.Set("default", "unknown")
		vars.Set(m[1], d)
	}
}

func fixInfo(openapi *jsonv.Object) {
	info := openapi.Value("info")
	if jsrt.IsNil(info) {
		o := jsonv.NewObject()
		o.Set("version", "")
		o.Set("title", "")
		openapi.Set("info", o)
		info = o
	}
	io, ok := info.(*jsonv.Object)
	if !ok {
		jsrt.Throw("S2OError", "info must be an object")
	}
	if jsrt.IsNil(io.Value("title")) {
		io.Set("title", "")
	}
	if jsrt.IsNil(io.Value("version")) {
		io.Set("version", "")
	}
	if v := io.Value("version"); jsrt.TypeOf(v) != "string" {
		io.Set("version", jsrt.ToString(v))
	}
	if io.Has("logo") && !jsrt.IsUndef(io.Value("logo")) {
		io.Set("x-logo", io.Value("logo"))
		io.Delete("logo")
	}
	if tos := io.Value("termsOfService"); !jsrt.IsUndef(tos) {
		if tos == nil {
			io.Set("termsOfService", "")
			tos = ""
		}
		if u, err := url.Parse(jsrt.ToString(tos)); err != nil || u.Scheme == "" {
			io.Delete("termsOfService")
		}
	}
}

func fixUpSchema(schema any) {
	walkSchema(schema, jsonv.NewObject(), map[*jsonv.Object]bool{}, func(s, parent any) {
		fixUpSubSchemaExtensions(s)
		fixUpSubSchema(s, parent)
	})
}

// walkSchema is oas-schema-walker's walkSchema (state.combine is false).
func walkSchema(schema, parent any, seen map[*jsonv.Object]bool, cb func(s, parent any)) any {
	if jsrt.IsNil(schema) {
		return schema
	}
	if !jsrt.IsUndef(jsrt.Prop(schema, "$ref")) {
		temp := jsonv.NewObject()
		temp.Set("$ref", jsrt.Prop(schema, "$ref"))
		cb(temp, parent)
		return temp
	}
	cb(schema, parent)
	o := asObj(schema)
	if o != nil && seen[o] {
		return schema
	}
	if o != nil {
		seen[o] = true
	}
	if !jsrt.IsUndef(jsrt.Prop(schema, "items")) {
		walkSchema(jsrt.Prop(schema, "items"), schema, seen, cb)
	}
	if ai := jsrt.Prop(schema, "additionalItems"); jsrt.Truthy(ai) && jsrt.TypeOf(ai) == "object" {
		walkSchema(ai, schema, seen, cb)
	}
	if ap := jsrt.Prop(schema, "additionalProperties"); jsrt.Truthy(ap) && jsrt.TypeOf(ap) == "object" {
		walkSchema(ap, schema, seen, cb)
	}
	for _, kw := range []string{"properties", "patternProperties", "allOf", "anyOf", "oneOf"} {
		if v := jsrt.Prop(schema, kw); jsrt.Truthy(v) {
			for _, k := range jsrt.Keys(v) {
				walkSchema(jsrt.Prop(v, k), schema, seen, cb)
			}
		}
	}
	if n := jsrt.Prop(schema, "not"); jsrt.Truthy(n) {
		walkSchema(n, schema, seen, cb)
	}
	return schema
}

func fixUpSubSchema(schemaV, parent any) {
	schema := asObj(schemaV)
	if schema == nil {
		return
	}
	if d, ok := schema.Value("discriminator").(string); ok && d != "" {
		o := jsonv.NewObject()
		o.Set("propertyName", d)
		schema.Set("discriminator", o)
	}
	if items, ok := schema.Value("items").([]any); ok && jsrt.Truthy(schema.Value("items")) {
		switch len(items) {
		case 0:
			schema.Set("items", jsonv.NewObject())
		case 1:
			schema.Set("items", items[0])
		default:
			o := jsonv.NewObject()
			o.Set("anyOf", items)
			schema.Set("items", o)
		}
	}
	if types, ok := schema.Value("type").([]any); ok && jsrt.Truthy(schema.Value("type")) {
		if len(types) == 0 {
			schema.Delete("type")
		} else {
			if !jsrt.Truthy(schema.Value("oneOf")) {
				schema.Set("oneOf", []any{})
			}
			for _, t := range types {
				ns := jsonv.NewObject()
				if t == "null" {
					schema.Set("nullable", true)
				} else {
					ns.Set("type", t)
				}
				if jsrt.Truthy(ns.Value("type")) {
					one, _ := schema.Value("oneOf").([]any)
					schema.Set("oneOf", append(one, ns))
				}
			}
			schema.Delete("type")
			one, _ := schema.Value("oneOf").([]any)
			if len(one) == 0 {
				schema.Delete("oneOf")
			} else if len(one) < 2 {
				schema.Set("type", jsrt.Prop(one[0], "type"))
				if len(jsrt.Keys(one[0])) > 1 {
					schema.Set("x-s2o-warning", "Lost properties from oneOf")
				}
				schema.Delete("oneOf")
			}
		}
		if t, ok := schema.Value("type").([]any); ok && len(t) == 1 {
			schema.Set("type", t[0])
		}
	}
	if schema.Value("type") == "null" {
		schema.Delete("type")
		schema.Set("nullable", true)
	}
	if schema.Value("type") == "array" && !jsrt.Truthy(schema.Value("items")) {
		schema.Set("items", jsonv.NewObject())
	}
	if schema.Value("type") == "file" {
		schema.Set("type", "string")
		schema.Set("format", "binary")
	}
	if req, ok := schema.Value("required").(bool); ok {
		if req && jsrt.Truthy(schema.Value("name")) {
			p := asObj(parent)
			if p != nil {
				if jsrt.IsUndef(p.Value("required")) {
					p.Set("required", []any{})
				}
				if arr, ok := p.Value("required").([]any); ok {
					p.Set("required", append(arr, schema.Value("name")))
				}
			}
		}
		schema.Delete("required")
	}
	if xml := schema.Value("xml"); jsrt.Truthy(xml) {
		if ns, ok := jsrt.Prop(xml, "namespace").(string); ok && ns == "" {
			if xo := asObj(xml); xo != nil {
				xo.Delete("namespace")
			}
		}
	}
	if !jsrt.IsUndef(schema.Value("allowEmptyValue")) {
		schema.Delete("allowEmptyValue")
	}
}

func fixUpSubSchemaExtensions(schemaV any) {
	schema := asObj(schemaV)
	if schema == nil {
		return
	}
	if xr, ok := schema.Value("x-required").([]any); ok && jsrt.Truthy(schema.Value("x-required")) {
		req, _ := schema.Value("required").([]any)
		if !jsrt.Truthy(schema.Value("required")) {
			req = []any{}
		}
		schema.Set("required", append(append([]any{}, req...), xr...))
		schema.Delete("x-required")
	}
	for _, k := range []string{"anyOf", "oneOf", "not"} {
		if v := schema.Value("x-" + k); jsrt.Truthy(v) {
			schema.Set(k, v)
			schema.Delete("x-" + k)
		}
	}
	if n, ok := schema.Value("x-nullable").(bool); ok {
		schema.Set("nullable", n)
		schema.Delete("x-nullable")
	}
	if d := schema.Value("x-discriminator"); jsrt.TypeOf(d) == "object" && d != nil {
		if _, ok := jsrt.Prop(d, "propertyName").(string); ok {
			schema.Set("discriminator", d)
			schema.Delete("x-discriminator")
			mapping := jsrt.Prop(d, "mapping")
			for _, e := range jsrt.Keys(mapping) {
				if s, ok := jsrt.Prop(mapping, e).(string); ok && strings.HasPrefix(s, "#/definitions/") {
					setProp(mapping, e, strings.Replace(s, "#/definitions/", "#/components/schemas/", 1))
				}
			}
		}
	}
}

func (c *s2o) warn(container any, msg string) {
	if o := asObj(container); o != nil {
		o.Set("x-s2o-warning", msg)
	}
}

func (c *s2o) main() {
	openapi := c.openapi
	components := openapi.Value("components").(*jsonv.Object)
	if sec := openapi.Value("security"); jsrt.Truthy(sec) {
		processSecurity(sec)
	}
	schemes := asObj(components.Value("securitySchemes"))
	for _, s := range jsrt.Keys(schemes) {
		sname := sanitise(s)
		if s != sname {
			if jsrt.Truthy(schemes.Value(sname)) {
				jsrt.Throw("S2OError", "Duplicate sanitised securityScheme name "+sname)
			}
			schemes.Set(sname, schemes.Value(s))
			schemes.Delete(s)
		}
		processSecurityScheme(schemes.Value(sname))
	}
	schemas := asObj(components.Value("schemas"))
	for _, s := range jsrt.Keys(schemas) {
		sname := sanitiseAll(s)
		suffix := ""
		if s != sname {
			for jsrt.Truthy(schemas.Value(sname + suffix)) {
				if suffix == "" {
					suffix = "2"
				} else {
					n, _ := strconv.Atoi(suffix)
					suffix = strconv.Itoa(n + 1)
				}
			}
			schemas.Set(sname+suffix, schemas.Value(s))
			schemas.Delete(s)
		}
		c.componentNames[s] = sname + suffix
		fixUpSchema(schemas.Value(sname + suffix))
	}
	c.refmap = jsonv.NewObject()
	recurse(openapi, &recurseState{path: "#"}, c.fixupRefs)
	for _, ref := range c.refmap.Keys() {
		o := jsonv.NewObject()
		o.Set("$ref", c.refmap.Value(ref))
		jptr(openapi, ref, o, true)
	}
	params := asObj(components.Value("parameters"))
	for _, p := range jsrt.Keys(params) {
		sname := sanitise(p)
		if p != sname {
			if jsrt.Truthy(params.Value(sname)) {
				jsrt.Throw("S2OError", "Duplicate sanitised parameter name "+sname)
			}
			params.Set(sname, params.Value(p))
			params.Delete(p)
		}
		c.processParameter(params.Value(sname), nil, nil, "", sname)
	}
	responses := asObj(components.Value("responses"))
	for _, r := range jsrt.Keys(responses) {
		sname := sanitise(r)
		if r != sname {
			if jsrt.Truthy(responses.Value(sname)) {
				jsrt.Throw("S2OError", "Duplicate sanitised response name "+sname)
			}
			responses.Set(sname, responses.Value(r))
			responses.Delete(r)
		}
		response := responses.Value(sname)
		c.processResponse(response, nil)
		if h := jsrt.Prop(response, "headers"); jsrt.Truthy(h) {
			for _, name := range jsrt.Keys(h) {
				if js.ToLower(name) == "status code" {
					asObj(h).Delete(name)
				} else {
					processHeader(jsrt.Prop(h, name))
				}
			}
		}
	}
	cache := &rbCache{entries: map[int32]*rbEntry{}}
	rbs := asObj(components.Value("requestBodies"))
	for _, r := range jsrt.Keys(rbs) {
		rb := rbs.Value(r)
		s, _ := jsonv.Stringify(rb)
		cache.put(hashString(s), &rbEntry{name: r, body: rb})
	}
	c.processPaths(asObj(openapi.Value("paths")), "paths", cache)
	if xp := asObj(openapi.Value("x-ms-paths")); xp != nil {
		c.processPaths(xp, "x-ms-paths", cache)
	}
	for _, p := range jsrt.Keys(params) {
		if jsrt.Truthy(jsrt.Prop(params.Value(p), "x-s2o-delete")) {
			params.Delete(p)
		}
	}
	openapi.Delete("consumes")
	openapi.Delete("produces")
	openapi.Delete("schemes")
	var generated []string
	newRBs := jsonv.NewObject()
	components.Set("requestBodies", newRBs)
	counter := 1
	for _, h := range cache.order() {
		entry := cache.entries[h]
		if len(entry.refs) <= 1 {
			continue
		}
		suffix := ""
		if entry.name == "" {
			entry.name = "requestBody"
			suffix = strconv.Itoa(counter)
			counter++
		}
		for jsrt.IncludesString(generated, entry.name+suffix) {
			if suffix == "" {
				suffix = "2"
			} else {
				n, _ := strconv.Atoi(suffix)
				suffix = strconv.Itoa(n + 1)
			}
		}
		entry.name += suffix
		generated = append(generated, entry.name)
		newRBs.Set(entry.name, cloneJSON(entry.body))
		for _, ref := range entry.refs {
			o := jsonv.NewObject()
			o.Set("$ref", "#/components/requestBodies/"+entry.name)
			jptr(openapi, ref, o, true)
		}
	}
	for _, k := range []string{"responses", "parameters", "examples", "requestBodies", "securitySchemes", "headers", "schemas"} {
		if v := components.Value(k); jsrt.Truthy(v) && len(jsrt.Keys(v)) == 0 {
			components.Delete(k)
		}
	}
	if components.Len() == 0 {
		openapi.Delete("components")
	}
}

// hashString is oas-kit-common's hash.
func hashString(s string) int32 {
	var h int32
	for _, c := range js.S(s) {
		h = (h << 5) - h + int32(c)
	}
	return h
}

type rbEntry struct {
	name string
	body any
	refs []string
}

// rbCache is the request body cache: an object keyed by hash (integer-like keys).
type rbCache struct {
	keys    []int32
	entries map[int32]*rbEntry
}

func (r *rbCache) put(h int32, e *rbEntry) {
	if _, ok := r.entries[h]; !ok {
		r.keys = append(r.keys, h)
	}
	r.entries[h] = e
}

// order is the keys in JavaScript property order: non-negative integers (array indexes)
// first, ascending; then the others (negative hashes) in insertion order.
func (r *rbCache) order() []int32 {
	var idx, rest []int32
	for _, k := range r.keys {
		if k >= 0 {
			idx = append(idx, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.Slice(idx, func(i, j int) bool { return idx[i] < idx[j] })
	return append(idx, rest...)
}

func processSecurity(sec any) {
	for _, s := range jsrt.Keys(sec) {
		obj := jsrt.Prop(sec, s)
		for _, k := range jsrt.Keys(obj) {
			sname := sanitise(k)
			if k != sname {
				if o := asObj(obj); o != nil {
					o.Set(sname, o.Value(k))
					o.Delete(k)
				}
			}
		}
	}
}

func processSecurityScheme(v any) {
	scheme := asObj(v)
	if scheme == nil {
		return
	}
	if scheme.Value("type") == "basic" {
		scheme.Set("type", "http")
		scheme.Set("scheme", "basic")
	}
	if scheme.Value("type") == "oauth2" {
		flow := jsonv.NewObject()
		flowName := jsrt.ToString(scheme.Value("flow"))
		switch scheme.Value("flow") {
		case "application":
			flowName = "clientCredentials"
		case "accessCode":
			flowName = "authorizationCode"
		}
		if au := scheme.Value("authorizationUrl"); !jsrt.IsUndef(au) {
			s := strings.TrimSpace(strings.SplitN(jsrt.ToString(au), "?", 2)[0])
			if s == "" {
				s = "/"
			}
			flow.Set("authorizationUrl", s)
		}
		if tu, ok := scheme.Value("tokenUrl").(string); ok {
			s := strings.TrimSpace(strings.SplitN(tu, "?", 2)[0])
			if s == "" {
				s = "/"
			}
			flow.Set("tokenUrl", s)
		}
		if sc := scheme.Value("scopes"); jsrt.Truthy(sc) {
			flow.Set("scopes", sc)
		} else {
			flow.Set("scopes", jsonv.NewObject())
		}
		flows := jsonv.NewObject()
		flows.Set(flowName, flow)
		scheme.Set("flows", flows)
		for _, k := range []string{"flow", "authorizationUrl", "tokenUrl", "scopes"} {
			scheme.Delete(k)
		}
		if !jsrt.IsUndef(scheme.Value("name")) {
			scheme.Delete("name")
		}
	}
}

func (c *s2o) fixupRefs(objV any, key string, st *recurseState) {
	obj := asObj(objV)
	if ref, ok := jsrt.Prop(objV, key).(string); ok && key == "$ref" && obj != nil {
		switch {
		case strings.HasPrefix(ref, "#/components/"):
		case ref == "#/consumes":
			obj.Delete(key)
			setProp(st.parent, st.pkey, cloneJSON(c.openapi.Value("consumes")))
		case ref == "#/produces":
			obj.Delete(key)
			setProp(st.parent, st.pkey, cloneJSON(c.openapi.Value("produces")))
		case strings.HasPrefix(ref, "#/definitions/"):
			keys := strings.Split(strings.Replace(ref, "#/definitions/", "", 1), "/")
			name := jpunescape(keys[0])
			if nk, ok := c.componentNames[decodeURIComponentJS(name)]; ok && nk != "" {
				keys[0] = nk
			} else {
				c.warn(obj, "Could not resolve reference "+ref)
			}
			obj.Set(key, "#/components/schemas/"+strings.Join(keys, "/"))
		case strings.HasPrefix(ref, "#/parameters/"):
			obj.Set(key, "#/components/parameters/"+sanitise(strings.Replace(ref, "#/parameters/", "", 1)))
		case strings.HasPrefix(ref, "#/responses/"):
			obj.Set(key, "#/components/responses/"+sanitise(strings.Replace(ref, "#/responses/", "", 1)))
		case strings.HasPrefix(ref, "#"):
			target := jptr(c.openapi, ref, nil, false)
			if target == false {
				c.warn(obj, "direct $ref not found "+ref)
			} else if mapped := c.refmap.Value(ref); jsrt.Truthy(mapped) {
				obj.Set(key, mapped)
			} else {
				target = cloneJSON(target)
				old := ref
				for _, p := range []string{"/properties/headers/", "/properties/responses/", "/properties/parameters/", "/properties/schemas/"} {
					old = strings.Replace(old, p, "", 1)
				}
				schemaIndex := strings.LastIndex(old, "/schema")
				typ := "schemas"
				switch {
				case strings.Index(old, "/headers/") > schemaIndex:
					typ = "headers"
				case strings.Index(old, "/responses/") > schemaIndex:
					typ = "responses"
				case strings.Index(old, "/example") > schemaIndex:
					typ = "examples"
				case strings.Index(old, "/x-") > schemaIndex:
					typ = "extensions"
				case strings.Index(old, "/parameters/") > schemaIndex:
					typ = "parameters"
				}
				if typ == "schemas" {
					fixUpSchema(target)
				}
				if typ != "responses" && typ != "extensions" {
					prefix := typ[:len(typ)-1]
					if n, ok := jsrt.Prop(target, "name").(string); prefix == "parameter" && ok && n != "" && n == sanitise(n) {
						prefix = encodeURIComponentJS(n)
					}
					suffix := 1
					for jsrt.Truthy(jptr(c.openapi, "#/components/"+typ+"/"+prefix+strconv.Itoa(suffix), nil, false)) {
						suffix++
					}
					newRef := "#/components/" + typ + "/" + prefix + strconv.Itoa(suffix)
					refSuffix := ""
					if typ == "examples" {
						t := jsonv.NewObject()
						t.Set("value", target)
						target = t
						refSuffix = "/value"
					}
					jptr(c.openapi, newRef, target, true)
					c.refmap.Set(ref, newRef+refSuffix)
					obj.Set(key, newRef+refSuffix)
				}
			}
		}
		obj.Delete("x-miro")
		if obj.Len() > 1 {
			tmp := obj.Value(key)
			r := jsonv.NewObject()
			r.Set("$ref", tmp)
			setProp(st.parent, st.pkey, r)
		}
	}
}

func processHeader(v any) {
	header := asObj(v)
	if header == nil {
		return
	}
	if ref := header.Value("$ref"); jsrt.Truthy(ref) {
		header.Set("$ref", strings.Replace(jsrt.ToString(ref), "#/responses/", "#/components/responses/", 1))
		return
	}
	if jsrt.Truthy(header.Value("type")) && !jsrt.Truthy(header.Value("schema")) {
		header.Set("schema", jsonv.NewObject())
	}
	if t := header.Value("type"); jsrt.Truthy(t) {
		setProp(header.Value("schema"), "type", t)
	}
	if items := header.Value("items"); jsrt.Truthy(items) && jsrt.Prop(items, "type") != "array" {
		if !jsrt.StrictEqual(jsrt.Prop(items, "collectionFormat"), header.Value("collectionFormat")) {
			header.Set("x-s2o-warning", "Nested collectionFormats are not supported")
		}
		if io := asObj(items); io != nil {
			io.Delete("collectionFormat")
		}
	}
	if header.Value("type") == "array" {
		switch header.Value("collectionFormat") {
		case "ssv":
			header.Set("x-s2o-warning", "collectionFormat:ssv is no longer supported for headers")
		case "pipes":
			header.Set("x-s2o-warning", "collectionFormat:pipes is no longer supported for headers")
		case "multi":
			header.Set("explode", true)
		case "tsv":
			header.Set("x-s2o-warning", "collectionFormat:tsv is no longer supported")
			header.Set("x-collectionFormat", "tsv")
		default:
			header.Set("style", "simple")
		}
		header.Delete("collectionFormat")
	} else if jsrt.Truthy(header.Value("collectionFormat")) {
		header.Delete("collectionFormat")
	}
	header.Delete("type")
	for _, list := range [][]string{parameterTypeProperties, s2oArrayProperties} {
		for _, p := range list {
			if v := header.Value(p); !jsrt.IsUndef(v) {
				setProp(header.Value("schema"), p, v)
				header.Delete(p)
			}
		}
	}
}

func uniqueOnly(list []any) []any {
	var out []any
	for i, v := range list {
		if jsrt.IndexOf(list, v) == i {
			out = append(out, v)
		}
	}
	if out == nil {
		out = []any{}
	}
	return out
}

func copyExtensions(src any, tgt *jsonv.Object) {
	for _, k := range jsrt.Keys(src) {
		if strings.HasPrefix(k, "x-") && !strings.HasPrefix(k, "x-s2o") {
			tgt.Set(k, jsrt.Prop(src, k))
		}
	}
}

func attachRequestBody(op *jsonv.Object) *jsonv.Object {
	newOp := jsonv.NewObject()
	for _, k := range op.Keys() {
		newOp.Set(k, op.Value(k))
		if k == "parameters" {
			newOp.Set("requestBody", jsonv.NewObject())
		}
	}
	newOp.Set("requestBody", jsonv.NewObject())
	return newOp
}

func fixParamRef(param *jsonv.Object) {
	ref := jsrt.ToString(param.Value("$ref"))
	if strings.Contains(ref, "#/parameters/") {
		parts := strings.SplitN(ref, "#/parameters/", 2)
		rest := ""
		if len(parts) > 1 {
			rest = strings.Split(parts[1], "#/parameters/")[0]
		}
		param.Set("$ref", parts[0]+"#/components/parameters/"+sanitise(rest))
	}
	if strings.Contains(jsrt.ToString(param.Value("$ref")), "#/definitions/") {
		param.Set("x-s2o-warning", "Definition used as parameter")
	}
}

// processParameter is processParameter(param, op, path, method, index, openapi, options):
// the operation, which may have been replaced.
func (c *s2o) processParameter(paramV any, op *jsonv.Object, path *jsonv.Object, method string, index string) *jsonv.Object {
	openapi := c.openapi
	result := jsonv.NewObject()
	singular := true
	originalType := ""
	if op != nil {
		if s, ok := op.Value("consumes").(string); ok {
			op.Set("consumes", []any{s})
		}
	}
	if _, ok := openapi.Value("consumes").([]any); !ok {
		openapi.Delete("consumes")
	}
	var consumesV any
	if op != nil && jsrt.Truthy(op.Value("consumes")) {
		consumesV = op.Value("consumes")
	} else if jsrt.Truthy(openapi.Value("consumes")) {
		consumesV = openapi.Value("consumes")
	} else {
		consumesV = []any{}
	}
	consumesList, _ := consumesV.([]any)
	consumes := uniqueOnly(consumesList)
	param := asObj(paramV)
	if param != nil {
		if ref, ok := param.Value("$ref").(string); ok && ref != "" {
			fixParamRef(param)
			ref = jsrt.ToString(param.Value("$ref"))
			ptr := decodeURIComponentJS(strings.Replace(ref, "#/components/parameters/", "", 1))
			target := jsrt.GetPath(openapi.Value("components"), "parameters", ptr)
			rbody := false
			if (!jsrt.Truthy(target) || jsrt.Truthy(jsrt.Prop(target, "x-s2o-delete"))) && strings.HasPrefix(ref, "#/") {
				param.Set("x-s2o-delete", true)
				rbody = true
			}
			if rbody {
				newParam := jptr(openapi, ref, nil, false)
				if !jsrt.Truthy(newParam) && strings.HasPrefix(ref, "#/") {
					param.Set("x-s2o-warning", "Could not resolve reference "+ref)
				} else if p := asObj(newParam); p != nil {
					param = p
				}
			}
		}
	}
	if param != nil && (jsrt.Truthy(param.Value("name")) || jsrt.Truthy(param.Value("in"))) {
		if d, ok := param.Value("x-deprecated").(bool); ok {
			param.Set("deprecated", d)
			param.Delete("x-deprecated")
		}
		if ex := param.Value("x-example"); !jsrt.IsUndef(ex) {
			param.Set("example", ex)
			param.Delete("x-example")
		}
		if param.Value("in") != "body" && !jsrt.Truthy(param.Value("type")) {
			param.Set("type", "string")
		}
		if t := asObj(param.Value("type")); t != nil && jsrt.Truthy(t.Value("$ref")) {
			param.Set("type", jptr(openapi, jsrt.ToString(t.Value("$ref")), nil, false))
		}
		if param.Value("type") == "file" {
			param.Set("x-s2o-originalType", "file")
			originalType = "file"
		}
		if d := asObj(param.Value("description")); d != nil && jsrt.Truthy(d.Value("$ref")) {
			param.Set("description", jptr(openapi, jsrt.ToString(d.Value("$ref")), nil, false))
		}
		if param.Has("description") && param.Value("description") == nil {
			param.Delete("description")
		}
		oldCF := param.Value("collectionFormat")
		if param.Value("type") == "array" && !jsrt.Truthy(oldCF) {
			oldCF = "csv"
		}
		if jsrt.Truthy(oldCF) {
			if param.Value("type") != "array" {
				param.Delete("collectionFormat")
			}
			in := param.Value("in")
			if oldCF == "csv" && (in == "query" || in == "cookie") {
				param.Set("style", "form")
				param.Set("explode", false)
			}
			if oldCF == "csv" && (in == "path" || in == "header") {
				param.Set("style", "simple")
			}
			if oldCF == "ssv" {
				if in == "query" {
					param.Set("style", "spaceDelimited")
				} else {
					param.Set("x-s2o-warning", "collectionFormat:ssv is no longer supported except for in:query parameters")
				}
			}
			if oldCF == "pipes" {
				if in == "query" {
					param.Set("style", "pipeDelimited")
				} else {
					param.Set("x-s2o-warning", "collectionFormat:pipes is no longer supported except for in:query parameters")
				}
			}
			if oldCF == "multi" {
				param.Set("explode", true)
			}
			if oldCF == "tsv" {
				param.Set("x-s2o-warning", "collectionFormat:tsv is no longer supported")
				param.Set("x-collectionFormat", "tsv")
			}
			param.Delete("collectionFormat")
		}
		if jsrt.Truthy(param.Value("type")) && param.Value("type") != "body" && param.Value("in") != "formData" {
			if jsrt.Truthy(param.Value("items")) && jsrt.Truthy(param.Value("schema")) {
				param.Set("x-s2o-warning", "parameter has array,items and schema")
			} else {
				if s := param.Value("schema"); !jsrt.Truthy(s) || jsrt.TypeOf(s) != "object" {
					param.Set("schema", jsonv.NewObject())
				}
				setProp(param.Value("schema"), "type", param.Value("type"))
				if items := param.Value("items"); jsrt.Truthy(items) {
					setProp(param.Value("schema"), "items", items)
					param.Delete("items")
					recurse(items, &recurseState{path: "#"}, func(obj any, key string, st *recurseState) {
						if _, ok := jsrt.Prop(obj, key).(string); ok && key == "collectionFormat" {
							if jsrt.Truthy(oldCF) && !jsrt.StrictEqual(jsrt.Prop(obj, key), oldCF) {
								param.Set("x-s2o-warning", "Nested collectionFormats are not supported")
							}
							if o := asObj(obj); o != nil {
								o.Delete(key)
							}
						}
					})
				}
				for _, p := range parameterTypeProperties {
					if v := param.Value(p); !jsrt.IsUndef(v) {
						setProp(param.Value("schema"), p, v)
					}
					param.Delete(p)
				}
			}
		}
		if s := param.Value("schema"); jsrt.Truthy(s) {
			fixUpSchema(s)
		}
		if jsrt.Truthy(param.Value("x-ms-skip-url-encoding")) && param.Value("in") == "query" {
			param.Set("allowReserved", true)
			param.Delete("x-ms-skip-url-encoding")
		}
	}
	if param != nil && param.Value("in") == "formData" {
		singular = false
		content := jsonv.NewObject()
		result.Set("content", content)
		ct := "application/x-www-form-urlencoded"
		if len(consumes) > 0 && jsrt.IndexOf(consumes, "multipart/form-data") >= 0 {
			ct = "multipart/form-data"
		}
		media := jsonv.NewObject()
		content.Set(ct, media)
		if s := param.Value("schema"); jsrt.Truthy(s) {
			media.Set("schema", s)
			if r := jsrt.Prop(s, "$ref"); jsrt.Truthy(r) {
				result.Set("x-s2o-name", decodeURIComponentJS(strings.Replace(jsrt.ToString(r), "#/components/schemas/", "", 1)))
			}
		} else {
			schema := jsonv.NewObject()
			schema.Set("type", "object")
			props := jsonv.NewObject()
			schema.Set("properties", props)
			media.Set("schema", schema)
			target := jsonv.NewObject()
			name := jsrt.ToString(param.Value("name"))
			props.Set(name, target)
			if d := param.Value("description"); jsrt.Truthy(d) {
				target.Set("description", d)
			}
			if e := param.Value("example"); jsrt.Truthy(e) {
				target.Set("example", e)
			}
			if t := param.Value("type"); jsrt.Truthy(t) {
				target.Set("type", t)
			}
			for _, p := range parameterTypeProperties {
				if v := param.Value(p); !jsrt.IsUndef(v) {
					target.Set(p, v)
				}
			}
			if param.Value("required") == true {
				req, _ := schema.Value("required").([]any)
				schema.Set("required", append(req, param.Value("name")))
				result.Set("required", true)
			}
			if d := param.Value("default"); !jsrt.IsUndef(d) {
				target.Set("default", d)
			}
			if jsrt.Truthy(target.Value("properties")) {
				target.Set("properties", param.Value("properties"))
			}
			if a := param.Value("allOf"); jsrt.Truthy(a) {
				target.Set("allOf", a)
			}
			if param.Value("type") == "array" && jsrt.Truthy(param.Value("items")) {
				target.Set("items", param.Value("items"))
				if io := asObj(param.Value("items")); io != nil && jsrt.Truthy(io.Value("collectionFormat")) {
					io.Delete("collectionFormat")
				}
			}
			if originalType == "file" || param.Value("x-s2o-originalType") == "file" {
				target.Set("type", "string")
				target.Set("format", "binary")
			}
			copyExtensions(param, target)
		}
	} else if param != nil && param.Value("type") == "file" {
		if r := param.Value("required"); jsrt.Truthy(r) {
			result.Set("required", r)
		}
		content := jsonv.NewObject()
		media := jsonv.NewObject()
		schema := jsonv.NewObject()
		schema.Set("type", "string")
		schema.Set("format", "binary")
		media.Set("schema", schema)
		content.Set("application/octet-stream", media)
		result.Set("content", content)
		copyExtensions(param, result)
	}
	if param != nil && param.Value("in") == "body" {
		content := jsonv.NewObject()
		result.Set("content", content)
		if n := param.Value("name"); jsrt.Truthy(n) {
			prefix := ""
			if op != nil && jsrt.Truthy(op.Value("operationId")) {
				prefix = sanitiseAll(jsrt.ToString(op.Value("operationId")))
			}
			result.Set("x-s2o-name", prefix+toCamelCase("_"+jsrt.ToString(n)))
		}
		if d := param.Value("description"); jsrt.Truthy(d) {
			result.Set("description", d)
		}
		if r := param.Value("required"); jsrt.Truthy(r) {
			result.Set("required", r)
		}
		s := param.Value("schema")
		if r := jsrt.Prop(s, "$ref"); jsrt.Truthy(s) && jsrt.Truthy(r) {
			result.Set("x-s2o-name", decodeURIComponentJS(strings.Replace(jsrt.ToString(r), "#/components/schemas/", "", 1)))
		} else if jsrt.Truthy(s) && jsrt.Prop(s, "type") == "array" && jsrt.Truthy(jsrt.Prop(s, "items")) && jsrt.Truthy(jsrt.Get(s, "items.$ref")) {
			result.Set("x-s2o-name", decodeURIComponentJS(strings.Replace(jsrt.ToString(jsrt.Get(s, "items.$ref")), "#/components/schemas/", "", 1))+"Array")
		}
		if len(consumes) == 0 {
			consumes = append(consumes, "application/json")
		}
		for _, mt := range consumes {
			media := jsonv.NewObject()
			var src any = s
			if !jsrt.Truthy(src) {
				src = jsonv.NewObject()
			}
			media.Set("schema", cloneJSON(src))
			fixUpSchema(media.Value("schema"))
			content.Set(jsrt.ToString(mt), media)
		}
		copyExtensions(param, result)
	}
	if result.Len() > 0 {
		param.Set("x-s2o-delete", true)
		if op != nil {
			if jsrt.Truthy(op.Value("requestBody")) && singular {
				setProp(op.Value("requestBody"), "x-s2o-overloaded", true)
				opID := op.Value("operationId")
				if !jsrt.Truthy(opID) {
					opID = index
				}
				op.Set("x-s2o-warning", "Operation "+jsrt.ToString(opID)+" has multiple requestBodies")
			} else {
				if !jsrt.Truthy(op.Value("requestBody")) {
					op = attachRequestBody(op)
					path.Set(method, op)
				}
				rb := asObj(op.Value("requestBody"))
				merged := false
				for _, ct := range []string{"multipart/form-data", "application/x-www-form-urlencoded"} {
					have := jsrt.GetPath(rb, "content", ct, "schema", "properties")
					add := jsrt.GetPath(result, "content", ct, "schema", "properties")
					if jsrt.Truthy(jsrt.GetPath(rb, "content", ct)) && jsrt.Truthy(jsrt.GetPath(rb, "content", ct, "schema")) && jsrt.Truthy(have) &&
						jsrt.Truthy(jsrt.GetPath(result, "content", ct)) && jsrt.Truthy(jsrt.GetPath(result, "content", ct, "schema")) && jsrt.Truthy(add) {
						asObj(have).Assign(asObj(add))
						schema := asObj(jsrt.GetPath(rb, "content", ct, "schema"))
						req1, _ := schema.Value("required").([]any)
						req2, _ := jsrt.GetPath(result, "content", ct, "schema", "required").([]any)
						req := append(append([]any{}, req1...), req2...)
						schema.Set("required", req)
						if len(req) == 0 {
							schema.Delete("required")
						}
						merged = true
						break
					}
				}
				if !merged {
					rb.Assign(result)
					if !jsrt.Truthy(rb.Value("x-s2o-name")) {
						if r := jsrt.Get(rb, "schema.$ref"); jsrt.Truthy(rb.Value("schema")) && jsrt.Truthy(r) {
							rb.Set("x-s2o-name", strings.Join(strings.Split(decodeURIComponentJS(strings.Replace(jsrt.ToString(r), "#/components/schemas/", "", 1)), "/"), ""))
						} else if id := op.Value("operationId"); jsrt.Truthy(id) {
							rb.Set("x-s2o-name", sanitiseAll(jsrt.ToString(id)))
						}
					}
				}
			}
		}
	}
	if param != nil && !jsrt.Truthy(param.Value("x-s2o-delete")) {
		param.Delete("type")
		for _, p := range parameterTypeProperties {
			param.Delete(p)
		}
		if param.Value("in") == "path" && param.Value("required") != true {
			param.Set("required", true)
		}
	}
	return op
}

func (c *s2o) processResponse(v any, op *jsonv.Object) {
	response := asObj(v)
	if response == nil {
		return
	}
	if ref, ok := response.Value("$ref").(string); ok && ref != "" {
		if strings.Contains(ref, "#/definitions/") {
			response.Set("x-s2o-warning", "definition used as response: "+ref)
		} else if strings.HasPrefix(ref, "#/responses/") {
			response.Set("$ref", "#/components/responses/"+sanitise(decodeURIComponentJS(strings.Replace(ref, "#/responses/", "", 1))))
		}
		return
	}
	if d := response.Value("description"); jsrt.IsNil(d) || d == "" {
		response.Set("description", "")
	}
	if s := response.Value("schema"); !jsrt.IsUndef(s) {
		fixUpSchema(s)
		if r, ok := jsrt.Prop(s, "$ref").(string); ok && strings.HasPrefix(r, "#/responses/") {
			setProp(s, "$ref", "#/components/responses/"+sanitise(decodeURIComponentJS(strings.Replace(r, "#/responses/", "", 1))))
		}
		if op != nil {
			if p, ok := op.Value("produces").(string); ok {
				op.Set("produces", []any{p})
			}
		}
		if p := c.openapi.Value("produces"); jsrt.Truthy(p) {
			if _, ok := p.([]any); !ok {
				c.openapi.Delete("produces")
			}
		}
		var producesV any
		if op != nil && jsrt.Truthy(op.Value("produces")) {
			producesV = op.Value("produces")
		} else if jsrt.Truthy(c.openapi.Value("produces")) {
			producesV = c.openapi.Value("produces")
		}
		pl, _ := producesV.([]any)
		produces := uniqueOnly(pl)
		if len(produces) == 0 {
			produces = append(produces, "*/*")
		}
		content := jsonv.NewObject()
		response.Set("content", content)
		for _, mtV := range produces {
			mt := jsrt.ToString(mtV)
			media := jsonv.NewObject()
			content.Set(mt, media)
			media.Set("schema", cloneJSON(s))
			if ex := response.Value("examples"); jsrt.Truthy(ex) && !jsrt.IsUndef(jsrt.Prop(ex, mt)) && jsrt.Truthy(jsrt.Prop(ex, mt)) {
				example := jsonv.NewObject()
				example.Set("value", jsrt.Prop(ex, mt))
				exs := jsonv.NewObject()
				exs.Set("response", example)
				media.Set("examples", exs)
				asObj(ex).Delete(mt)
			}
			if jsrt.Prop(media.Value("schema"), "type") == "file" {
				fs := jsonv.NewObject()
				fs.Set("type", "string")
				fs.Set("format", "binary")
				media.Set("schema", fs)
			}
		}
		response.Delete("schema")
	}
	if ex := response.Value("examples"); jsrt.Truthy(ex) {
		for _, mt := range jsrt.Keys(ex) {
			content := asObj(response.Value("content"))
			if content == nil {
				content = jsonv.NewObject()
				response.Set("content", content)
			}
			media := asObj(content.Value(mt))
			if media == nil {
				media = jsonv.NewObject()
				content.Set(mt, media)
			}
			r := jsonv.NewObject()
			r.Set("value", jsrt.Prop(ex, mt))
			exs := jsonv.NewObject()
			exs.Set("response", r)
			media.Set("examples", exs)
		}
	}
	response.Delete("examples")
	if h := response.Value("headers"); jsrt.Truthy(h) {
		for _, name := range jsrt.Keys(h) {
			if js.ToLower(name) == "status code" {
				asObj(h).Delete(name)
			} else {
				processHeader(jsrt.Prop(h, name))
			}
		}
	}
}

func (c *s2o) processPaths(container *jsonv.Object, containerName string, cache *rbCache) {
	openapi := c.openapi
	for _, p := range container.Keys() {
		path := asObj(container.Value(p))
		if path != nil {
			if t := asObj(path.Value("x-trace")); t != nil {
				path.Set("trace", t)
				path.Delete("x-trace")
			}
			if s, ok := path.Value("x-summary").(string); ok && s != "" {
				path.Set("summary", s)
				path.Delete("x-summary")
			}
			if s, ok := path.Value("x-description").(string); ok && s != "" {
				path.Set("description", s)
				path.Delete("x-description")
			}
			if s, ok := path.Value("x-servers").([]any); ok {
				path.Set("servers", s)
				path.Delete("x-servers")
			}
		}
		for _, method := range jsrt.Keys(path) {
			if !jsrt.IncludesString(s2oHTTPMethods, method) && method != "x-amazon-apigateway-any-method" {
				continue
			}
			opV := path.Value(method)
			op := asObj(opV)
			if op != nil {
				if params, ok := op.Value("parameters").([]any); ok && jsrt.Truthy(op.Value("parameters")) {
					if pathParams := path.Value("parameters"); jsrt.Truthy(pathParams) {
						for _, paramV := range iterValues(pathParams) {
							param := paramV
							if r, ok := jsrt.Prop(param, "$ref").(string); ok {
								fixParamRef(asObj(param))
								_ = r
								param = jptr(openapi, jsrt.ToString(jsrt.Prop(param, "$ref")), nil, false)
							}
							found := false
							for _, e := range params {
								if jsrt.StrictEqual(jsrt.Prop(e, "name"), jsrt.Prop(param, "name")) && jsrt.StrictEqual(jsrt.Prop(e, "in"), jsrt.Prop(param, "in")) {
									found = true
									break
								}
							}
							in := jsrt.Prop(param, "in")
							if !found && (in == "formData" || in == "body" || jsrt.Prop(param, "type") == "file") {
								op = c.processParameter(param, op, path, method, p)
							}
						}
					}
					for _, param := range iterValues(op.Value("parameters")) {
						op = c.processParameter(param, op, path, method, method+":"+p)
					}
					if ps, ok := op.Value("parameters").([]any); ok {
						var kept []any
						for _, v := range ps {
							if jsrt.Truthy(v) && !jsrt.Truthy(jsrt.Prop(v, "x-s2o-delete")) {
								kept = append(kept, v)
							}
						}
						if kept == nil {
							kept = []any{}
						}
						op.Set("parameters", kept)
					}
				}
				if s := op.Value("security"); jsrt.Truthy(s) {
					processSecurity(s)
				}
			}
			if jsrt.TypeOf(opV) == "object" && op != nil {
				if !jsrt.Truthy(op.Value("responses")) {
					d := jsonv.NewObject()
					d.Set("description", "Default response")
					r := jsonv.NewObject()
					r.Set("default", d)
					op.Set("responses", r)
				}
				responses := op.Value("responses")
				for _, r := range jsrt.Keys(responses) {
					c.processResponse(jsrt.Prop(responses, r), op)
				}
			}
			if op != nil {
				if s, ok := op.Value("x-servers").([]any); ok {
					op.Set("servers", s)
					op.Delete("x-servers")
				}
				op.Delete("consumes")
				op.Delete("produces")
				op.Delete("schemes")
				if ps, ok := op.Value("parameters").([]any); ok && len(ps) == 0 {
					op.Delete("parameters")
				}
				if rb := op.Value("requestBody"); jsrt.Truthy(rb) {
					var effective string
					if id := op.Value("operationId"); jsrt.Truthy(id) {
						effective = sanitiseAll(jsrt.ToString(id))
					} else {
						effective = toCamelCase(sanitiseAll(method + p))
					}
					name := jsrt.ToString(jsrt.Prop(rb, "x-s2o-name"))
					if !jsrt.Truthy(jsrt.Prop(rb, "x-s2o-name")) {
						name = effective
					}
					rbName := sanitise(name)
					asObj(rb).Delete("x-s2o-name")
					s, _ := jsonv.Stringify(rb)
					h := hashString(s)
					if _, ok := cache.entries[h]; !ok {
						cache.put(h, &rbEntry{name: rbName, body: rb})
					}
					ptr := "#/" + containerName + "/" + encodeURIComponentJS(jpescape(p)) + "/" + method + "/requestBody"
					cache.entries[h].refs = append(cache.entries[h].refs, ptr)
				}
			}
		}
		if path != nil {
			if pp := path.Value("parameters"); jsrt.Truthy(pp) {
				for _, k := range jsrt.Keys(pp) {
					c.processParameter(jsrt.Prop(pp, k), nil, path, "", p)
				}
				if arr, ok := pp.([]any); ok {
					var kept []any
					for _, v := range arr {
						if jsrt.Truthy(v) && !jsrt.Truthy(jsrt.Prop(v, "x-s2o-delete")) {
							kept = append(kept, v)
						}
					}
					if kept == nil {
						kept = []any{}
					}
					path.Set("parameters", kept)
				}
			}
		}
	}
}
