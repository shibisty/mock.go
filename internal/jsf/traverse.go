package jsf

// core/traverse.mjs, core/buildResolveSchema.mjs, core/infer.mjs, class/Container.mjs

import (
	"math"
	"strings"

	"mock/internal/jsonv"
)

func (c *ctx) refRoot() any {
	if c.refRootCopy == nil {
		// One copy per generation: json-schema-faker changes the schemas it resolves, and
		// the document must not keep those changes between responses.
		c.refRootCopy = clone(c.g.RefRoot)
	}
	return c.refRootCopy
}

// traverse is core/traverse.mjs; it returns the value only (the context json-schema-faker
// builds next to it never reaches the output).
func (c *ctx) traverse(schema any, path []string, root any) any {
	g := c.g
	schema = c.resolve(schema, path)
	if o, ok := asObject(schema); ok && (jsonv.Truthy(o.Value("oneOf")) || jsonv.Truthy(o.Value("anyOf")) || jsonv.Truthy(o.Value("allOf"))) {
		schema = c.resolve(schema, path)
	}
	if !jsonv.Truthy(schema) {
		given, ok := jsonv.Stringify(root)
		if !ok {
			given = "undefined"
		}
		throwJS("Error", "Cannot traverse at '"+strings.Join(path, ".")+"', given '"+given+"'")
	}
	if arr, ok := schema.([]any); ok {
		return c.traverseKeys(arr, path)
	}
	s, ok := schema.(*jsonv.Object)
	if !ok {
		// A primitive schema has no properties: only the fallback copy applies.
		return jsonv.NewObject()
	}
	if len(path) == 0 || path[len(path)-1] != "properties" {
		if jsonv.Truthy(g.opt("useExamplesValue")) {
			if examples, ok := s.Value("examples").([]any); ok {
				fixed := append([]any{}, examples...)
				if s.Has("default") {
					fixed = append(fixed, s.Value("default"))
				}
				return c.typecast(nil, s, func(map[string]float64) any { return g.pickValue(fixed) })
			}
			if ex := s.Value("example"); !isUndef(ex) {
				return c.typecast(nil, s, func(map[string]float64) any { return ex })
			}
		}
		if jsonv.Truthy(g.opt("useDefaultValue")) && s.Has("default") {
			if d := s.Value("default"); d != "" || !jsonv.Truthy(g.opt("replaceEmptyByRandomValue")) {
				return d
			}
		}
		if s.Has("template") {
			return template(s.Value("template"), root)
		}
		if s.Has("const") {
			return s.Value("const")
		}
	}
	if not, ok := s.Value("not").(*jsonv.Object); ok && not != nil {
		s = g.notValue(not, omitProps(s, "not"))
		if t := s.Value("type"); jsonv.Truthy(t) && t == "object" {
			value := c.traverse(s, append(append([]string{}, path...), "not"), root)
			return c.clean(value, s, false)
		}
	}
	if thunk, ok := s.Value("thunk").(thunkFn); ok {
		return c.traverse(thunk(root), path, jsonv.Undefined{})
	}
	if jsonv.Truthy(s.Value("jsonPath")) {
		return s
	}

	typ := s.Value("type")
	if list, ok := typ.([]any); ok {
		typ = g.pickValue(list)
	} else if isUndef(typ) {
		if inferred := inferType(s, path); inferred != "" {
			typ = inferred
			s.Set("type", typ)
		}
	}

	if gen, ok := c.generate[s]; ok {
		ret := c.typecast(nil, s, func(map[string]float64) any { return gen(root, path) })
		retType := typeofJS(ret)
		if ret == nil {
			retType = "null"
		}
		if retType == typ || (retType == "number" && typ == "integer") || (isArray(ret) && typ == "array") {
			return ret
		}
	}
	if p, ok := s.Value("pattern").(string); ok {
		return c.typecast("string", s, func(map[string]float64) any { return g.randexp(p) })
	}
	if enum, ok := s.Value("enum").([]any); ok {
		return c.typecast(nil, s, func(map[string]float64) any {
			cur, _ := s.Value("enum").([]any)
			if cur == nil {
				cur = enum
			}
			return g.pickValue(cur)
		})
	}

	if t, ok := typ.(string); ok {
		fn := typeFns[t]
		if fn == nil {
			if jsonv.Truthy(g.opt("failOnInvalidTypes")) {
				panic(parseError("unknown primitive "+short(t), append(append([]string{}, path...), "type")))
			}
			value := g.opt("defaultInvalidTypeProduct")
			if name, ok := value.(string); ok && typeFns[name] != nil {
				return typeFns[name](c, s, path)
			}
			return value
		}
		return c.runType(fn, s, path)
	}

	return c.traverseKeys(s, path)
}

