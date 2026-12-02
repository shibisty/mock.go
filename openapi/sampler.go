package openapi

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"unicode/utf16"

	"mock/internal/jsonv"
)

// This file ports @stoplight/json-schema-sampler 0.3.0, which Prism uses for static
// (non-dynamic) responses: the first example, default, const or enum value wins, and
// otherwise a fixed sample is built from the schema's types and formats.

// errSchemaTooComplex is json-schema-sampler's SchemaSizeExceededError.
var errSchemaTooComplex = errors.New("schema size exceeded")

type sampleResult struct {
	value     any
	readOnly  any
	writeOnly any
	typ       any // string or nil
}

type sampler struct {
	doc      any
	ticks    int
	maxDepth int
	refCache map[string]bool
	stack    []*jsonv.Object
}

type sampleContext struct {
	propertyName string
	hasName      bool
	depth        int
}

// sample is json-schema-sampler's sample(schema, {ticks: 2500}, doc).
func sample(schema any, doc any) (v any, err error) {
	s := &sampler{doc: doc, ticks: 2500, maxDepth: 15, refCache: map[string]bool{}}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(sampleError); ok {
				v, err = nil, e.err
				return
			}
			panic(r)
		}
	}()
	return s.traverse(schema, nil).value, nil
}

type sampleError struct{ err error }

func (s *sampler) contains(o *jsonv.Object) bool {
	for _, x := range s.stack {
		if x == o {
			return true
		}
	}
	return false
}

func (s *sampler) pop(ctx *sampleContext) {
	if ctx != nil && len(s.stack) > 0 {
		s.stack = s.stack[:len(s.stack)-1]
	}
}

// asSchema views a schema value as an object; booleans and other values act as an
// object without keywords (no identity).
func asSchema(v any) *jsonv.Object {
	if o, ok := v.(*jsonv.Object); ok {
		return o
	}
	return jsonv.NewObject()
}

func (s *sampler) traverse(schemaV any, ctx *sampleContext) sampleResult {
	s.ticks--
	if s.ticks == 0 {
		panic(sampleError{errSchemaTooComplex})
	}
	schema := asSchema(schemaV)
	if s.contains(schema) {
		return circularResult(inferType(schema))
	}
	s.stack = append(s.stack, schema)
	if ctx != nil && ctx.depth > s.maxDepth {
		s.pop(ctx)
		return circularResult(inferType(schema))
	}
	if ref, ok := schema.Value("$ref").(string); ok && schema.Has("$ref") {
		if dec, err := url.PathUnescape(ref); err == nil {
			ref = dec
		}
		ref = strings.TrimPrefix(ref, "#")
		referenced, found := resolvePointer(s.doc, "#"+ref)
		if !found {
			panic(sampleError{fmt.Errorf("Invalid reference token: %s", ref)})
		}
		var res sampleResult
		if !s.refCache[ref] {
			s.refCache[ref] = true
			res = s.traverse(referenced, ctx)
			s.refCache[ref] = false
		} else {
			res = circularResult(inferType(asSchema(referenced)))
		}
		s.pop(ctx)
		return res
	}
	if ex, ok := schema.Get("example"); ok && !jsonv.IsUndefined(ex) {
		s.pop(ctx)
		return sampleResult{value: ex, readOnly: schema.Value("readOnly"), writeOnly: schema.Value("writeOnly"), typ: schema.Value("type")}
	}
	if allOf, ok := schema.Get("allOf"); ok && !jsonv.IsUndefined(allOf) {
		s.pop(ctx)
		into := schema.Clone()
		into.Set("allOf", jsonv.Undefined{})
		return s.allOf(into, allOf, ctx)
	}
	if oneOf, ok := schema.Value("oneOf").([]any); ok && len(oneOf) > 0 {
		s.pop(ctx)
		return s.traverse(oneOf[0], ctx)
	}
	if anyOf, ok := schema.Value("anyOf").([]any); ok && len(anyOf) > 0 {
		s.pop(ctx)
		return s.traverse(anyOf[0], ctx)
	}
	if ifS, thenS := schema.Value("if"), schema.Value("then"); jsonv.Truthy(ifS) && jsonv.Truthy(thenS) {
		return s.traverse(mergeDeep(ifS, thenS), ctx)
	}
	var example any = nil
	var typ any = nil
	if d, ok := schema.Get("default"); ok && !jsonv.IsUndefined(d) {
		example = d
	} else if c, ok := schema.Get("const"); ok && !jsonv.IsUndefined(c) {
		example = c
	} else if enum, ok := schema.Value("enum").([]any); ok && len(enum) > 0 {
		example = enum[0]
	} else if exs, ok := schema.Value("examples").([]any); ok && len(exs) > 0 {
		example = exs[0]
	} else {
		typ = schema.Value("type")
		if a, ok := typ.([]any); ok && len(a) > 0 {
			typ = a[0]
		}
		if !jsonv.Truthy(typ) {
			typ = inferType(schema)
		}
		if t, ok := typ.(string); ok {
			switch t {
			case "array":
				example = s.sampleArray(schema, ctx)
			case "boolean":
				example = true
			case "integer", "number":
				example = sampleNumber(schema)
			case "object":
				example = s.sampleObject(schema, ctx)
			case "string":
				example = sampleString(schema, ctx)
			}
		}
	}
	s.pop(ctx)
	if jsonv.IsUndefined(typ) {
		typ = nil
	}
	return sampleResult{value: example, readOnly: schema.Value("readOnly"), writeOnly: schema.Value("writeOnly"), typ: typ}
}

