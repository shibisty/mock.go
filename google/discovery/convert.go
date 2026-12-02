// Package discovery converts Google API Discovery documents to OpenAPI 3.0. It is a port
// of APIs-guru's google-discovery-to-swagger (master 289cd4b, the converter behind the
// googleapis.com specifications of APIs.guru's openapi-directory), with its strict mode on:
// the same document, key for key and byte for byte when written with
// JSON.stringify(openapi, null, 2), and the same errors for the documents it rejects.
//
// Like the original, it keeps only what OpenAPI 3.0 says easily: paths with their
// parameters (the global ones by reference), request bodies, one "200" response with its
// schema, OAuth 2 scopes, and the schemas (JSON Schema draft 3 rewritten as draft 4).
// Media download, subscriptions and API keys are not described.
package discovery

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"mock/internal/jsonv"
)

// Error is an error the original converter throws (an AssertionError or a TypeError).
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

func fail(format string, args ...any) *Error { return &Error{Message: fmt.Sprintf(format, args...)} }

// check is assert.ok.
func check(ok bool, message string) {
	if !ok {
		panic(&Error{Message: message})
	}
}

type undefined = jsonv.Undefined

var undef any = jsonv.Undefined{}

// Converter converts documents one after another. Like the module it ports, it
// remembers how it renamed global parameters ("$.xgafv" → "_.xgafv") across documents.
type Converter struct {
	paramMap map[string]string
}

// NewConverter returns a Converter.
func NewConverter() *Converter { return &Converter{paramMap: map[string]string{}} }

// Convert converts a Discovery document (JSON) to an OpenAPI 3.0 document, as JSON with a
// 2-space indent.
func Convert(doc []byte) ([]byte, error) { return NewConverter().ConvertJSON(doc) }

// ConvertJSON converts a Discovery document (JSON) to an OpenAPI 3.0 document, as JSON
// with a 2-space indent.
func (c *Converter) ConvertJSON(doc []byte) ([]byte, error) {
	v, err := jsonv.Parse(string(doc))
	if err != nil {
		return nil, err
	}
	out, err := c.ConvertValue(v)
	if err != nil {
		return nil, err
	}
	s, _ := jsonv.StringifyIndent(out, "  ")
	return []byte(s), nil
}

// ConvertValue converts a parsed Discovery document (a jsonv value; it is not changed).
func (c *Converter) ConvertValue(data any) (out *jsonv.Object, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*Error)
			if !ok {
				panic(r)
			}
			out, err = nil, e
		}
	}()
	return c.convert(data), nil
}

// get is data.key for any value: undefined for primitives and missing keys.
func get(v any, key string) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Value(key)
	case nil:
		panic(fail("Cannot read properties of null (reading '%s')", key))
	case undefined:
		panic(fail("Cannot read properties of undefined (reading '%s')", key))
	case []any:
		if key == "length" {
			return float64(len(x))
		}
	case string:
		if key == "length" {
			return float64(len(utf16.Encode([]rune(x))))
		}
	}
	return undef
}

// has is the in operator.
func has(v any, key string) bool {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Has(key)
	case []any:
		if i, err := strconv.Atoi(key); err == nil && i >= 0 && strconv.Itoa(i) == key {
			return i < len(x)
		}
		return key == "length"
	}
	panic(fail("Cannot use 'in' operator to search for '%s' in %s", key, jsonv.ToString(v)))
}

func typeOf(v any) string {
	switch t := jsonv.TypeOf(v); t {
	case "null", "array":
		return "object"
	default:
		return t
	}
}

