package o2p

import (
	"regexp"
	"strings"

	"mock/internal/js"
	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
	"mock/postman/internal/mergeallof"
)

// The schema resolution of libV2/CollectionGeneration/schemaUtils.js.

const (
	conversion      = "conversion"
	refStackLimit   = 30
	errTooManyLevel = "<Error: Too many levels of nesting to fake this schema>"
)

var supportedFormats = []string{
	"date", "time", "date-time", "uri", "uri-reference", "uri-template", "email", "hostname",
	"ipv4", "ipv6", "regex", "uuid", "uid", "binary", "json-pointer", "base64", "int64", "int32",
	"float", "double", "url", "http-status-code", "byte", "password",
}

var propertiesToAssignOnCascade = []string{"type", "nullable", "properties"}

func valueObj(s string) *jsonv.Object {
	o := jsonv.NewObject()
	o.Set("value", s)
	return o
}

func (ctx *context) refStackLimit() int {
	if ctx.opts.StackLimit > refStackLimit {
		return ctx.opts.StackLimit
	}
	return refStackLimit
}

// getEscaped is _getEscaped(rootObject, pathArray).
func getEscaped(root any, path []string) any {
	for _, k := range path {
		if jsrt.IsUndef(root) {
			return jsrt.Undefined
		}
		if root == nil {
			jsrt.Throw("TypeError", "Cannot read properties of null (reading '"+k+"')")
		}
		root = jsrt.Prop(root, k)
	}
	return root
}

func decodeRefParts(ref string) []string {
	parts := strings.Split(ref, "/")[1:]
	out := make([]string, len(parts))
	for i, p := range parts {
		p = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
		dec, err := js.DecodeURIComponent(js.S(p))
		if err != nil {
			jsrt.Throw("URIError", "URI malformed")
		}
		out[i] = dec.String()
	}
	return out
}

// resolveRefFromSchema is resolveRefFromSchema(context, $ref, stackDepth, seenRef).
func (ctx *context) resolveRefFromSchema(ref string, depth int, seen map[string]bool) any {
	if depth >= ctx.refStackLimit() {
		return valueObj(errTooManyLevel)
	}
	depth++
	if e, ok := ctx.schemaCache[ref]; ok {
		ctx.mergeReadWrite(e.readOnly, e.writeOnly, "")
		return e.schema
	}
	split := strings.Split(ref, "/")
	if len(split) < 4 {
		return valueObj("reference " + ref + " not found in the OpenAPI spec")
	}
	resolved := getEscaped(ctx.specComponents, decodeRefParts(ref))
	if jsrt.IsUndef(resolved) {
		return valueObj("reference " + ref + " not found in the OpenAPI spec")
	}
	if inner := jsrt.Get(resolved, "$ref"); jsrt.Truthy(inner) {
		branch := map[string]bool{}
		for k := range seen {
			branch[k] = true
		}
		branch[ref] = true
		innerRef := jsrt.ToString(inner)
		if branch[innerRef] {
			return valueObj("<Circular reference to " + innerRef + " detected>")
		}
		return ctx.resolveRefFromSchema(innerRef, depth, branch)
	}
	return resolved
}

// resolveRefForExamples is resolveRefForExamples(context, $ref).
func (ctx *context) resolveRefForExamples(ref string, depth int, seen map[string]bool) any {
	if depth >= ctx.refStackLimit() {
		return valueObj(errTooManyLevel)
	}
	depth++
	if e, ok := ctx.schemaCache[ref]; ok {
		ctx.mergeReadWrite(e.readOnly, e.writeOnly, "")
		return e.schema
	}
	split := strings.Split(ref, "/")
	if len(split) < 4 {
		return valueObj("reference " + ref + " not found in the OpenAPI spec")
	}
	resolved := getEscaped(ctx.specComponents, decodeRefParts(ref))
	if jsrt.IsUndef(resolved) {
		return valueObj("reference " + ref + " not found in the OpenAPI spec")
	}
	if jsrt.Has(resolved, "$ref") {
		branch := map[string]bool{}
		for k := range seen {
			branch[k] = true
		}
		branch[ref] = true
		innerRef := jsrt.ToString(jsrt.Prop(resolved, "$ref"))
		if branch[innerRef] {
			return valueObj("<Circular reference to " + innerRef + " detected>")
		}
		return ctx.resolveRefFromSchema(innerRef, depth, branch)
	}
	ctx.schemaCache[ref] = &cacheEntry{schema: resolved, readOnly: jsonv.NewObject(), writeOnly: jsonv.NewObject()}
	return resolved
}