func circularResult(typ any) sampleResult {
	u := jsonv.Undefined{}
	switch typ {
	case "object":
		return sampleResult{value: jsonv.NewObject(), readOnly: u, writeOnly: u, typ: u}
	case "array":
		return sampleResult{value: []any{}, readOnly: u, writeOnly: u, typ: u}
	}
	return sampleResult{value: u, readOnly: u, writeOnly: u, typ: u}
}

var schemaKeywordTypes = []jsonv.Pair{
	{Key: "multipleOf", Value: "number"}, {Key: "maximum", Value: "number"}, {Key: "exclusiveMaximum", Value: "number"},
	{Key: "minimum", Value: "number"}, {Key: "exclusiveMinimum", Value: "number"},
	{Key: "maxLength", Value: "string"}, {Key: "minLength", Value: "string"}, {Key: "pattern", Value: "string"},
	{Key: "items", Value: "array"}, {Key: "maxItems", Value: "array"}, {Key: "minItems", Value: "array"},
	{Key: "uniqueItems", Value: "array"}, {Key: "additionalItems", Value: "array"},
	{Key: "maxProperties", Value: "object"}, {Key: "minProperties", Value: "object"}, {Key: "required", Value: "object"},
	{Key: "additionalProperties", Value: "object"}, {Key: "properties", Value: "object"},
	{Key: "patternProperties", Value: "object"}, {Key: "dependencies", Value: "object"},
}

// inferType is json-schema-sampler's inferType.
func inferType(schema *jsonv.Object) any {
	if t, ok := schema.Get("type"); ok && !jsonv.IsUndefined(t) {
		if a, ok := t.([]any); ok {
			if len(a) == 0 {
				return nil
			}
			return a[0]
		}
		return t
	}
	for _, kw := range schemaKeywordTypes {
		if v, ok := schema.Get(kw.Key); ok && !jsonv.IsUndefined(v) {
			return kw.Value
		}
	}
	return nil
}

func (s *sampler) allOf(into *jsonv.Object, childrenV any, ctx *sampleContext) sampleResult {
	res := s.traverse(into, nil)
	var subSamples []any
	children, _ := childrenV.([]any)
	for _, child := range children {
		sub := jsonv.FromPairs(jsonv.Pair{Key: "type", Value: res.typ})
		if co, ok := child.(*jsonv.Object); ok {
			sub.Assign(co)
		}
		r := s.traverse(sub, ctx)
		if jsonv.Truthy(res.typ) && jsonv.Truthy(r.typ) && r.typ != res.typ {
			res.typ = r.typ
		}
		if !jsonv.Truthy(res.typ) {
			res.typ = r.typ
		}
		if !jsonv.Truthy(res.readOnly) {
			res.readOnly = r.readOnly
		}
		if !jsonv.Truthy(res.writeOnly) {
			res.writeOnly = r.writeOnly
		}
		if !jsonv.Nullish(r.value) {
			subSamples = append(subSamples, r.value)
		}
	}
	if res.typ == "object" {
		base := res.value
		if !jsonv.Truthy(base) {
			base = jsonv.NewObject()
		}
		args := []any{base}
		for _, sub := range subSamples {
			switch sub.(type) {
			case *jsonv.Object, []any:
				args = append(args, sub)
			}
		}
		res.value = mergeDeep(args...)
		return res
	}
	if len(subSamples) > 0 {
		res.value = subSamples[len(subSamples)-1]
	}
	return res
}

