package openapi

import (
	"math"

	"mock/internal/jsonv"
)

// schemaConverter is http-spec's translateSchemaObject/convertSchema: it turns an OpenAPI
// Schema Object into a JSON Schema (draft 7 unless the document names a dialect).
type schemaConverter struct {
	root      any
	dialect   string // jsonSchemaDialect of an OpenAPI 3.1 document
	processed map[*jsonv.Object]*jsonv.Object
}

var schemaStructs = []string{"allOf", "anyOf", "oneOf", "not", "items", "additionalProperties", "additionalItems"}

// translate converts a top-level schema.
func (c *schemaConverter) translate(schema any) *jsonv.Object {
	s, ok := schema.(*jsonv.Object)
	if !ok {
		return jsonv.NewObject()
	}
	if _, target, ok := isRef(s); ok {
		resolved, found := resolvePointer(c.root, target)
		if r, isObj := resolved.(*jsonv.Object); found && isObj {
			if _, _, stillRef := isRef(r); !stillRef {
				s = r
			} else {
				return s
			}
		} else {
			return s
		}
	}
	if cached, ok := c.processed[s]; ok {
		return cached
	}
	var out *jsonv.Object
	if c.dialect != "" {
		out = jsonv.FromPairs(jsonv.Pair{Key: "$schema", Value: c.dialect})
		for _, p := range s.Entries() {
			out.Set(p.Key, p.Value)
		}
	} else {
		out = c.convert(s)
		out.Set("$schema", "http://json-schema.org/draft-07/schema#")
	}
	c.processed[s] = out
	return out
}

func (c *schemaConverter) convert(schema *jsonv.Object) *jsonv.Object {
	if _, _, ok := isRef(schema); ok {
		return schema.Clone() // syncReferenceObject: a new object each time
	}
	if done, ok := c.processed[schema]; ok {
		return done
	}
	s := schema.Clone()
	c.processed[schema] = s
	for _, key := range schemaStructs {
		v, ok := s.Get(key)
		if !ok {
			continue
		}
		switch x := v.(type) {
		case []any:
			out := make([]any, 0, len(x))
			for _, e := range x {
				if eo, ok := e.(*jsonv.Object); ok {
					out = append(out, c.convert(eo))
				} else if a, ok := e.([]any); ok {
					out = append(out, a) // arrays are objects to typeof, kept as they are
				}
			}
			s.Set(key, out)
		case *jsonv.Object:
			s.Set(key, c.convert(x))
		}
	}
	if props, ok := s.Value("properties").(*jsonv.Object); ok {
		np := props.Clone()
		for _, k := range np.Keys() {
			if po, ok := np.Value(k).(*jsonv.Object); ok {
				np.Set(k, c.convert(po))
			}
		}
		s.Set("properties", np)
	}
	convertKeywords(s)
	return s
}

// convertKeywords applies http-spec's keyword converters in their declaration order.
func convertKeywords(s *jsonv.Object) {
	for _, k := range []string{"x-example", "example"} {
		if v, ok := s.Get(k); ok {
			s.Set("examples", []any{v})
			s.Delete(k)
		}
	}
	if v, ok := s.Get("id"); ok {
		s.Delete("id")
		if id, isStr := v.(string); isStr {
			s.Set("$id", id)
		}
	}
	if s.Has("format") {
		convertFormat(s)
	}
	for _, k := range []string{"x-nullable", "nullable"} {
		if s.Has(k) {
			convertNullable(s, k)
		}
	}
	for _, kw := range [][2]string{{"exclusiveMinimum", "minimum"}, {"exclusiveMaximum", "maximum"}} {
		v, ok := s.Get(kw[0])
		if !ok {
			continue
		}
		if _, isNum := v.(float64); isNum {
			continue
		}
		limit, isNum := s.Value(kw[1]).(float64)
		if v != true || !isNum {
			s.Delete(kw[0])
		} else {
			s.Set(kw[0], limit)
			s.Delete(kw[1])
		}
	}
}

const maxSafeInteger = 9007199254740991

func convertFormat(s *jsonv.Object) {
	format, ok := s.Value("format").(string)
	if !ok {
		return
	}
	numberRange := func(min, max float64) {
		s.Set("minimum", math.Max(asNumber(s.Value("minimum"), min), min))
		s.Set("maximum", math.Min(asNumber(s.Value("maximum"), max), max))
	}
	switch format {
	case "int32":
		numberRange(-(1 << 31), 1<<31-1)
	case "int64":
		numberRange(-maxSafeInteger, maxSafeInteger)
	case "float":
		numberRange(-math.Pow(2, 128), math.Pow(2, 128)-1)
	case "double":
		numberRange(-math.MaxFloat64, math.MaxFloat64)
	case "byte":
		s.Set("pattern", `^[\w\d+\/=]*$`)
	case "base64":
		s.Set("contentEncoding", "base64")
		s.Delete("format")
	case "binary":
		s.Set("contentMediaType", "application/octet-stream")
		s.Delete("format")
	}
}

// asNumber is http-spec's asActualNumber: Number(v), or the default when that is NaN.
func asNumber(v any, def float64) float64 {
	var n float64
	if jsonv.IsUndefined(v) {
		n = math.NaN()
	} else if _, isObj := v.(*jsonv.Object); isObj {
		n = math.NaN()
	} else {
		n = jsonv.ToNumber(v)
	}
	if math.IsNaN(n) {
		return def
	}
	return n
}

var jsonSchemaTypes = map[string]bool{"string": true, "number": true, "integer": true, "boolean": true, "object": true, "array": true, "null": true}

func convertNullable(s *jsonv.Object, keyword string) {
	t, ok := s.Value("type").(string)
	if !ok || !jsonSchemaTypes[t] {
		return
	}
	if s.Value(keyword) == true {
		s.Set("type", []any{t, "null"})
		if enum, ok := s.Value("enum").([]any); ok {
			s.Set("enum", append(append([]any(nil), enum...), nil))
		}
	}
	s.Delete(keyword)
}