func (ctx *context) resolveExampleData(data any) any {
	if jsrt.Has(data, "$ref") {
		ref := jsrt.Prop(data, "$ref")
		var resolved any
		if s, ok := ref.(string); ok {
			resolved = ctx.resolveRefForExamples(s, 0, nil)
		} else {
			resolved = valueObj("reference " + jsrt.ToString(ref) + " not found in the OpenAPI spec")
		}
		return ctx.resolveExampleData(resolved)
	}
	switch x := data.(type) {
	case *jsonv.Object:
		for _, k := range x.Keys() {
			x.Set(k, ctx.resolveExampleData(x.Value(k)))
		}
	case []any:
		for i, v := range x {
			x[i] = ctx.resolveExampleData(v)
		}
	}
	return data
}

// getExampleData returns the first example of an examples map.
func (ctx *context) getExampleData(exampleObj any) any {
	if !jsrt.Truthy(exampleObj) || jsrt.TypeOf(exampleObj) != "object" {
		return ""
	}
	keys := jsrt.Keys(exampleObj)
	var example any
	if len(keys) > 0 {
		example = jsrt.Prop(exampleObj, keys[0])
	} else {
		example = jsrt.Prop(exampleObj, "undefined")
	}
	if jsrt.Truthy(example) && jsrt.Truthy(jsrt.Prop(example, "$ref")) {
		example = ctx.resolveExampleData(example)
	}
	if v := jsrt.Get(example, "value"); jsrt.Truthy(v) {
		example = ctx.resolveExampleData(jsrt.Prop(example, "value"))
	}
	return example
}

func (ctx *context) mergeReadWrite(readOnly, writeOnly *jsonv.Object, currentPath string) {
	for _, k := range readOnly.Keys() {
		ctx.readOnly.Set(mergeJSONPath(currentPath, k), true)
	}
	for _, k := range writeOnly.Keys() {
		ctx.writeOnly.Set(mergeJSONPath(currentPath, k), true)
	}
}

func (ctx *context) resetReadWrite() {
	ctx.readOnly = jsonv.NewObject()
	ctx.writeOnly = jsonv.NewObject()
}

// json-pointer's parse/compile/escape as utils uses them.

func pointerEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~", "~0"), "/", "~1")
}

func pointerUnescape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "~1", "/"), "~0", "~")
}

func pointerParse(p string) []string {
	if p == "" {
		return nil
	}
	if p[0] != '/' {
		jsrt.Throw("Error", "Invalid JSON pointer: "+p)
	}
	parts := strings.Split(p[1:], "/")
	for i, s := range parts {
		parts[i] = pointerUnescape(s)
	}
	return parts
}

func pointerCompile(parts []string) string {
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString("/" + pointerEscape(p))
	}
	return b.String()
}

// addToJSONPath is utils.addToJsonPath: the properties are escaped, and compile escapes
// them again.
func addToJSONPath(path string, props ...string) string {
	escaped := make([]string, len(props))
	for i, p := range props {
		escaped[i] = pointerEscape(p)
	}
	return pointerCompile(append(pointerParse(path), escaped...))
}

func mergeJSONPath(parent, child string) string {
	return pointerCompile(append(pointerParse(parent), pointerParse(child)...))
}

