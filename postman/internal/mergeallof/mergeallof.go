// Package mergeallof is a port of json-schema-merge-allof 0.8.1 with json-schema-compare
// 0.2.2, configured as openapi-to-postmanv2 calls it (ignoreAdditionalProperties, the
// first value for keywords without a resolver, enums concatenated and deduplicated).
package mergeallof

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// Merge is mergeAllOf(schema, options) with openapi-to-postmanv2's options. It throws (a
// jsrt panic) when values cannot be merged, as the JavaScript does.
func Merge(schema any) any {
	return merger(schema)
}

var schemaGroupProps = []string{"properties", "patternProperties", "definitions", "dependencies"}
var schemaArrays = []string{"anyOf", "oneOf"}
var schemaProps = []string{"additionalProperties", "additionalItems", "contains", "propertyNames", "not", "items"}

type resolverFn func(compacted []any, paths []string, merge func(schemas []any, extra ...string) any) any

var resolvers map[string]resolverFn

func init() {
	first := func(c []any, _ []string, _ func([]any, ...string) any) any { return c[0] }
	schemaResolver := func(c []any, _ []string, m func([]any, ...string) any) any { return m(c) }
	maximumValue := func(c []any, _ []string, _ func([]any, ...string) any) any { return mathMax(c) }
	minimumValue := func(c []any, _ []string, _ func([]any, ...string) any) any { return mathMin(c) }
	resolvers = map[string]resolverFn{
		"type": func(c []any, _ []string, _ func([]any, ...string) any) any {
			hasArr := false
			for _, v := range c {
				if _, ok := v.([]any); ok {
					hasArr = true
				}
			}
			if !hasArr {
				return jsrt.Undefined
			}
			var normalized [][]any
			for _, v := range c {
				if a, ok := v.([]any); ok {
					normalized = append(normalized, a)
				} else {
					normalized = append(normalized, []any{v})
				}
			}
			common := intersection(normalized)
			if len(common) == 1 {
				return common[0]
			}
			if len(common) > 1 {
				return jsrt.Uniq(common)
			}
			return jsrt.Undefined
		},
		"dependencies": dependencies,
		"definitions":  dependencies,
		"oneOf":        oneOf,
		"anyOf":        oneOf,
		"not": func(c []any, _ []string, _ func([]any, ...string) any) any {
			o := jsonv.NewObject()
			o.Set("anyOf", append([]any{}, c...))
			return o
		},
		"pattern": func(c []any, _ []string, _ func([]any, ...string) any) any {
			var b strings.Builder
			for _, r := range c {
				b.WriteString("(?=" + jsrt.ToString(r) + ")")
			}
			return b.String()
		},
		"multipleOf": func(c []any, _ []string, _ func([]any, ...string) any) any {
			integers := make([]float64, len(c))
			for i, v := range c {
				integers[i] = jsrt.ToNumber(v)
			}
			factor := 1.0
			for some(integers, func(n float64) bool { return n != math.Trunc(n) }) {
				for i := range integers {
					integers[i] *= 10
				}
				factor *= 10
			}
			return computeLcm(integers) / factor
		},
		// openapi-to-postmanv2's enum resolver
		"enum": func(c []any, _ []string, _ func([]any, ...string) any) any {
			var all []any
			for _, v := range c {
				if a, ok := v.([]any); ok {
					all = append(all, a...)
				} else {
					all = append(all, v)
				}
			}
			out := jsrt.Uniq(all)
			if out == nil {
				out = []any{}
			}
			return out
		},
		"$id":                  first,
		"$ref":                 first,
		"$schema":              first,
		"additionalItems":      schemaResolver,
		"additionalProperties": schemaResolver,
		"contains":             schemaResolver,
		"default":              first,
		"description":          first,
		"examples": func(c []any, _ []string, _ func([]any, ...string) any) any {
			var flat []any
			for _, v := range c {
				if a, ok := v.([]any); ok {
					flat = append(flat, a...)
				} else {
					flat = append(flat, v)
				}
			}
			out := jsrt.UniqWith(flat, jsrt.IsEqual)
			return out
		},
		"exclusiveMaximum": minimumValue,
		"exclusiveMinimum": maximumValue,
		"maximum":          minimumValue,
		"maxItems":         minimumValue,
		"maxLength":        minimumValue,
		"maxProperties":    minimumValue,
		"minimum":          maximumValue,
		"minItems":         maximumValue,
		"minLength":        maximumValue,
		"minProperties":    maximumValue,
		"propertyNames":    schemaResolver,
		"required": func(c []any, _ []string, _ func([]any, ...string) any) any {
			return stringArray(c)
		},
		"title": first,
		"uniqueItems": func(c []any, _ []string, _ func([]any, ...string) any) any {
			for _, v := range c {
				if v == true {
					return true
				}
			}
			return false
		},
		// openapi-to-postmanv2's defaultResolver: the first value
		"\x00default": first,
	}
}