// runType runs a type generator; errors without a path become a ParseError carrying the
// error's stack as its message.
func (c *ctx) runType(fn typeFn, s *jsonv.Object, path []string) (value any) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*jsError)
			if !ok {
				panic(r)
			}
			if !e.hasPath {
				panic(parseError(e.stack(), path))
			}
			panic(e)
		}
	}()
	return fn(c, s, path)
}

// traverseKeys is the end of traverse: a copy of the schema with object values
// traversed.
func (c *ctx) traverseKeys(schema any, path []string) any {
	g := c.g
	prune, _ := g.opt("pruneProperties").([]any)
	var copyObj *jsonv.Object
	var copyArr []any
	arr, isArr := schema.([]any)
	if isArr {
		copyArr = make([]any, len(arr))
		for i := range copyArr {
			copyArr[i] = jsonv.Undefined{}
		}
	} else {
		copyObj = jsonv.NewObject()
	}
	var root any = copyObj
	if isArr {
		root = copyArr
	}
	set := func(k string, v any) {
		if isArr {
			i := atoi(k)
			copyArr[i] = v
			return
		}
		copyObj.Set(k, v)
	}
	del := func(k string) {
		if isArr {
			copyArr[atoi(k)] = jsonv.Undefined{}
			return
		}
		copyObj.Delete(k)
	}
	for _, prop := range keys(schema) {
		if includesString(prune, prop) {
			continue
		}
		v := get(schema, prop)
		if v == nil {
			continue
		}
		if typeofObject(v) && prop != "definitions" {
			value := c.traverse(v, append(append([]string{}, path...), prop), root)
			set(prop, c.clean(value, v, false))
			if cur := get(rootValue(copyObj, copyArr, isArr), prop); cur == nil && jsonv.Truthy(g.opt("omitNulls")) {
				del(prop)
			}
		} else {
			set(prop, v)
		}
	}
	if isArr {
		return copyArr
	}
	return copyObj
}

func rootValue(o *jsonv.Object, a []any, isArr bool) any {
	if isArr {
		return a
	}
	return o
}

func atoi(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		n = n*10 + int(s[i]-'0')
	}
	return n
}

var inferredProperties = []struct {
	typ   string
	props []string
}{
	{"array", []string{"additionalItems", "items", "maxItems", "minItems", "uniqueItems"}},
	{"integer", []string{"exclusiveMaximum", "exclusiveMinimum", "maximum", "minimum", "multipleOf"}},
	{"object", []string{"additionalProperties", "dependencies", "maxProperties", "minProperties", "patternProperties", "properties", "required"}},
	{"string", []string{"maxLength", "minLength", "pattern", "format"}},
	{"number", []string{"exclusiveMaximum", "exclusiveMinimum", "maximum", "minimum", "multipleOf"}},
}

// inferType is core/infer.mjs.
func inferType(obj *jsonv.Object, path []string) string {
	last := ""
	if len(path) > 0 {
		last = path[len(path)-1]
	}
	switch last {
	case "additionalItems", "items", "additionalProperties", "dependencies", "patternProperties", "properties":
		return ""
	}
	for _, t := range inferredProperties {
		for _, k := range obj.Keys() {
			for _, p := range t.props {
				if k == p {
					return t.typ
				}
			}
		}
	}
	return ""
}