func (c *Converter) convert(data any) *jsonv.Object {
	check(!jsonv.IsUndefined(getSafe(data, "discoveryVersion")), "discoveryVersion is undefined")
	check(looseEqual(get(data, "discoveryVersion"), "v1"), "GDD version is not 'v1'")
	check(looseEqual(get(data, "protocol"), "rest"), "Protocol is not 'rest'")

	data = sortObject(data)

	rootURL := ""
	if r := get(data, "rootUrl"); jsonv.Truthy(r) {
		rootURL = jsonv.ToString(r)
	}
	scheme, host := uriParts(rootURL)
	var globalRefs []any
	globals := c.processGlobalParameters(get(data, "parameters"), &globalRefs)

	info := jsonv.FromPairs(
		jsonv.Pair{Key: "title", Value: get(data, "title")},
		jsonv.Pair{Key: "description", Value: get(data, "description")},
		jsonv.Pair{Key: "contact", Value: jsonv.FromPairs(
			jsonv.Pair{Key: "name", Value: get(data, "ownerName")},
			jsonv.Pair{Key: "url", Value: "https://" + jsonv.ToString(get(data, "ownerDomain"))},
		)},
		jsonv.Pair{Key: "version", Value: get(data, "version")},
		jsonv.Pair{Key: "license", Value: jsonv.FromPairs(
			jsonv.Pair{Key: "name", Value: "Creative Commons Attribution 3.0"},
			jsonv.Pair{Key: "url", Value: "http://creativecommons.org/licenses/by/3.0/"},
		)},
		jsonv.Pair{Key: "termsOfService", Value: "https://developers.google.com/terms/"},
	)
	servicePath := get(data, "servicePath")
	sp, ok := servicePath.(string)
	if !ok {
		if jsonv.Nullish(servicePath) {
			get(servicePath, "replace")
		}
		panic(fail("data.servicePath.replace is not a function"))
	}
	server := jsonv.FromPairs(jsonv.Pair{Key: "url", Value: scheme + "://" + host + "/" + replaceFirstSlash(sp)})
	components := jsonv.NewObject()
	components.Set("schemas", processDefinitions(get(data, "schemas")))
	components.Set("parameters", globals)
	components.Set("securitySchemes", processAuth(get(data, "auth")))

	swagger := jsonv.FromPairs(
		jsonv.Pair{Key: "openapi", Value: "3.0.0"},
		jsonv.Pair{Key: "info", Value: info},
		jsonv.Pair{Key: "servers", Value: []any{server}},
		jsonv.Pair{Key: "components", Value: components},
	)
	paths, tags := processResource(data, globalRefs)
	swagger.Set("paths", paths)
	swagger.Set("tags", tags)

	if link := get(data, "documentationLink"); jsonv.Truthy(link) {
		s, ok := link.(string)
		if !ok {
			panic(fail("data.documentationLink.trim is not a function"))
		}
		swagger.Set("externalDocs", jsonv.FromPairs(jsonv.Pair{Key: "url", Value: jsTrim(s)}))
	}

	removeUndefined(swagger)

	seen := map[string]bool{}
	if p, ok := swagger.Value("paths").(*jsonv.Object); ok {
		for _, key := range p.Keys() {
			n := 0
			template := pathParam.ReplaceAllStringFunc(key, func(string) string {
				s := "{" + strconv.Itoa(n) + "}"
				n++
				return s
			})
			if seen[template] {
				swagger.Set("x-hasEquivalentPaths", true)
			}
			seen[template] = true
		}
	}
	return swagger
}

var pathParam = regexp.MustCompile(`\{(.+?)\}`)

// getSafe is data.key where data may be a primitive (checkFormat).
func getSafe(v any, key string) any {
	if jsonv.Nullish(v) {
		get(v, key)
	}
	return get(v, key)
}

// looseEqual is == between a value and a string.
func looseEqual(v any, s string) bool {
	switch x := v.(type) {
	case string:
		return x == s
	case float64:
		return x == jsonv.StringToNumber(s)
	case bool:
		n := 0.0
		if x {
			n = 1
		}
		return n == jsonv.StringToNumber(s)
	case []any, *jsonv.Object:
		return jsonv.ToString(v) == s
	}
	return false
}