func some(list []float64, f func(float64) bool) bool {
	for _, v := range list {
		if f(v) {
			return true
		}
	}
	return false
}

func mathMax(c []any) any {
	r := math.Inf(-1)
	for _, v := range c {
		f := jsrt.ToNumber(v)
		if math.IsNaN(f) {
			return math.NaN()
		}
		r = math.Max(r, f)
	}
	return r
}

func mathMin(c []any) any {
	r := math.Inf(1)
	for _, v := range c {
		f := jsrt.ToNumber(v)
		if math.IsNaN(f) {
			return math.NaN()
		}
		r = math.Min(r, f)
	}
	return r
}

// computeLcm is compute-lcm for integers (NaN when they are not).
func computeLcm(nums []float64) float64 {
	if len(nums) == 0 {
		return math.NaN()
	}
	acc := new(big.Int)
	for i, n := range nums {
		if n != math.Trunc(n) || math.IsInf(n, 0) {
			return math.NaN()
		}
		b, _ := new(big.Float).SetFloat64(math.Abs(n)).Int(nil)
		if i == 0 {
			acc = b
			continue
		}
		if acc.Sign() == 0 || b.Sign() == 0 {
			acc = new(big.Int)
			continue
		}
		g := new(big.Int).GCD(nil, nil, acc, b)
		acc = new(big.Int).Div(new(big.Int).Mul(acc, b), g)
	}
	f, _ := new(big.Float).SetInt(acc).Float64()
	return f
}

// flattenDeep flattens nested arrays.
func flattenDeep(v []any) []any {
	var out []any
	for _, e := range v {
		if a, ok := e.([]any); ok {
			out = append(out, flattenDeep(a)...)
		} else {
			out = append(out, e)
		}
	}
	return out
}

// stringArray is sortBy(uniq(flattenDeep(values))).
func stringArray(values []any) []any {
	out := jsrt.SortBy(jsrt.Uniq(flattenDeep(values)))
	if out == nil {
		out = []any{}
	}
	return out
}

// intersection is lodash intersection (SameValueZero), in the first array's order.
func intersection(arrays [][]any) []any {
	if len(arrays) == 0 {
		return nil
	}
	var out []any
	for _, v := range arrays[0] {
		ok := true
		for _, other := range arrays[1:] {
			found := false
			for _, o := range other {
				if jsrt.SameValueZero(o, v) {
					found = true
					break
				}
			}
			if !found {
				ok = false
				break
			}
		}
		if ok {
			dup := false
			for _, o := range out {
				if jsrt.SameValueZero(o, v) {
					dup = true
				}
			}
			if !dup {
				out = append(out, v)
			}
		}
	}
	return out
}

func keysOf(v any) []string {
	switch x := v.(type) {
	case *jsonv.Object:
		return jsrt.Keys(x)
	case []any:
		return jsrt.Keys(x)
	}
	return nil
}

func allUniqueKeys(list []any) []string {
	var all []string
	for _, v := range list {
		all = append(all, keysOf(v)...)
	}
	return jsrt.UniqStrings(all)
}

func getValues(schemas []any, key string) []any {
	out := make([]any, len(schemas))
	for i, s := range schemas {
		if !jsrt.Truthy(s) {
			out[i] = s
			if s == nil {
				out[i] = nil
			}
			continue
		}
		out[i] = jsrt.Prop(s, key)
	}
	return out
}

func notUndefined(vals []any) []any {
	var out []any
	for _, v := range vals {
		if !jsrt.IsUndef(v) {
			out = append(out, v)
		}
	}
	return out
}

func isSchema(v any) bool { return jsrt.IsPlainObject(v) || v == true || v == false }