// resolve is recursiveUtil.resolveSchema(sub, null, path).
func (c *ctx) resolve(sub any, rootPath []string) any {
	g := c.g
	if jsonv.Nullish(sub) {
		return nil
	}
	s, isObj := asObject(sub)
	if isObj {
		if _, ok := c.generate[s]; ok {
			return s
		}
		id := s.Value("$id")
		if !jsonv.Truthy(id) {
			id = s.Value("id")
		}
		if _, ok := id.(string); ok {
			s.Delete("id")
			s.Delete("$id")
			s.Delete("$schema")
		}
		if ref, ok := s.Value("$ref").(string); ok {
			maxDepth := math.Max(c.refDepthMin, c.refDepthMax) - 1
			seen, hasSeen := c.seenRefs[ref]
			stop := ref == "#" || (hasSeen && seen < 0)
			if !stop && c.hasLastRef && c.lastRef == ref {
				c.depth++
				stop = c.depth > maxDepth
			}
			if stop {
				if ref != "#" && c.hasLastPath && len(c.lastPath) == len(rootPath) {
					return c.getLocalRef(c.schema, ref, c.refs)
				}
				s.Delete("$ref")
				return s
			}
			if !hasSeen {
				c.seenRefs[ref] = g.num2(c.refDepthMin, c.refDepthMax) - 1
			}
			c.lastPath, c.hasLastPath = rootPath, true
			c.lastRef, c.hasLastRef = ref, true
			var target any
			if !strings.Contains(ref, "#/") {
				target = c.refs[ref]
			} else {
				target = c.getLocalRef(c.schema, ref, c.refs)
			}
			if !jsonv.Truthy(target) {
				target = nil
				if g.opt("ignoreMissingRefs") != true {
					throwJS("Error", "Reference not found: "+ref)
				}
			}
			c.seenRefs[ref]--
			if target == nil {
				merge(s, jsonv.NewObject())
			} else {
				merge(s, target)
			}
			fixed := false
			if target != nil {
				fixed = jsonv.Truthy(get(target, "$ref"))
			}
			if !fixed {
				s.Delete("$ref")
			}
			return s
		}
		if schemas, ok := s.Value("allOf").([]any); ok {
			s.Delete("allOf")
			for _, subSchema := range schemas {
				resolved := c.resolve(subSchema, rootPath)
				if thunk, ok := get(resolved, "thunk").(thunkFn); ok {
					merge(s, thunk(s))
				} else {
					merge(s, resolved)
				}
				if _, again := s.Value("allOf").([]any); again {
					c.resolve(s, rootPath)
				}
			}
		}
		mixValue := s.Value("oneOf")
		if !jsonv.Truthy(mixValue) {
			mixValue = s.Value("anyOf")
		}
		if mix, ok := mixValue.([]any); ok && (len(rootPath) < 2 || rootPath[len(rootPath)-2] != "dependencies") {
			if enum := s.Value("enum"); jsonv.Truthy(enum) && jsonv.Truthy(s.Value("oneOf")) {
				if list, ok := enum.([]any); ok {
					kept := []any{}
					for _, x := range list {
						if validate(x, mix) {
							kept = append(kept, x)
						}
					}
					s.Set("enum", kept)
				}
			}
			return jsonv.FromPairs(jsonv.Pair{Key: "thunk", Value: thunkFn(func(root any) *jsonv.Object {
				cp := omitProps(s, "anyOf", "oneOf")
				fixed := g.pickValue(mix)
				merge(cp, fixed)
				for _, omit := range mix {
					req, ok := get(omit, "required").([]any)
					if !ok || !jsonv.Truthy(req) || strictEqual(omit, fixed) {
						continue
					}
					for _, k := range req {
						key := jsonv.ToString(k)
						if fr, ok := get(fixed, "required").([]any); ok && includesString(fr, key) {
							continue
						}
						includesKey := false
						if cr, ok := cp.Value("required").([]any); ok && includesString(cr, key) {
							includesKey = true
						}
						if props, ok := cp.Value("properties").(*jsonv.Object); ok && !includesKey {
							props.Delete(key)
						}
						if ro, ok := root.(*jsonv.Object); ok {
							if props, ok := ro.Value("properties").(*jsonv.Object); ok {
								props.Delete(key)
							}
						}
					}
				}
				return cp
			})})
		}
	}
	for _, prop := range keys(sub) {
		v := get(sub, prop)
		if (isArray(v) || typeofObject(v)) && !isKey(prop) {
			resolved := c.resolve(v, append(append([]string{}, rootPath...), prop))
			setProp(sub, prop, resolved)
		}
	}
	if len(rootPath) > 0 {
		if last := rootPath[len(rootPath)-1]; last == "properties" || last == "items" {
			return sub
		}
	}
	return c.wrap(sub)
}

