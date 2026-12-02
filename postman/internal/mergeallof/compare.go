package mergeallof

import (
	"math"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// json-schema-compare 0.2.2: whether two schemas are equivalent.

func undef(v any) bool { return jsrt.IsUndef(v) }

func undefEmpty(v any) bool {
	if undef(v) {
		return true
	}
	a, ok := v.([]any)
	return ok && len(a) == 0
}

func asList(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case *jsonv.Object:
		var out []any
		for _, k := range x.Keys() {
			out = append(out, x.Value(k))
		}
		return out
	case string:
		var out []any
		for _, k := range jsrt.Keys(x) {
			out = append(out, jsrt.Prop(x, k))
		}
		return out
	}
	return nil
}

// stringArrayOf is sortBy(uniq(arr)).
func stringArrayOf(v any) []any { return jsrt.SortBy(jsrt.Uniq(asList(v))) }

func undefArrayEqual(a, b any) bool {
	if undefEmpty(a) && undefEmpty(b) {
		return true
	}
	return jsrt.IsEqual(nonNil(stringArrayOf(a)), nonNil(stringArrayOf(b)))
}

func nonNil(a []any) []any {
	if a == nil {
		return []any{}
	}
	return a
}

func unsortedNormalizedArray(a, b any) bool {
	if _, ok := a.([]any); !ok {
		a = []any{a}
	}
	if _, ok := b.([]any); !ok {
		b = []any{b}
	}
	return jsrt.IsEqual(nonNil(stringArrayOf(a)), nonNil(stringArrayOf(b)))
}

func emptyObjUndef(v any) bool {
	return undef(v) || jsrt.IsEqual(v, jsonv.NewObject())
}

func schemaGroup(a, b any) bool {
	allProps := jsrt.UniqStrings(append(keysOf(a), keysOf(b)...))
	if emptyObjUndef(a) && emptyObjUndef(b) {
		return true
	} else if emptyObjUndef(a) && len(keysOf(b)) > 0 {
		return false
	} else if emptyObjUndef(b) && len(keysOf(a)) > 0 {
		return false
	}
	for _, key := range allProps {
		aVal, bVal := jsrt.Prop(a, key), jsrt.Prop(b, key)
		_, aArr := aVal.([]any)
		_, bArr := bVal.([]any)
		if aArr && bArr {
			if !jsrt.IsEqual(nonNil(stringArrayOf(a)), nonNil(stringArrayOf(b))) {
				return false
			}
			continue
		} else if aArr != bArr {
			return false
		}
		if !keyValEqual(a, b, key) {
			return false
		}
	}
	return true
}

func keyValEqual(a, b any, key string) bool {
	return jsrt.Truthy(b) && jsrt.HasOwn(b, key) && jsrt.Truthy(a) && jsrt.HasOwn(a, key) && compare(jsrt.Prop(a, key), jsrt.Prop(b, key))
}

func itemsEqual(a, b any) bool {
	_, ao := a.(*jsonv.Object)
	_, bo := b.(*jsonv.Object)
	if ao && bo {
		return compare(a, b)
	}
	_, aa := a.([]any)
	_, ba := b.([]any)
	if aa && ba {
		return schemaGroup(a, b)
	}
	return jsrt.IsEqual(a, b)
}

func unsortedArray(a, b any) bool {
	ua := jsrt.UniqWith(asList(a), compare)
	ub := jsrt.UniqWith(asList(b), compare)
	inter := 0
	var seen []any
	for _, x := range ua {
		for _, y := range ub {
			if compare(x, y) {
				dup := false
				for _, s := range seen {
					if compare(s, x) {
						dup = true
					}
				}
				if !dup {
					seen = append(seen, x)
					inter++
				}
				break
			}
		}
	}
	return float64(inter) == math.Max(float64(len(ua)), float64(len(ub)))
}

func undefAndZero(a, b any) bool {
	return (undef(a) && b == 0.0) || (undef(b) && a == 0.0) || jsrt.IsEqual(a, b)
}

func falseUndefined(a, b any) bool {
	return (undef(a) && b == false) || (undef(b) && a == false) || jsrt.IsEqual(a, b)
}

var comparers map[string]func(a, b any) bool

func init() {
	comparers = map[string]func(a, b any) bool{
		"title":             jsrt.IsEqual,
		"uniqueItems":       falseUndefined,
		"minLength":         undefAndZero,
		"minItems":          undefAndZero,
		"minProperties":     undefAndZero,
		"required":          undefArrayEqual,
		"enum":              undefArrayEqual,
		"type":              unsortedNormalizedArray,
		"items":             itemsEqual,
		"anyOf":             unsortedArray,
		"allOf":             unsortedArray,
		"oneOf":             unsortedArray,
		"properties":        schemaGroup,
		"patternProperties": schemaGroup,
		"dependencies":      schemaGroup,
	}
}

var acceptsUndefined = []string{"properties", "patternProperties", "dependencies", "uniqueItems", "minLength", "minItems", "minProperties", "required"}

var compareSchemaProps = []string{"additionalProperties", "additionalItems", "contains", "propertyNames", "not"}

func emptySchema(v any) bool { return undef(v) || jsrt.IsEqual(v, jsonv.NewObject()) || v == true }

func isSchemaOrUndef(v any) bool { return undef(v) || isSchema(v) }

// compare is json-schema-compare's compare(a, b).
func compare(a, b any) bool {
	if emptySchema(a) && emptySchema(b) {
		return true
	}
	if !isSchemaOrUndef(a) || !isSchemaOrUndef(b) {
		jsrt.Throw("Error", "Either of the values are not a JSON schema.")
	}
	if ao, ok := a.(*jsonv.Object); ok {
		if bo, ok := b.(*jsonv.Object); ok && ao == bo {
			return true
		}
	}
	if ab, ok := a.(bool); ok {
		if bb, ok := b.(bool); ok {
			return ab == bb
		}
	}
	if (undef(a) && b == false) || (undef(b) && a == false) {
		return false
	}
	if undef(a) != undef(b) {
		return false
	}
	allKeys := jsrt.UniqStrings(append(jsrt.Keys(a), jsrt.Keys(b)...))
	if len(allKeys) == 0 {
		return true
	}
	for _, key := range allKeys {
		aV, bV := jsrt.Prop(a, key), jsrt.Prop(b, key)
		if jsrt.IncludesString(compareSchemaProps, key) {
			if !compare(aV, bV) {
				return false
			}
			continue
		}
		comparer, ok := comparers[key]
		if !ok {
			comparer = jsrt.IsEqual
		}
		if jsrt.IsEqual(aV, bV) {
			continue
		}
		if !jsrt.IncludesString(acceptsUndefined, key) {
			if jsrt.HasOwn(a, key) != jsrt.HasOwn(b, key) {
				if !jsrt.StrictEqual(aV, bV) {
					return false
				}
				continue
			}
		}
		if !comparer(aV, bV) {
			return false
		}
	}
	return true
}