func dependencies(compacted []any, _ []string, merge func([]any, ...string) any) any {
	all := jsonv.NewObject()
	for _, childKey := range allUniqueKeys(compacted) {
		childSchemas := getValues(compacted, childKey)
		inner := jsrt.UniqWith(notUndefined(childSchemas), jsrt.IsEqual)
		var arrays []any
		for _, v := range inner {
			if _, ok := v.([]any); ok {
				arrays = append(arrays, v)
			}
		}
		if len(arrays) > 0 {
			if len(arrays) == len(inner) {
				all.Set(childKey, stringArray(inner))
			} else {
				var schemas []any
				for _, v := range inner {
					if isSchema(v) {
						schemas = append(schemas, v)
					}
				}
				for _, a := range arrays {
					o := jsonv.NewObject()
					o.Set("required", a)
					schemas = append(schemas, o)
				}
				all.Set(childKey, merge(schemas, childKey))
			}
			continue
		}
		inner = jsrt.UniqWith(inner, compare)
		all.Set(childKey, merge(inner, childKey))
	}
	return all
}

func getAnyOfCombinations(arrOfArrays [][]any, combinations [][]any) [][]any {
	if len(arrOfArrays) == 0 {
		return combinations
	}
	values := arrOfArrays[0]
	rest := arrOfArrays[1:]
	if len(combinations) > 0 {
		var next [][]any
		for _, comb := range combinations {
			for _, item := range values {
				next = append(next, append([]any{item}, comb...))
			}
		}
		return getAnyOfCombinations(rest, next)
	}
	var next [][]any
	for _, item := range values {
		next = append(next, []any{item})
	}
	return getAnyOfCombinations(rest, next)
}

func oneOf(compacted []any, _ []string, merge func([]any, ...string) any) any {
	var arrs [][]any
	for _, c := range jsrt.CloneDeep(compacted).([]any) {
		a, _ := c.([]any)
		arrs = append(arrs, a)
	}
	combinations := getAnyOfCombinations(arrs, nil)
	var result []any
	for _, schemas := range combinations {
		var merged any
		if err := jsrt.Catch(func() { merged = merge(flattenSingle(schemas)) }); err != nil {
			continue
		}
		if !jsrt.IsUndef(merged) {
			result = append(result, merged)
		}
	}
	unique := jsrt.UniqWith(result, compare)
	if len(unique) > 0 {
		return unique
	}
	return jsrt.Undefined
}

// flattenSingle turns a combination (which for a single anyOf is one schema, not a list)
// into the list of schemas mergeSchemas gets.
func flattenSingle(v []any) []any { return v }

// merger is merger(rootSchema, options).
func merger(root any) any {
	var mergeSchemas func(schemas []any, base any, parents []string) any
	mergeSchemas = func(schemasIn []any, base any, parents []string) any {
		schemas := jsrt.CloneDeep(notUndefined(schemasIn)).([]any)
		if schemas == nil {
			schemas = []any{}
		}
		merged, ok := base.(*jsonv.Object)
		if !ok || merged == nil {
			merged = jsonv.NewObject()
		}
		if len(schemas) == 0 {
			return jsrt.Undefined
		}
		allTrue := true
		for _, s := range schemas {
			if s == false {
				return false
			}
			if s != true {
				allTrue = false
			}
		}
		if allTrue {
			return true
		}
		var plain []any
		for _, s := range schemas {
			if jsrt.IsPlainObject(s) {
				plain = append(plain, s)
			}
		}
		schemas = plain
		allKeys := allUniqueKeys(schemas)
		if jsrt.IncludesString(allKeys, "allOf") {
			wrapper := jsonv.NewObject()
			wrapper.Set("allOf", schemas)
			return merger(wrapper)
		}
		// complex resolvers: properties first, then items
		propsKeys := filterKeys(allKeys, []string{"properties", "patternProperties", "additionalProperties"})
		itemsKeys := filterKeys(allKeys, []string{"items", "additionalItems"})
		allKeys = without(allKeys, propsKeys)
		allKeys = without(allKeys, itemsKeys)
		for _, key := range allKeys {
			values := getValues(schemas, key)
			k := key
			compacted := jsrt.UniqWith(notUndefined(values), func(a, b any) bool {
				return compareProp(k, a, b)
			})
			if len(compacted) == 1 && jsrt.IncludesString(schemaArrays, key) {
				list, _ := compacted[0].([]any)
				out := make([]any, len(list))
				for i, s := range list {
					out[i] = mergeSchemas([]any{s}, s, nil)
				}
				merged.Set(key, out)
			} else if len(compacted) == 1 && !jsrt.IncludesString(schemaGroupProps, key) && !jsrt.IncludesString(schemaProps, key) {
				merged.Set(key, compacted[0])
			} else {
				resolver, ok := resolvers[key]
				if !ok {
					resolver = resolvers["\x00default"]
				}
				sub := func(s []any, extra ...string) any {
					return mergeSchemas(s, nil, append(append(append([]string(nil), parents...), key), extra...))
				}
				merged.Set(key, resolver(compacted, append(append([]string(nil), parents...), key), sub))
				if jsrt.IsUndef(merged.Value(key)) {
					throwIncompatible(compacted, append(append([]string(nil), parents...), key))
				}
			}
		}
		// properties resolver
		if len(propsKeys) > 0 {
			res := groupResolver(schemas, propsKeys, parents, "properties", func(values []any, path []string, mergers map[string]func([]any, ...string) any) *jsonv.Object {
				return propertiesResolver(values, mergers)
			}, []string{"properties", "patternProperties", "additionalProperties"}, mergeSchemas)
			merged.Assign(res)
		}
		if len(itemsKeys) > 0 {
			res := groupResolver(schemas, itemsKeys, parents, "items", func(values []any, path []string, mergers map[string]func([]any, ...string) any) *jsonv.Object {
				return itemsResolver(values, mergers)
			}, []string{"items", "additionalItems"}, mergeSchemas)
			merged.Assign(res)
		}
		return merged
	}
	all := flattenDeep(getAllOf(root))
	return mergeSchemas(all, nil, nil)
}