// getJSONPathArray is utils.getJsonPathArray: parse(unescape(path)).
func getJSONPathArray(path string) []string { return pointerParse(pointerUnescape(path)) }

// resolveAllOfSchema is resolveAllOfSchema for conversion.
func (ctx *context) resolveAllOfSchema(schema *jsonv.Object, stack int, seen map[string]bool, currentPath string) any {
	var result any
	err := jsrt.Catch(func() {
		list := iterValues(schema.Value("allOf"))
		resolved := make([]any, len(list))
		for i, s := range list {
			resolved[i] = ctx.resolveSchemaInner(s, stack, seen, currentPath)
		}
		schema.Set("allOf", resolved)
		result = mergeallof.Merge(schema)
	})
	if err != nil {
		return valueObj("<Error: Could not resolve allOf schema")
	}
	return result
}

// resolveSchemaInner is _resolveSchema(context, schema, stack, CONVERSION, seenRef, currentPath).
func (ctx *context) resolveSchemaInner(schemaV any, stack int, seen map[string]bool, currentPath string) any {
	if !jsrt.Truthy(schemaV) {
		// new Error('Schema is empty'): an object with no enumerable properties
		return jsonv.NewObject()
	}
	if stack >= ctx.refStackLimit() {
		return valueObj(errTooManyLevel)
	}
	stack++
	schema, isObj := schemaV.(*jsonv.Object)
	if !isObj {
		return ctx.resolveNonObject(schemaV)
	}
	composite := schema.Value("anyOf")
	if !jsrt.Truthy(composite) {
		composite = schema.Value("oneOf")
	}
	if jsrt.Truthy(composite) {
		elements := iterValues(composite)
		for _, el := range elements {
			isFullyResolved := jsrt.Get(el, "value") == errTooManyLevel
			if !isFullyResolved {
				continue
			}
			if eo, ok := el.(*jsonv.Object); ok {
				for _, prop := range propertiesToAssignOnCascade {
					if jsrt.IsNil(eo.Value(prop)) && !jsrt.IsNil(schema.Value(prop)) {
						eo.Set(prop, schema.Value(prop))
					}
				}
			}
		}
		if redirect := getDefaultMappingRedirect(schema, isOpenAPI32(ctx.openapi), seen); redirect != "" {
			r := jsonv.NewObject()
			r.Set("$ref", redirect)
			return ctx.resolveSchemaInner(r, stack, seen, currentPath)
		}
		var first any = jsrt.Undefined
		if len(elements) > 0 {
			first = elements[0]
		}
		return ctx.resolveSchemaInner(first, stack, seen, currentPath)
	}
	if jsrt.Truthy(schema.Value("allOf")) {
		return ctx.resolveAllOfSchema(schema, stack, seen, currentPath)
	}
	if refV := schema.Value("$ref"); jsrt.Truthy(refV) {
		ref := jsrt.ToString(refV)
		if seen[ref] {
			return valueObj("<Circular reference to " + ref + " detected>")
		}
		if seen == nil {
			seen = map[string]bool{}
		}
		seen[ref] = true
		defer delete(seen, ref)
		if isOpenAPI32(ctx.openapi) {
			if redirect := getDefaultMappingRedirect(ctx.lookupSchemaInSpecComponents(ref), true, seen); redirect != "" {
				r := jsonv.NewObject()
				r.Set("$ref", redirect)
				return ctx.resolveSchemaInner(r, stack, seen, currentPath)
			}
		}
		if e, ok := ctx.schemaCache[ref]; ok {
			ctx.mergeReadWrite(e.readOnly, e.writeOnly, currentPath)
			return e.schema
		}
		existingRead, existingWrite := ctx.readOnly, ctx.writeOnly
		var resolved any
		if _, isStr := refV.(string); isStr {
			resolved = ctx.resolveRefFromSchema(ref, stack, seen)
		} else {
			resolved = valueObj("reference " + ref + " not found in the OpenAPI spec")
		}
		ctx.resetReadWrite()
		resolved = ctx.resolveSchemaInner(resolved, stack, seen, "")
		ctx.schemaCache[ref] = &cacheEntry{schema: resolved, readOnly: ctx.readOnly, writeOnly: ctx.writeOnly}
		newRead, newWrite := ctx.readOnly, ctx.writeOnly
		ctx.readOnly, ctx.writeOnly = existingRead, existingWrite
		ctx.mergeReadWrite(newRead, newWrite, currentPath)
		return resolved
	}
	format := schema.Value("format")
	if !jsrt.IncludesString(supportedFormats, formatString(format)) || (jsrt.Truthy(schema.Value("pattern")) && jsrt.Truthy(format)) {
		if jsrt.Truthy(format) {
			schema.Delete("format")
		}
	}
	if ctx.concrete.compareTypes(schema.Value("type"), "object") || schema.Has("properties") {
		if schema.Has("properties") {
			resolved := jsonv.NewObject()
			props := schema.Value("properties")
			for _, name := range jsrt.Keys(props) {
				property := jsrt.Prop(props, name)
				po, ok := property.(*jsonv.Object)
				if !ok {
					if !jsrt.IsObject(property) {
						continue
					}
				}
				if ok {
					switch po.Value("format") {
					case "decimal", "byte", "password", "unix-time":
						po.Delete("format")
					}
				}
				if !ctx.opts.IncludeDeprecated && jsrt.Truthy(jsrt.Prop(property, "deprecated")) {
					continue
				}
				resolved.Set(name, ctx.resolveSchemaInner(property, stack, seen, addToJSONPath(currentPath, "properties", name)))
			}
			schema.Set("properties", resolved)
		}
		if t := schema.Value("type"); !jsrt.Truthy(t) {
			schema.Set("type", "object")
		}
	} else if ctx.concrete.compareTypes(schema.Value("type"), "array") && jsrt.Truthy(schema.Value("items")) {
		schema.Set("items", ctx.resolveSchemaInner(schema.Value("items"), stack, seen, addToJSONPath(currentPath, "items")))
	} else if !schema.Has("default") && !schema.Has("enum") && !schema.Has("pattern") {
		if schema.Has("type") && ctx.opts.ParametersResolution == "schema" {
			t := schema.Value("type")
			ts := jsrt.ToString(t)
			if !schema.Has("format") {
				schema.Set("default", "<"+ts+">")
			} else if typesMapHas(ts) {
				var def any = jsrt.Undefined
				if v, ok := typesMapGet(ts, jsrt.ToString(schema.Value("format"))); ok {
					def = v
				}
				schema.Set("default", def)
				if !jsrt.Truthy(def) && jsrt.Truthy(schema.Value("format")) {
					if t == "string" {
						schema.Set("default", "<"+jsrt.ToString(schema.Value("format"))+">")
					} else {
						schema.Set("default", "<"+ts+">")
					}
				}
			} else {
				d := "<" + ts
				if f := schema.Value("format"); jsrt.Truthy(f) {
					d += "-" + jsrt.ToString(f)
				}
				schema.Set("default", d+">")
			}
		}
	}
	if schema.Has("additionalProperties") {
		ap := schema.Value("additionalProperties")
		if _, isBool := ap.(bool); isBool || jsrt.IsEmpty(ap) {
			schema.Set("additionalProperties", jsrt.Truthy(ap))
		} else {
			schema.Set("additionalProperties", ctx.resolveSchemaInner(ap, stack, seen, addToJSONPath(currentPath, "additionalProperties")))
		}
		if !jsrt.Truthy(schema.Value("type")) {
			schema.Set("type", "object")
		}
	}
	if schema.Has("propertyNames") && ctx.concrete.version != "3.1.x" && ctx.concrete.version != "3.2.x" {
		schema.Delete("propertyNames")
	}
	if pn, ok := schema.Value("propertyNames").(*jsonv.Object); ok && pn.Len() > 0 {
		schema.Set("propertyNames", ctx.resolveSchemaInner(pn, stack, seen, addToJSONPath(currentPath, "propertyNames")))
	}
	if schema.Has("enum") {
		if list, ok := schema.Value("enum").([]any); ok {
			for i, item := range list {
				if jsrt.Truthy(item) && jsrt.HasOwn(item, "$ref") {
					list[i] = ctx.resolveRefFromSchema(jsrt.ToString(jsrt.Prop(item, "$ref")), stack, seen)
				}
			}
		} else if eo, ok := schema.Value("enum").(*jsonv.Object); ok {
			for _, k := range eo.Keys() {
				item := eo.Value(k)
				if jsrt.Truthy(item) && jsrt.HasOwn(item, "$ref") {
					eo.Set(k, ctx.resolveRefFromSchema(jsrt.ToString(jsrt.Prop(item, "$ref")), stack, seen))
				}
			}
		}
	}
	if jsrt.Truthy(schema.Value("readOnly")) {
		ctx.readOnly.Set(currentPath, true)
	}
	if jsrt.Truthy(schema.Value("writeOnly")) {
		ctx.writeOnly.Set(currentPath, true)
	}
	return schema
}

