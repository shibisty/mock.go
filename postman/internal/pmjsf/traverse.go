package pmjsf

import (
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// generator is the non-enumerable `generate` property container.wrap defines on a schema.
type generator struct {
	keyword string
	call    func(root any) any
}

// traverse is traverse(schema, path, resolve, rootSchema, seenSchemaCache).
func (g *Generator) traverse(schema any, path []string, root any) any {
	schema = g.reduce(schema, nil)
	if !jsrt.Truthy(schema) {
		return jsrt.Undefined
	}
	if o, ok := schema.(*jsonv.Object); ok && g.reuseCache != nil && g.suspend == 0 {
		gen := g.gens[o]
		t, isStr := o.Value("type").(string)
		canReuse := isStr && knownType(t) && (gen == nil || gen.keyword == "pattern") && g.thunks[o] == nil
		if canReuse {
			if v, ok := g.reuseCache[o]; ok {
				return v
			}
			before := g.stateful
			produced := g.traverseResolved(schema, path, root)
			if g.stateful == before {
				g.reuseCache[o] = produced
			}
			return produced
		}
	}
	return g.traverseResolved(schema, path, root)
}

func (g *Generator) traverseWith(schema any, path []string, root any) any {
	return g.traverse(schema, path, root)
}

func knownType(t string) bool {
	switch t {
	case "boolean", "null", "array", "integer", "number", "object", "string":
		return true
	}
	return false
}

func (g *Generator) traverseResolved(schemaV any, path []string, root any) any {
	var schema *jsonv.Object
	switch x := schemaV.(type) {
	case *jsonv.Object:
		schema = x
	case []any:
		// an array has none of the keywords: it falls through to the copy below
		return g.traverseArray(x, path)
	default:
		jsrt.Throw("TypeError", "Cannot use 'in' operator to search for 'example' in "+jsrt.ToString(schemaV))
	}
	if g.UseExamplesValue && schema.Has("example") {
		target := schema
		if g.avoidItemsLength(schema) {
			target = schema.Clone()
			target.Delete("minItems")
			target.Delete("maxItems")
		}
		if g.ValidateExample != nil && g.ValidateExample(target, schema.Value("example")) {
			return schema.Value("example")
		}
	}
	if schema.Has("default") {
		def := schema.Value("default")
		if !(jsrt.HasOwn(def, "type") && isAllType(jsrt.Prop(def, "type"))) {
			return def
		}
	}
	if not, ok := schema.Value("not").(*jsonv.Object); ok && not != nil {
		schema = g.notValue(not, g.omitProps(schema, "not"))
	}
	if enum, ok := schema.Value("enum").([]any); ok {
		_ = enum
		return g.typecast(schema, func(_, _ any) any {
			list, _ := schema.Value("enum").([]any)
			return g.pickValue(list)
		})
	}
	if fn, ok := g.thunks[schema]; ok {
		return g.traverse(fn(), path, nil)
	}
	if gen := g.gens[schema]; gen != nil {
		if gen.keyword != "pattern" {
			g.stateful++
		}
		return g.typecast(schema, func(_, _ any) any { return gen.call(root) })
	}
	typ := schema.Value("type")
	if list, ok := typ.([]any); ok {
		typ = g.pickValue(list)
	} else if jsrt.IsUndef(typ) {
		if t := inferType(schema, path); t != "" {
			typ = t
			schema.Set("type", t)
		}
	}
	if t, ok := typ.(string); ok {
		if !knownType(t) {
			parseError("unknown primitive "+short(t), appendPath(path, "type"))
		}
		var result any
		err := jsrt.Catch(func() {
			switch t {
			case "boolean":
				result = g.booleanType()
			case "null":
				result = nil
			case "array":
				result = g.arrayType(schema, path)
			case "integer":
				result = g.integerType(schema)
			case "number":
				result = g.numberType(schema)
			case "object":
				result = g.objectType(schema, path)
			case "string":
				result = g.stringType(schema)
			}
			var required any
			if items := schema.Value("items"); jsrt.Truthy(items) {
				required = jsrt.Prop(items, "required")
			} else {
				required = schema.Value("required")
			}
			result = clean(result, false, required)
		})
		if err != nil {
			if !err.HasPath {
				parseError(err.Message, path)
			}
			panic(err)
		}
		return result
	}
	if !jsrt.Truthy(typ) && lastOf(path) != "properties" && lastOf(path) != "items" {
		if _, ok := schema.Value("value").(string); ok {
			return schema
		}
		return ""
	}
	cp := jsonv.NewObject()
	for _, prop := range schema.Keys() {
		v := schema.Value(prop)
		if (v == nil || jsrt.IsObject(v)) && prop != "definitions" {
			cp.Set(prop, g.traverse(v, appendPath(path, prop), cp))
		} else {
			cp.Set(prop, v)
		}
	}
	return cp
}

// traverseArray is traverseResolved for an array schema (reached through the copy of an
// untyped schema): no keyword applies, so it is copied, or ” unless under
// properties/items.
func (g *Generator) traverseArray(arr []any, path []string) any {
	if lastOf(path) != "properties" && lastOf(path) != "items" {
		return ""
	}
	cp := make([]any, len(arr))
	for i, v := range arr {
		if v == nil || jsrt.IsObject(v) {
			cp[i] = g.traverse(v, appendPath(path, jsonv.NumberString(float64(i))), nil)
		} else {
			cp[i] = v
		}
	}
	return cp
}

func lastOf(path []string) string {
	if len(path) == 0 {
		return "\x00"
	}
	return path[len(path)-1]
}

func isAllType(t any) bool {
	s, ok := t.(string)
	return ok && jsrt.IncludesString(allTypes, s)
}

// avoidItemsLength: avoidExampleItemsLength is on, for array schemas.
func (g *Generator) avoidItemsLength(schema *jsonv.Object) bool {
	return schema.Value("type") == "array"
}

// ---- reduce ----

// reduce is run()'s reduce(sub, maxReduceDepth): each top-level call draws a random number
// for the (unused) depth.
func (g *Generator) reduce(sub any, depth *float64) any {
	if depth == nil {
		d := g.num(1, 3)
		depth = &d
	}
	if !jsrt.Truthy(sub) {
		return nil
	}
	if !jsrt.IsObject(sub) {
		return g.reduceNode(sub, depth)
	}
	id := identity(sub)
	if id != nil {
		if cached, ok := g.reduceCache[id]; ok {
			return cached
		}
	}
	reduced := g.reduceNode(sub, depth)
	if id != nil {
		g.reduceCache[id] = reduced
	}
	return reduced
}

func (g *Generator) reduceNode(subV any, depth *float64) any {
	sub, ok := subV.(*jsonv.Object)
	if !ok {
		if arr, isArr := subV.([]any); isArr {
			for i, v := range arr {
				if v != nil && jsrt.IsObject(v) {
					arr[i] = g.reduce(v, depth)
				}
			}
		}
		return subV
	}
	if g.gens[sub] != nil {
		return sub
	}
	if id, ok := sub.Value("id").(string); ok && id != "" {
		sub.Delete("id")
		sub.Delete("$schema")
	}
	if ref, ok := sub.Value("$ref").(string); ok {
		if ref == "#" {
			sub.Delete("$ref")
			return sub
		}
		if !strings.Contains(ref, "#/") {
			jsrt.Throw("Error", "Reference not found: "+ref)
		}
		sub.Delete("$ref")
		return sub
	}
	if allOf, ok := sub.Value("allOf").([]any); ok {
		sub.Delete("allOf")
		d := *depth + 1
		for _, s := range allOf {
			r := g.reduce(s, &d)
			if ro, ok := r.(*jsonv.Object); ok {
				if fn, isThunk := g.thunks[ro]; isThunk {
					g.merge(sub, fn())
					continue
				}
			}
			if r == nil {
				jsrt.Throw("TypeError", "Cannot read properties of null (reading 'thunk')")
			}
			g.merge(sub, r)
		}
	}
	mixV := sub.Value("oneOf")
	if !jsrt.Truthy(mixV) {
		mixV = sub.Value("anyOf")
	}
	if mix, ok := mixV.([]any); ok {
		if enum := sub.Value("enum"); jsrt.Truthy(enum) && jsrt.Truthy(sub.Value("oneOf")) {
			if list, ok := enum.([]any); ok {
				var kept []any
				for _, x := range list {
					if validateEnum(x, mix) {
						kept = append(kept, x)
					}
				}
				if kept == nil {
					kept = []any{}
				}
				sub.Set("enum", kept)
			}
		}
		sub.Delete("anyOf")
		sub.Delete("oneOf")
		t := jsonv.NewObject()
		g.thunks[t] = func() any {
			cp := g.merge(jsonv.NewObject(), sub)
			g.merge(cp, g.pickValue(mix))
			return cp
		}
		return t
	}
	for _, prop := range append([]string(nil), sub.Keys()...) {
		v := sub.Value(prop)
		if v != nil && jsrt.IsObject(v) && !isKey(prop) {
			sub.Set(prop, g.reduce(v, depth))
		}
	}
	return g.wrap(sub)
}

var supportKeywords = map[string]bool{"pattern": true, "jsonPath": true, "autoIncrement": true, "sequentialDate": true}

// wrap is container.wrap(schema).
func (g *Generator) wrap(schema *jsonv.Object) *jsonv.Object {
	keys := append([]string(nil), schema.Keys()...)
	for length := len(keys) - 1; length >= 0; length-- {
		k := keys[length]
		fn := k
		if strings.HasPrefix(k, "x-") {
			fn = k[2:]
		}
		if !supportKeywords[fn] {
			continue
		}
		if o, ok := schema.Value(fn).(*jsonv.Object); ok && o != nil && o.Has("type") {
			continue
		}
		key := k
		ctx := &genContext{}
		g.gens[schema] = &generator{keyword: fn, call: func(root any) any {
			return g.support(fn, ctx, schema.Value(key), schema)
		}}
		break
	}
	return schema
}

type genContext struct {
	offset any
	now    jsDate
	hasNow bool
}

func (g *Generator) support(fn string, ctx *genContext, value any, schema *jsonv.Object) any {
	switch fn {
	case "pattern":
		return g.randexp(value)
	case "jsonPath":
		schema.Delete("type")
		return schema
	case "autoIncrement":
		if !jsrt.Truthy(ctx.offset) {
			var min any = 1.0
			if m := schema.Value("minimum"); jsrt.Truthy(m) {
				min = m
			}
			max := jsAdd(min, maxNumber)
			var offset any = jsrt.Prop(value, "initialOffset")
			if !jsrt.Truthy(offset) {
				offset = schema.Value("initialOffset")
			}
			if jsrt.Truthy(offset) {
				ctx.offset = offset
			} else {
				ctx.offset = g.num(jsrt.ToNumber(min), jsrt.ToNumber(max))
			}
		}
		if value == true {
			cur := ctx.offset
			ctx.offset = jsrt.ToNumber(cur) + 1
			return jsrt.ToNumber(cur)
		}
		return schema
	case "sequentialDate":
		if !ctx.hasNow {
			ctx.now = g.date()
			ctx.hasNow = true
		}
		if jsrt.Truthy(value) {
			res := any(ctx.now.toISOString())
			step := "days"
			if value != true {
				step = jsrt.ToString(value)
			}
			switch step {
			case "seconds", "minutes", "hours", "days", "weeks", "months", "years":
			default:
				jsrt.Throw("Error", "Unsupported increment by "+short(value))
			}
			ctx.now = timeClip(float64(ctx.now) + g.by(step))
			return res
		}
		return schema
	}
	return jsrt.Undefined
}