// replaceFirstSlash is s.replace(/^\/|\/$/, ”): the leading slash, or else a trailing one.
func replaceFirstSlash(s string) string {
	if strings.HasPrefix(s, "/") {
		return s[1:]
	}
	return strings.TrimSuffix(s, "/")
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, isJSSpace)
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

// uriParts is URI(s).scheme() and .host() (urijs): the protocol, and the host name with
// the port.
func uriParts(s string) (scheme, host string) {
	if m := regexp.MustCompile(`^([^:/?#]+):`).FindStringSubmatch(s); m != nil &&
		regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9.+-]*$`).MatchString(m[1]) {
		scheme = m[1]
		s = s[len(m[0]):]
	}
	if !strings.HasPrefix(s, "//") {
		return scheme, ""
	}
	s = s[2:]
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		s = s[i+1:]
	}
	return scheme, s
}

// sortObject is deep-sort-object: plain objects get their keys sorted with
// localeCompare, recursively (into new objects).
func sortObject(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = sortObject(e)
		}
		return out
	case *jsonv.Object:
		keys := append([]string(nil), x.Keys()...)
		sort.SliceStable(keys, func(i, j int) bool { return localeCompare(keys[i], keys[j]) < 0 })
		out := jsonv.NewObject()
		for _, k := range keys {
			out.Set(k, sortObject(x.Value(k)))
		}
		return out
	}
	return v
}

func processAuth(auth any) any {
	if jsonv.IsUndefined(auth) {
		return undef
	}
	keys := objectKeys(auth)
	check(len(keys) == 1, "auth section does not exist")
	check(keys[0] == "oauth2", "auth type not supported")
	scopes := func() *jsonv.Object {
		out := jsonv.NewObject()
		s := get(get(auth, "oauth2"), "scopes")
		for _, k := range eachKeys(s) {
			v := eachValue(s, k)
			if jsonv.Nullish(v) {
				out.Set(k, undef)
			} else {
				out.Set(k, get(v, "description"))
			}
		}
		return out
	}
	return jsonv.FromPairs(
		jsonv.Pair{Key: "Oauth2", Value: jsonv.FromPairs(
			jsonv.Pair{Key: "type", Value: "oauth2"},
			jsonv.Pair{Key: "description", Value: "Oauth 2.0 implicit authentication"},
			jsonv.Pair{Key: "flows", Value: jsonv.FromPairs(jsonv.Pair{Key: "implicit", Value: jsonv.FromPairs(
				jsonv.Pair{Key: "authorizationUrl", Value: "https://accounts.google.com/o/oauth2/auth"},
				jsonv.Pair{Key: "scopes", Value: scopes()},
			)})},
		)},
		jsonv.Pair{Key: "Oauth2c", Value: jsonv.FromPairs(
			jsonv.Pair{Key: "type", Value: "oauth2"},
			jsonv.Pair{Key: "description", Value: "Oauth 2.0 authorizationCode authentication"},
			jsonv.Pair{Key: "flows", Value: jsonv.FromPairs(jsonv.Pair{Key: "authorizationCode", Value: jsonv.FromPairs(
				jsonv.Pair{Key: "authorizationUrl", Value: "https://accounts.google.com/o/oauth2/auth"},
				jsonv.Pair{Key: "tokenUrl", Value: "https://accounts.google.com/o/oauth2/token"},
				jsonv.Pair{Key: "scopes", Value: scopes()},
			)})},
		)},
	)
}

// objectKeys is Object.keys.
func objectKeys(v any) []string {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Keys()
	case []any:
		out := make([]string, len(x))
		for i := range x {
			out[i] = strconv.Itoa(i)
		}
		return out
	case string:
		n := len(utf16.Encode([]rune(x)))
		out := make([]string, n)
		for i := range out {
			out[i] = strconv.Itoa(i)
		}
		return out
	case nil, undefined:
		panic(fail("Cannot convert undefined or null to object"))
	}
	return nil
}

// eachKeys are the keys _.each visits (objects and arrays; nothing for primitives).
func eachKeys(v any) []string {
	switch v.(type) {
	case *jsonv.Object, []any:
		return append([]string(nil), objectKeys(v)...)
	}
	return nil
}

func eachValue(v any, k string) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Value(k)
	case []any:
		i, _ := strconv.Atoi(k)
		if i < len(x) {
			return x[i]
		}
	}
	return undef
}

// sanitise renames a global parameter for its components key (the cache is keyed by the
// partly renamed name, as in the original).
func (c *Converter) sanitise(s string) string {
	if v, ok := c.paramMap[s]; ok && v != "" {
		return v
	}
	s = strings.Replace(s, "[]", "Array", 1)
	parts := strings.Split(s, "/")
	parts[0] = notParamChars.ReplaceAllString(parts[0], "_")
	c.paramMap[s] = strings.Join(parts, "/")
	return c.paramMap[s]
}

var notParamChars = regexp.MustCompile(`[^A-Za-z0-9_\-\.]+|\s+`)

func (c *Converter) processGlobalParameters(parameters any, refs *[]any) *jsonv.Object {
	out := jsonv.NewObject()
	for _, name := range eachKeys(parameters) {
		newName := c.sanitise(name)
		out.Set(newName, processParameter(name, eachValue(parameters, name)))
		*refs = append(*refs, jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: "#/components/parameters/" + newName}))
	}
	return out
}

func fixRef(ref any) any {
	s, ok := ref.(string)
	if !ok {
		panic(fail("ref.indexOf is not a function"))
	}
	if !strings.Contains(s, ".json") {
		return "#/components/schemas/" + s
	}
	return s
}

func applyOnProperty(schema any, name, typ string, cb func(any) any) {
	jpApply(schema, name, func(v any) any {
		if typeOf(v) != typ {
			return v
		}
		return cb(v)
	})
}

func processDefinitions(schemas any) any {
	if jsonv.IsUndefined(schemas) {
		return undef
	}
	schemas = jsonCompatV4(schemas)
	applyOnProperty(schemas, "$ref", "string", fixRef)
	applyOnProperty(schemas, "id", "string", func(any) any { return undef })
	applyOnProperty(schemas, "enumDescriptions", "object", func(v any) any {
		if _, ok := v.([]any); ok {
			return undef
		}
		return v
	})
	applyOnProperty(schemas, "annotations", "object", func(v any) any {
		keys := objectKeys(v)
		if len(keys) == 1 && keys[0] == "required" {
			if _, ok := get(v, "required").([]any); ok {
				return undef
			}
		}
		return v
	})
	convertInt := func(v any) any {
		if s, ok := v.(string); ok {
			return parseInt(s)
		}
		return v
	}
	jpApply(schemas, "minimum", convertInt)
	jpApply(schemas, "maximum", convertInt)

	for _, k := range eachKeys(schemas) {
		traverse(eachValue(schemas, k), func(t *walkState) {
			value := t.node
			if typeOf(value) != "object" || !has(value, "default") {
				return
			}
			o, ok := value.(*jsonv.Object)
			if !ok {
				return
			}
			def := o.Value("default")
			if s, isStr := def.(string); isStr {
				switch o.Value("type") {
				case "boolean":
					o.Set("default", s == "true")
				case "integer":
					o.Set("default", parseInt(s))
				}
			}
			o.Set("default", processDefault(o))
		})
	}
	return schemas
}

// parseInt is parseInt(s, 10).
func parseInt(s string) float64 {
	s = strings.TrimLeftFunc(s, isJSSpace)
	neg := false
	if s != "" && (s[0] == '+' || s[0] == '-') {
		neg = s[0] == '-'
		s = s[1:]
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:i], 64)
	if neg {
		f = -f
	}
	return f
}

func pcompID(e any) string {
	if o, ok := e.(*jsonv.Object); ok {
		return jsonv.ToString(o.Value("$ref")) + "\t" + jsonv.ToString(o.Value("name")) + "\t" + jsonv.ToString(o.Value("in"))
	}
	if e == nil {
		get(e, "$ref")
	}
	return "undefined\tundefined\tundefined"
}

// uniqWith is _.uniqWith(list, pcomp).
func uniqWith(list []any) []any {
	out := []any{}
	seen := map[string]bool{}
	for _, e := range list {
		id := pcompID(e)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, e)
	}
	return out
}

func processResource(data any, globalRefs []any) (*jsonv.Object, []any) {
	var tags []any
	tagNames := map[string]bool{}
	paths := processMethodList(data)
	if has(data, "resources") {
		resources := get(data, "resources")
		for _, name := range eachKeys(resources) {
			sub := processSubResource(eachValue(resources, name))
			for _, p := range sub.Keys() {
				if !tagNames[name] {
					tagNames[name] = true
					tags = append(tags, jsonv.FromPairs(jsonv.Pair{Key: "name", Value: name}))
				}
				item := sub.Value(p)
				for _, m := range eachKeys(item) {
					if op, ok := eachValue(item, m).(*jsonv.Object); ok {
						op.Set("tags", []any{name})
					}
				}
			}
			paths = merge(paths, sub).(*jsonv.Object)
		}
	}
	// Strict mode: "{+name}" becomes "{name}"; for-in visits the keys there were.
	for _, p := range append([]string(nil), paths.Keys()...) {
		if !paths.Has(p) {
			continue
		}
		newP := strings.ReplaceAll(p, "{+", "{")
		if newP != p {
			paths.Set(newP, paths.Value(p))
			paths.Delete(p)
		}
	}
	for _, p := range paths.Keys() {
		if item, ok := paths.Value(p).(*jsonv.Object); ok {
			item.Set("parameters", uniqWith(jsonv.DeepCopy(append([]any{}, globalRefs...)).([]any)))
		}
	}
	if tags == nil {
		tags = []any{}
	}
	return paths, tags
}

func processMethodList(data any) *jsonv.Object {
	paths := jsonv.NewObject()
	if !has(data, "methods") {
		return paths
	}
	methods := get(data, "methods")
	for _, key := range forInKeys(methods) {
		method := eachValue(methods, key)
		hm, ok := get(method, "httpMethod").(string)
		if !ok {
			get(get(method, "httpMethod"), "toLowerCase")
			panic(fail("method.httpMethod.toLowerCase is not a function"))
		}
		httpMethod := strings.ToLower(hm)
		path := get(method, "path")
		ps, ok := path.(string)
		if !ok {
			get(path, "0")
			panic(fail("path must be a string"))
		}
		if !strings.HasPrefix(ps, "/") {
			ps = "/" + ps
		}
		if !paths.Has(ps) {
			paths.Set(ps, jsonv.NewObject())
		}
		paths.Value(ps).(*jsonv.Object).Set(httpMethod, processMethod(method))
	}
	return paths
}

// forInKeys are the keys a for-in loop visits.
func forInKeys(v any) []string {
	switch v.(type) {
	case nil, undefined:
		return nil
	}
	return append([]string(nil), objectKeys(v)...)
}

func processSubResource(data any) *jsonv.Object {
	paths := processMethodList(data)
	if !has(data, "resources") {
		return paths
	}
	resources := get(data, "resources")
	for _, name := range eachKeys(resources) {
		paths = merge(paths, processSubResource(eachValue(resources, name))).(*jsonv.Object)
	}
	return paths
}

// glob is MimeLookup.glob with mime-db 1.48.0.
func glob(pattern string) []string {
	if pattern == "*/*" {
		return []string{"application/octet-stream"}
	}
	i := strings.IndexByte(pattern, '/')
	if i == -1 || pattern[i+1:] != "*" {
		return []string{pattern}
	}
	prefix := pattern[:i+1]
	var out []string
	for _, t := range mimeTypes {
		if len(t) >= len(prefix) && t[:i+1] == prefix {
			out = append(out, t)
		}
	}
	return out
}

func convertMime(list any) []string {
	var out []string
	seen := map[string]bool{}
	for _, k := range eachKeys(list) {
		p, ok := eachValue(list, k).(string)
		if !ok {
			panic(fail("pattern.indexOf is not a function"))
		}
		for _, name := range glob(p) {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	return out
}

func processMethod(method any) *jsonv.Object {
	response := jsonv.FromPairs(jsonv.Pair{Key: "description", Value: "Successful response"})
	responses := jsonv.NewObject()
	responses.Set("200", response)
	op := jsonv.FromPairs(
		jsonv.Pair{Key: "description", Value: get(method, "description")},
		jsonv.Pair{Key: "operationId", Value: get(method, "id")},
		jsonv.Pair{Key: "responses", Value: responses},
	)
	consumes := []string{"application/json"}
	if jsonv.Truthy(get(method, "supportsMediaUpload")) {
		consumes = convertMime(get(get(method, "mediaUpload"), "accept"))
	}
	params := processParameterList(method)
	if has(method, "request") {
		content := jsonv.NewObject()
		op.Set("requestBody", jsonv.FromPairs(jsonv.Pair{Key: "content", Value: content}))
		for _, mt := range consumes {
			content.Set(mt, jsonv.FromPairs(jsonv.Pair{Key: "schema", Value: processSchemaRef(get(method, "request"))}))
		}
	}
	params = uniqWith(params)
	if len(params) > 0 {
		op.Set("parameters", params)
	}
	if has(method, "response") {
		response.Set("content", jsonv.FromPairs(jsonv.Pair{Key: "application/json", Value: jsonv.FromPairs(
			jsonv.Pair{Key: "schema", Value: processSchemaRef(get(method, "response"))})}))
	}
	if has(method, "scopes") {
		scopes := get(method, "scopes")
		security := []any{}
		for _, k := range eachKeys(scopes) {
			s := eachValue(scopes, k)
			security = append(security, jsonv.FromPairs(
				jsonv.Pair{Key: "Oauth2", Value: []any{s}},
				jsonv.Pair{Key: "Oauth2c", Value: []any{s}},
			))
		}
		op.Set("security", security)
	}
	return op
}

func processSchemaRef(data any) *jsonv.Object {
	check(has(data, "$ref"), "schema reference does not contain $ref")
	return jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: fixRef(get(data, "$ref"))})
}

func processParameterList(method any) []any {
	parameters := get(method, "parameters")
	if !jsonv.Truthy(parameters) {
		parameters = []any{}
	}
	order := get(method, "parameterOrder")
	if !jsonv.Truthy(order) {
		order = []any{}
	}
	var names []string
	seen := map[string]bool{}
	for _, k := range eachKeys(order) {
		n := jsonv.ToString(eachValue(order, k))
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	var first []any
	for _, name := range names {
		p := eachValue(parameters, name)
		if _, isArr := parameters.([]any); isArr {
			p = undef
		}
		check(jsonv.Truthy(p), "Undefined param used inside 'parameterOrder': "+name)
		first = append(first, processParameter(name, p))
	}
	var rest []any
	for _, name := range eachKeys(parameters) {
		if seen[name] {
			continue
		}
		rest = append(rest, processParameter(name, eachValue(parameters, name)))
	}
	sort.SliceStable(rest, func(i, j int) bool {
		return jsonv.ToString(get(rest[i], "name")) < jsonv.ToString(get(rest[j], "name"))
	})
	return uniqWith(append(first, rest...))
}

func processParameter(name string, param any) *jsonv.Object {
	check(!has(param, "$ref"), "parameter cannot contain $ref: "+jsonv.ToString(param))
	loc := get(param, "location")
	check(loc == "query" || loc == "path", "parameter type must be 'query' or 'path'")
	typ := get(param, "type")
	check(typ == "string" || typ == "number" || typ == "integer" || typ == "boolean", "type specified not supported")
	check(!has(param, "properties"), "parameters cannot contain properties")
	check(!has(param, "additionalProperties"), "parameters cannot contain additionalProperties")
	check(!has(param, "annotations"), "properties cannot contain annotations")

	schema := jsonv.NewObject()
	out := jsonv.FromPairs(
		jsonv.Pair{Key: "name", Value: name},
		jsonv.Pair{Key: "in", Value: loc},
		jsonv.Pair{Key: "description", Value: get(param, "description")},
		jsonv.Pair{Key: "required", Value: get(param, "required")},
		jsonv.Pair{Key: "schema", Value: schema},
	)
	if jsonv.Truthy(get(param, "repeated")) {
		schema.Set("type", "array")
		schema.Set("items", processType(param))
		if loc == "path" {
			out.Set("style", "simple")
			out.Set("explode", false)
		} else {
			out.Set("style", "form")
			out.Set("explode", true)
		}
	} else {
		schema.Assign(processType(param))
	}
	schema.Set("default", processDefault(schema))
	return out
}

func processType(t any) *jsonv.Object {
	bound := func(k string) any {
		v := get(t, k)
		if !jsonv.Truthy(v) {
			return undef
		}
		return parseInt(jsonv.ToString(v))
	}
	return jsonv.FromPairs(
		jsonv.Pair{Key: "type", Value: get(t, "type")},
		jsonv.Pair{Key: "enum", Value: get(t, "enum")},
		jsonv.Pair{Key: "minimum", Value: bound("minimum")},
		jsonv.Pair{Key: "maximum", Value: bound("maximum")},
	)
}

var defaultTypes = map[string]string{"number": "number", "integer": "number", "boolean": "boolean", "string": "string", "object": "object"}

func processDefault(param *jsonv.Object) any {
	if !param.Has("default") {
		return undef
	}
	typ := param.Value("type")
	if t := typeOf(typ); t == "object" || t == "undefined" {
		return undef
	}
	def := param.Value("default")
	want, ok := "", false
	if s, isStr := typ.(string); isStr {
		want, ok = defaultTypes[s]
	}
	check(ok && want == typeOf(def), fmt.Sprintf("default mismatch. %s and %s", jsonv.ToString(typ), typeOf(def)))
	if param.Has("enum") {
		enum := param.Value("enum")
		list, isArr := enum.([]any)
		if !isArr {
			panic(fail("param.enum.indexOf is not a function"))
		}
		for _, e := range list {
			if strictEqual(e, def) {
				return def
			}
		}
		s, isStr := def.(string)
		if !isStr {
			panic(fail("param.default.toLowerCase is not a function"))
		}
		lower := utf16.Encode([]rune(strings.ToLower(s)))
		var candidate any = undef
		for _, e := range list {
			v, isStr := e.(string)
			var tail []uint16
			if isStr {
				n := len(utf16.Encode([]rune(v)))
				tail = lower
				if n > 0 && n <= len(lower) {
					tail = lower[len(lower)-n:]
				}
			}
			if isStr && string(utf16.Decode(tail)) == v {
				check(jsonv.IsUndefined(candidate), "unable to derive default")
				candidate = v
			}
		}
		return candidate
	}
	return def
}

func removeUndefined(obj *jsonv.Object) {
	traverse(obj, func(t *walkState) {
		if jsonv.IsUndefined(t.node) {
			t.remove()
		}
		if t.key == "parameters" {
			if list, ok := t.node.([]any); ok {
				t.update(uniqWith(list))
			}
		}
	})
}

// strictEqual is ===.
func strictEqual(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && x == y
	case string, bool, nil, undefined:
		return a == b
	case *jsonv.Object:
		y, ok := b.(*jsonv.Object)
		return ok && x == y
	}
	return false
}