// formatString is the format as _.includes compares it (a non-string never matches).
func formatString(f any) string {
	if s, ok := f.(string); ok {
		return s
	}
	return "\x00"
}

// resolveNonObject is _resolveSchema for a value that is not a plain object: arrays and
// primitives get through the keyword checks unchanged.
func (ctx *context) resolveNonObject(v any) any {
	return v
}

func (ctx *context) lookupSchemaInSpecComponents(ref string) any {
	split := strings.Split(ref, "/")
	if len(split) < 4 {
		return jsrt.Undefined
	}
	return getEscaped(ctx.specComponents, decodeRefParts(ref))
}

// getDefaultMappingRedirect is oas32Utils.getDefaultMappingRedirect.
func getDefaultMappingRedirect(schema any, is32 bool, seen map[string]bool) string {
	if !is32 || !jsrt.IsObject(schema) {
		return ""
	}
	_, oneArr := jsrt.Prop(schema, "oneOf").([]any)
	_, anyArr := jsrt.Prop(schema, "anyOf").([]any)
	if !oneArr && !anyArr {
		return ""
	}
	ref, ok := jsrt.Get(schema, "discriminator.defaultMapping").(string)
	if !ok || ref == "" {
		return ""
	}
	normalized := ref
	if !(strings.HasPrefix(ref, "#") || schemeRe.MatchString(ref) || strings.Contains(ref, "/")) {
		normalized = "#/components/schemas/" + strings.ReplaceAll(strings.ReplaceAll(ref, "~", "~0"), "/", "~1")
	}
	if seen[normalized] {
		return ""
	}
	return normalized
}

// resolveSchema is resolveSchema(context, schema, { isResponseSchema }).
func (ctx *context) resolveSchema(schema any, isResponse bool) any {
	ctx.resetReadWrite()
	resolved := ctx.resolveSchemaInner(schema, 0, map[string]bool{}, "")
	if ctx.readOnly.Len() > 0 || ctx.writeOnly.Len() > 0 {
		resolved = jsrt.CloneDeep(resolved)
	}
	cache := ctx.readOnly
	if isResponse {
		cache = ctx.writeOnly
	}
	for _, key := range cache.Keys() {
		unset(resolved, getJSONPathArray(key))
	}
	return resolved
}

// unset is lodash unset(obj, path).
func unset(obj any, path []string) {
	if len(path) == 0 {
		return
	}
	cur := obj
	for _, k := range path[:len(path)-1] {
		if jsrt.IsNil(cur) {
			return
		}
		cur = jsrt.Prop(cur, k)
	}
	if o, ok := cur.(*jsonv.Object); ok && o != nil {
		o.Delete(path[len(path)-1])
	}
}

var schemeRe = regexp.MustCompile(`(?i)^[a-z][a-z\d+.-]*:`)