func groupResolver(schemas []any, complexKeys []string, parents []string, name string,
	resolver func([]any, []string, map[string]func([]any, ...string) any) *jsonv.Object,
	keywords []string, mergeSchemas func([]any, any, []string) any) *jsonv.Object {
	var extracted []any
	for _, s := range schemas {
		o := jsonv.NewObject()
		for _, k := range complexKeys {
			if v := jsrt.Prop(s, k); !jsrt.IsUndef(v) {
				o.Set(k, v)
			}
		}
		extracted = append(extracted, o)
	}
	unique := jsrt.UniqWith(extracted, compare)
	mergers := map[string]func([]any, ...string) any{}
	for _, kw := range keywords {
		key := kw
		mergers[key] = func(s []any, extra ...string) any {
			return mergeSchemas(s, nil, append(append(append([]string(nil), parents...), key), extra...))
		}
	}
	res := resolver(unique, append(append([]string(nil), parents...), name), mergers)
	return res
}

func filterKeys(keys []string, wanted []string) []string {
	var out []string
	for _, k := range keys {
		if jsrt.IncludesString(wanted, k) {
			out = append(out, k)
		}
	}
	return out
}

func without(keys []string, remove []string) []string {
	var out []string
	for _, k := range keys {
		if !jsrt.IncludesString(remove, k) {
			out = append(out, k)
		}
	}
	return out
}

func throwIncompatible(values []any, paths []string) {
	var parts []string
	for _, v := range values {
		s, _ := jsonv.StringifyIndent(v, "  ")
		parts = append(parts, s)
	}
	jsrt.Throw("Error", "Could not resolve values for path:\""+strings.Join(paths, ".")+"\". They are probably incompatible. Values: \n"+strings.Join(parts, "\n"))
}

// getAllOf is getAllOf(schema): the schema without allOf, then its allOf members' own.
func getAllOf(schema any) []any {
	if jsrt.IsNil(schema) {
		jsrt.Throw("TypeError", "Cannot read properties of null (reading 'allOf')")
	}
	o, ok := schema.(*jsonv.Object)
	if !ok {
		return []any{schema}
	}
	copy := jsonv.NewObject()
	for _, k := range o.Keys() {
		if k != "allOf" {
			copy.Set(k, o.Value(k))
		}
	}
	out := []any{copy}
	allOf := o.Value("allOf")
	if jsrt.IsUndef(allOf) {
		return out
	}
	list, ok := allOf.([]any)
	if !ok {
		jsrt.Throw("TypeError", "allOf.map is not a function")
	}
	for _, s := range list {
		out = append(out, getAllOf(s))
	}
	return out
}

func compareProp(key string, a, b any) bool {
	x := jsonv.NewObject()
	x.Set(key, a)
	y := jsonv.NewObject()
	y.Set(key, b)
	return compare(x, y)
}

// ---- complex resolvers ----

func deleteUndefinedProps(o *jsonv.Object) *jsonv.Object {
	for _, k := range append([]string(nil), o.Keys()...) {
		v := o.Value(k)
		if len(keysOf(v)) == 0 && v != false && v != true {
			o.Delete(k)
		}
	}
	return o
}