// mergeDeep is json-schema-sampler's utils.mergeDeep.
func mergeDeep(objects ...any) any {
	var prev any
	if _, isArr := objects[len(objects)-1].([]any); isArr {
		prev = []any{}
	} else {
		prev = jsonv.NewObject()
	}
	for _, o := range objects {
		for _, p := range ownEntries(o) {
			pv := getProp(prev, p.Key)
			if isMergeable(pv) && isMergeable(p.Value) {
				prev = setProp(prev, p.Key, mergeDeep(pv, p.Value))
			} else {
				prev = setProp(prev, p.Key, p.Value)
			}
		}
	}
	return prev
}

func isMergeable(v any) bool {
	switch v.(type) {
	case *jsonv.Object, []any:
		return true
	}
	return false
}

func ownEntries(v any) []jsonv.Pair {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Entries()
	case []any:
		out := make([]jsonv.Pair, len(x))
		for i, e := range x {
			out[i] = jsonv.Pair{Key: fmt.Sprint(i), Value: e}
		}
		return out
	case string:
		out := make([]jsonv.Pair, 0, len(x))
		for i, u := range utf16.Encode([]rune(x)) {
			out = append(out, jsonv.Pair{Key: fmt.Sprint(i), Value: string(utf16.Decode([]uint16{u}))})
		}
		return out
	}
	return nil
}

func getProp(v any, k string) any {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Value(k)
	case []any:
		if i, ok := arrayIndex(k); ok && i < len(x) {
			return x[i]
		}
	}
	return jsonv.Undefined{}
}

func setProp(v any, k string, val any) any {
	switch x := v.(type) {
	case *jsonv.Object:
		x.Set(k, val)
		return x
	case []any:
		if i, ok := arrayIndex(k); ok {
			for len(x) <= i {
				x = append(x, jsonv.Undefined{})
			}
			x[i] = val
		}
		return x
	}
	return v
}

func arrayIndex(k string) (int, bool) {
	var n int
	if _, err := fmt.Sscan(k, &n); err != nil || fmt.Sprint(n) != k || n < 0 {
		return 0, false
	}
	return n, true
}

func (s *sampler) sampleArray(schema *jsonv.Object, ctx *sampleContext) any {
	depth := 1
	if ctx != nil && ctx.depth != 0 {
		depth = ctx.depth
	}
	maxItems := math.Inf(1)
	if schema.Has("maxItems") {
		maxItems = jsonv.ToNumber(schema.Value("maxItems"))
	}
	minItems := 1.0
	if m := jsonv.ToNumber(schema.Value("minItems")); jsonv.Truthy(schema.Value("minItems")) && !math.IsNaN(m) {
		minItems = m
	}
	length := math.Min(maxItems, minItems)
	items := schema.Value("items")
	if !jsonv.Truthy(items) {
		items = schema.Value("contains")
	}
	tuple, isTuple := items.([]any)
	if isTuple {
		length = math.Max(length, float64(len(tuple)))
	}
	res := []any{}
	if !jsonv.Truthy(items) {
		return res
	}
	_, itemsIsTuple := schema.Value("items").([]any)
	for i := 0; float64(i) < length; i++ {
		var item any
		if itemsIsTuple {
			if i < len(tuple) && jsonv.Truthy(tuple[i]) {
				item = tuple[i]
			} else {
				item = jsonv.NewObject()
			}
		} else {
			item = items
		}
		r := s.traverse(item, &sampleContext{depth: depth + 1})
		res = append(res, r.value)
	}
	return res
}

func (s *sampler) sampleObject(schema *jsonv.Object, ctx *sampleContext) any {
	res := jsonv.NewObject()
	depth := 1
	if ctx != nil && ctx.depth != 0 {
		depth = ctx.depth
	}
	if props, ok := schema.Value("properties").(*jsonv.Object); ok {
		for _, name := range props.Keys() {
			r := s.traverse(props.Value(name), &sampleContext{propertyName: name, hasName: true, depth: depth + 1})
			res.Set(name, r.value)
		}
	} else if props, ok := schema.Value("properties").([]any); ok {
		for i, p := range props {
			name := fmt.Sprint(i)
			r := s.traverse(p, &sampleContext{propertyName: name, hasName: true, depth: depth + 1})
			res.Set(name, r.value)
		}
	}
	if ap, ok := schema.Value("additionalProperties").(*jsonv.Object); ok {
		res.Set("property1", s.traverse(ap, &sampleContext{depth: depth + 1}).value)
		res.Set("property2", s.traverse(ap, &sampleContext{depth: depth + 1}).value)
	}
	return res
}