func setProp(target any, key string, v any) {
	switch x := target.(type) {
	case *jsonv.Object:
		x.Set(key, v)
	case []any:
		x[atoi(key)] = v
	}
}

// wrap is Container.wrap: it gives a schema with a keyword an extension handles (faker,
// autoIncrement, sequentialDate) a generate function.
func (c *ctx) wrap(sub any) any {
	s, ok := sub.(*jsonv.Object)
	if !ok {
		if isArray(sub) {
			return sub
		}
		throwJS("TypeError", "Cannot use 'in' operator to search for 'generate' in "+jsonv.ToString(sub))
	}
	if _, ok := c.generate[s]; ok || s.Has("generate") {
		return s
	}
	ks := append([]string(nil), s.Keys()...)
	kwCtx := map[string]any{}
	for i := len(ks) - 1; i >= 0; i-- {
		key := ks[i]
		name := strings.TrimPrefix(key, "x-")
		gen := c.support(name)
		if gen == nil {
			continue
		}
		c.generate[s] = func(root any, path []string) any {
			return gen(kwCtx, s.Value(key), s, key, root)
		}
		break
	}
	return s
}

type supportFn func(kwCtx map[string]any, value any, schema *jsonv.Object, property string, root any) any

func (c *ctx) support(name string) supportFn {
	switch name {
	case "autoIncrement":
		return c.autoIncrement
	case "sequentialDate":
		return c.sequentialDate
	case "faker":
		if c.g.faker != nil {
			return c.fakerKeyword
		}
	}
	return nil
}

func (c *ctx) autoIncrement(kw map[string]any, value any, schema *jsonv.Object, _ string, _ any) any {
	g := c.g
	if !jsonv.Truthy(kw["offset"]) {
		min := schema.Value("minimum")
		if !jsonv.Truthy(min) {
			min = 1.0
		}
		max := num(min) + maxNumber
		offset := get(value, "initialOffset")
		if !jsonv.Truthy(offset) {
			offset = schema.Value("initialOffset")
		}
		if jsonv.Truthy(offset) {
			kw["offset"] = offset
		} else {
			kw["offset"] = g.number(min, max, jsonv.Undefined{}, jsonv.Undefined{}, false)
		}
	}
	if jsonv.Truthy(value) {
		cur := num(kw["offset"])
		kw["offset"] = cur + 1
		return cur
	}
	return schema
}

func (c *ctx) sequentialDate(kw map[string]any, value any, schema *jsonv.Object, _ string, _ any) any {
	g := c.g
	if _, ok := kw["now"]; !ok {
		kw["now"] = g.date()
	}
	if jsonv.Truthy(value) {
		now := kw["now"].(jsDate)
		result := now.toISOString()
		step := value
		if value == true {
			step = "days"
		}
		name, _ := step.(string)
		switch name {
		case "seconds", "minutes", "hours", "days", "weeks", "months", "years":
		default:
			throwJS("Error", "Unsupported increment by "+short(step))
		}
		kw["now"] = timeClip(float64(now) + g.by(name))
		return result
	}
	return schema
}