func mergeSchemaGroup(group []any, merge func([]any, ...string) any) *jsonv.Object {
	all := jsonv.NewObject()
	for _, key := range allUniqueKeys(group) {
		schemas := getValues(group, key)
		compacted := jsrt.UniqWith(notUndefined(schemas), compare)
		all.Set(key, merge(compacted, key))
	}
	return all
}

func propertiesResolver(values []any, mergers map[string]func([]any, ...string) any) *jsonv.Object {
	ret := jsonv.NewObject()
	var aps, pps, ps []any
	for _, v := range values {
		aps = append(aps, jsrt.Prop(v, "additionalProperties"))
		pps = append(pps, jsrt.Prop(v, "patternProperties"))
		ps = append(ps, jsrt.Prop(v, "properties"))
	}
	ret.Set("additionalProperties", mergers["additionalProperties"](aps))
	ret.Set("patternProperties", mergeSchemaGroup(pps, mergers["patternProperties"]))
	ret.Set("properties", mergeSchemaGroup(ps, mergers["properties"]))
	if ret.Value("additionalProperties") == false {
		props := ret.Value("properties").(*jsonv.Object)
		for _, k := range append([]string(nil), props.Keys()...) {
			if props.Value(k) == false {
				props.Delete(k)
			}
		}
	}
	return deleteUndefinedProps(ret)
}

func getItemSchemas(subSchemas []any, key string) []any {
	out := make([]any, len(subSchemas))
	for i, sub := range subSchemas {
		if !jsrt.Truthy(sub) {
			out[i] = jsrt.Undefined
			continue
		}
		if items, ok := jsrt.Prop(sub, "items").([]any); ok {
			at := jsrt.Prop(items, key)
			if isSchema(at) {
				out[i] = at
			} else if jsrt.HasOwn(sub, "additionalItems") {
				out[i] = jsrt.Prop(sub, "additionalItems")
			} else {
				out[i] = jsrt.Undefined
			}
		} else {
			out[i] = jsrt.Prop(sub, "items")
		}
	}
	return out
}

func itemsResolver(values []any, mergers map[string]func([]any, ...string) any) *jsonv.Object {
	ret := jsonv.NewObject()
	var items []any
	for _, v := range values {
		items = append(items, jsrt.Prop(v, "items"))
	}
	compacted := notUndefined(items)
	allSchemas := true
	allArrays := true
	anyArray := false
	for _, v := range compacted {
		if !isSchema(v) {
			allSchemas = false
		}
		if _, ok := v.([]any); ok {
			anyArray = true
		} else {
			allArrays = false
		}
	}
	if allSchemas {
		ret.Set("items", mergers["items"](items))
	} else {
		// mergeItems reduces into an array: index keys become elements (with holes), other
		// keys are properties JSON leaves out
		arr := []any{}
		for _, key := range allUniqueKeys(items) {
			schemas := getItemSchemas(values, key)
			c := jsrt.UniqWith(notUndefined(schemas), compare)
			merged := mergers["items"](c, key)
			if i, err := strconv.Atoi(key); err == nil && i >= 0 && strconv.Itoa(i) == key {
				for len(arr) <= i {
					arr = append(arr, jsrt.Undefined)
				}
				arr[i] = merged
			}
		}
		ret.Set("items", arr)
	}
	var atLast []any
	set := false
	if allArrays {
		for _, v := range values {
			atLast = append(atLast, jsrt.Prop(v, "additionalItems"))
		}
		set = true
	} else if anyArray {
		for _, v := range values {
			if !jsrt.Truthy(v) {
				atLast = append(atLast, jsrt.Undefined)
				continue
			}
			if _, ok := jsrt.Prop(v, "items").([]any); ok {
				atLast = append(atLast, jsrt.Prop(v, "additionalItems"))
			} else {
				atLast = append(atLast, jsrt.Prop(v, "items"))
			}
		}
		set = true
	}
	if set {
		ret.Set("additionalItems", mergers["additionalItems"](atLast))
	}
	if ret.Value("additionalItems") == false {
		if arr, ok := ret.Value("items").([]any); ok {
			var kept []any
			for _, s := range arr {
				if s != false {
					kept = append(kept, s)
				}
			}
			ret.Set("items", kept)
		}
	}
	return deleteUndefinedProps(ret)
}