func sampleNumber(schema *jsonv.Object) any {
	if v, ok := schema.Get("minimum"); ok {
		return v
	}
	res := 0.0
	if v, ok := schema.Get("exclusiveMinimum"); ok {
		res = jsonv.ToNumber(v) + 1
		if xm, ok := schema.Value("exclusiveMaximum").(float64); ok && res == xm {
			res = (res + xm - 1) / 2
		}
	} else if v, ok := schema.Get("exclusiveMaximum"); ok {
		res = jsonv.ToNumber(v) - 1
	} else if v, ok := schema.Get("maximum"); ok {
		return v
	}
	return res
}

func ensureMinLength(sample string, min int) string {
	n := len(utf16.Encode([]rune(sample)))
	if min > n {
		rep := strings.Repeat(sample, min/n+1)
		return utf16Slice(rep, 0, min)
	}
	return sample
}

func utf16Slice(s string, from, to int) string {
	u := utf16.Encode([]rune(s))
	if to > len(u) {
		to = len(u)
	}
	if from > to {
		from = to
	}
	return string(utf16.Decode(u[from:to]))
}

func sampleString(schema *jsonv.Object, ctx *sampleContext) any {
	format, _ := schema.Value("format").(string)
	minLen := toInt32(schema.Value("minLength"))
	maxV := schema.Value("maxLength")
	switch format {
	case "email":
		return "user@example.com"
	case "idn-email":
		return "пользователь@пример.ру"
	case "password":
		res := "pa$$word"
		if minLen > len(res) {
			res += "_"
			pad := ensureMinLength("qwerty!@#$%^123456", minLen-len(res))
			res += utf16Slice(pad, 0, minLen-len(res))
		}
		return res
	case "date-time":
		return "2019-08-24T14:15:22Z"
	case "date":
		return "2019-08-24"
	case "time":
		return "14:15:22Z"
	case "ipv4":
		return "192.168.0.1"
	case "ipv6":
		return "2001:0db8:85a3:0000:0000:8a2e:0370:7334"
	case "hostname":
		return "example.com"
	case "idn-hostname":
		return "пример.ру"
	case "iri":
		return "http://пример.ру"
	case "iri-reference":
		return "../словарь"
	case "uri":
		return "http://example.com"
	case "uri-reference":
		return "../dictionary"
	case "uri-template":
		return "http://example.com/{endpoint}"
	case "uuid":
		name := "id"
		if ctx != nil && ctx.hasName && ctx.propertyName != "" {
			name = ctx.propertyName
		}
		return samplerUUID(name)
	case "json-pointer":
		return "/json/pointer"
	case "relative-json-pointer":
		return "1/relative/json/pointer"
	case "regex":
		return "/regex/"
	}
	res := ensureMinLength("string", minLen)
	if jsonv.Truthy(maxV) {
		max := jsonv.ToNumber(maxV)
		if float64(len(utf16.Encode([]rune(res)))) > max {
			res = utf16Slice(res, 0, int(max))
		}
	}
	return res
}

// toInt32 is JavaScript's v | 0.
func toInt32(v any) int {
	f := jsonv.ToNumber(v)
	if jsonv.IsUndefined(v) {
		return 0
	}
	if _, isObj := v.(*jsonv.Object); isObj {
		return 0
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return int(int32(uint32(int64(math.Trunc(f)))))
}

// samplerUUID is json-schema-sampler's deterministic uuid(str).
func samplerUUID(s string) string {
	var hash int32
	for _, u := range utf16.Encode([]rune(s)) {
		hash = (hash << 5) - hash + int32(u)
	}
	random := jsf32(uint32(hash), uint32(hash), uint32(hash), uint32(hash))
	var b strings.Builder
	for _, c := range "xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx" {
		if c != 'x' && c != 'y' {
			b.WriteRune(c)
			continue
		}
		r := int(math.Mod(random()*16, 16))
		if c == 'y' {
			r = r&0x3 | 0x8
		}
		b.WriteString(fmt.Sprintf("%x", r))
	}
	return b.String()
}

func jsf32(a, b, c, d uint32) func() float64 {
	return func() float64 {
		t := a - (b<<27 | b>>5)
		a = b ^ (c<<17 | c>>15)
		b = c + d
		c = d + t
		d = a + t
		return float64(d) / 4294967296
	}
}
