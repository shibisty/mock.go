// Package pmjsf is a port of the json-schema-faker 0.5.0-rc15 that openapi-to-postmanv2
// bundles (assets/json-schema-faker.js), with Postman's changes: "string" for strings,
// key_0, key_1… for additional properties, examples used only when they validate, the
// rcv.41 objectType, and the opt-in reuse of identical sub-schemas for large schemas.
//
// Values are jsonv values. The port follows the bundle statement by statement so that the
// same random sequence gives the same data.
package pmjsf

import (
	"math"
	"strconv"
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// Generator is json-schema-faker with the options openapi-to-postmanv2 sets.
type Generator struct {
	// Random is option('random'); MathRandom is Math.random (anyValue calls it). In
	// openapi-to-postmanv2 both are Math.random.
	Random     func() float64
	MathRandom func() float64
	// Now is the current time in milliseconds since the epoch (new Date()).
	Now func() float64
	// ValidateExample reports whether an example is valid for a schema
	// (validateSchema(schema, example, {ignoreUnresolvedVariables: true}) is empty).
	ValidateExample func(schema *jsonv.Object, example any) bool

	UseExamplesValue         bool
	DefaultMinItems          float64
	DefaultMaxItems          float64
	MaxItems                 float64
	ReuseIdenticalSubSchemas bool

	// state of one run
	reduceCache map[any]any
	gens        map[*jsonv.Object]*generator
	thunks      map[*jsonv.Object]func() any
	reuseCache  map[*jsonv.Object]any
	suspend     int
	stateful    int
}

// New returns a generator with openapi-to-postmanv2's options.
func New(random func() float64) *Generator {
	return &Generator{Random: random, MathRandom: random, DefaultMinItems: 2, DefaultMaxItems: 2, MaxItems: 20}
}

const (
	optMinItems   = 1.0
	optMaxLength  = 256.0
	randExpMax    = 10
	mostNearDate  = 2524608000000
	minInteger    = 0.0
	maxInteger    = 10000.0
	minNumber     = 0.0
	maxNumber     = 100.0
	optionalsProb = 1.0
)

var allTypes = []string{"array", "object", "integer", "number", "string", "boolean", "null"}

// Generate is jsf(schema, null, cache): fake data for the schema, or the error it throws.
func (g *Generator) Generate(schema any) (value any, err error) {
	g.reduceCache = map[any]any{}
	g.gens = map[*jsonv.Object]*generator{}
	g.thunks = map[*jsonv.Object]func() any{}
	g.reuseCache = nil
	if g.ReuseIdenticalSubSchemas {
		g.reuseCache = map[*jsonv.Object]any{}
	}
	g.suspend, g.stateful = 0, 0
	defer func() {
		g.reduceCache, g.gens, g.thunks, g.reuseCache = nil, nil, nil, nil
	}()
	if e := jsrt.Catch(func() {
		root := g.deref(schema)
		value = g.traverse(root, nil, nil)
	}); e != nil {
		return nil, e
	}
	return value, nil
}

// ---- random ----

func (g *Generator) pick(n int) int { return int(math.Floor(g.Random() * float64(n))) }

// pickValue is random.pick(list): undefined for an empty list (a number is drawn anyway).
func (g *Generator) pickValue(list []any) any {
	i := g.pick(len(list))
	if i < len(list) {
		return list[i]
	}
	return jsrt.Undefined
}

func (g *Generator) shuffle(list []string) []string {
	cp := append([]string(nil), list...)
	for length := len(cp); length > 0; {
		key := int(math.Floor(g.Random() * float64(length)))
		length--
		cp[length], cp[key] = cp[key], cp[length]
	}
	return cp
}

func (g *Generator) getRandom(min, max float64) float64 { return float64(g.Random()*(max-min)) + min } // no FMA on arm64

// number is random.number(min, max, defMin, defMax, hasPrecision); NaN stands for undefined.
func (g *Generator) number(min, max, defMin, defMax float64, hasPrecision bool) float64 {
	if math.IsNaN(defMin) {
		defMin = minNumber
	}
	if math.IsNaN(defMax) {
		defMax = maxNumber
	}
	if math.IsNaN(min) {
		min = defMin
	}
	if math.IsNaN(max) {
		max = defMax
	}
	if max < min {
		max += min
	}
	result := g.getRandom(min, max)
	if !hasPrecision {
		return jsrt.Round(result)
	}
	return result
}

func (g *Generator) num(min, max float64) float64 {
	return g.number(min, max, math.NaN(), math.NaN(), false)
}

func (g *Generator) by(step string) float64 {
	switch step {
	case "seconds":
		return g.num(0, 60) * 60
	case "minutes":
		return g.num(15, 50) * 612
	case "hours":
		return g.num(12, 72) * 36123
	case "days":
		return g.num(7, 30) * 86412345
	case "weeks":
		return g.num(4, 52) * 604812345
	case "months":
		return g.num(2, 13) * 2592012345
	case "years":
		return g.num(1, 20) * 31104012345
	}
	return math.NaN()
}

func (g *Generator) date() jsDate {
	now := g.Now()
	days := g.num(-1000, mostNearDate)
	return timeClip(now - days)
}

func (g *Generator) randexp(value any) string {
	s, ok := value.(string)
	if !ok {
		jsrt.Throw("Error", "Expected a regexp or string")
	}
	re := &randExp{max: randExpMax, randInt: func(a, b int) int {
		return a + int(math.Floor(g.Random()*float64(1+b-a)))
	}}
	return re.gen(s)
}

// ---- utils ----

func get(v any, k string) any { return jsrt.Prop(v, k) }

func defined(v any) bool { return !jsrt.IsUndef(v) }

func hasProperties(obj any, props ...string) bool {
	for _, p := range props {
		if defined(get(obj, p)) {
			return true
		}
	}
	return false
}

// typecast is utils.typecast.
func (g *Generator) typecast(schema *jsonv.Object, callback func(minLength, maxLength any) any) any {
	minLength, maxLength := jsrt.Undefined, jsrt.Undefined
	typ := schema.Value("type")
	switch typ {
	case "integer", "number":
		var pMin, pMax any = jsrt.Undefined, jsrt.Undefined
		if v := schema.Value("minimum"); defined(v) {
			pMin = v
		}
		if v := schema.Value("maximum"); defined(v) {
			pMax = v
		}
		if enum := schema.Value("enum"); jsrt.Truthy(enum) {
			var minV any = 0.0
			if jsrt.Truthy(pMin) {
				minV = pMin
			}
			min := math.Max(jsrt.ToNumber(minV), 0)
			var maxV any = math.Inf(1)
			if jsrt.Truthy(pMax) {
				maxV = pMax
			}
			max := math.Min(jsrt.ToNumber(maxV), math.Inf(1))
			minA := handleExclusiveMinimum(schema, min)
			maxA := handleExclusiveMaximum(schema, max)
			list, ok := enum.([]any)
			if !ok {
				jsrt.Throw("TypeError", "schema.enum.filter is not a function")
			}
			var kept []any
			for _, x := range list {
				if jsrt.GreaterEq(x, minA) && jsrt.LessEq(x, maxA) {
					kept = append(kept, x)
				}
			}
			if kept == nil {
				kept = []any{}
			}
			schema.Set("enum", kept)
		}
	case "string":
		if v := schema.Value("minLength"); defined(v) {
			minLength = v
		}
		if v := schema.Value("maxLength"); defined(v) {
			maxLength = v
		}
		if defined(maxLength) && jsrt.Greater(maxLength, optMaxLength) {
			maxLength = optMaxLength
		}
	}
	value := callback(minLength, maxLength)
	if jsrt.Truthy(schema.Value("nullable")) && value == nil {
		return value
	}
	switch schema.Value("type") {
	case "number":
		value = jsrt.ParseFloat(jsrt.ToString(value))
	case "integer":
		value = jsrt.ParseInt(value)
	case "boolean":
		value = jsrt.Truthy(value)
	case "string":
		s := jsrt.ToString(value)
		var minV any = 0.0
		if jsrt.Truthy(minLength) {
			minV = minLength
		}
		min := math.Max(jsrt.ToNumber(minV), 0)
		var maxV any = math.Inf(1)
		if jsrt.Truthy(maxLength) {
			maxV = maxLength
		}
		max := math.Min(jsrt.ToNumber(maxV), math.Inf(1))
		pattern := jsrt.Truthy(schema.Value("pattern"))
		for float64(jsrt.UTF16Len(s)) < min {
			if pattern && jsrt.UTF16Len(s) != 0 {
				s += s
			} else {
				s += " " + s
			}
		}
		if float64(jsrt.UTF16Len(s)) > max {
			s = jsrt.Substr(s, 0, int(max))
		}
		value = s
	}
	return value
}

func handleExclusiveMaximum(schema *jsonv.Object, max any) any {
	if schema.Has("maximum") {
		max = schema.Value("maximum")
	}
	if schema.Has("exclusiveMaximum") {
		switch e := schema.Value("exclusiveMaximum").(type) {
		case bool:
			if m := schema.Value("multipleOf"); jsrt.Truthy(m) {
				return jsrt.ToNumber(max) - jsrt.ToNumber(m)
			}
			return jsrt.ToNumber(max) - 1
		case float64:
			if m := schema.Value("multipleOf"); jsrt.Truthy(m) {
				return e - jsrt.ToNumber(m)
			}
			return e - 1
		}
	}
	return max
}

func handleExclusiveMinimum(schema *jsonv.Object, min any) any {
	if schema.Has("minimum") {
		min = schema.Value("minimum")
	}
	if schema.Has("exclusiveMinimum") {
		switch e := schema.Value("exclusiveMinimum").(type) {
		case bool:
			if m := schema.Value("multipleOf"); jsrt.Truthy(m) {
				return jsAdd(min, m)
			}
			return jsAdd(min, 1.0)
		case float64:
			if m := schema.Value("multipleOf"); jsrt.Truthy(m) {
				return jsAdd(e, m)
			}
			return e + 1
		}
	}
	return min
}

// jsAdd is a + b.
func jsAdd(a, b any) any {
	_, as := a.(string)
	_, bs := b.(string)
	if as || bs {
		return jsrt.ToString(a) + jsrt.ToString(b)
	}
	return jsrt.ToNumber(a) + jsrt.ToNumber(b)
}

// merge is utils.merge(a, b).
func (g *Generator) merge(a *jsonv.Object, b any) *jsonv.Object {
	bo, ok := b.(*jsonv.Object)
	if !ok {
		// for..in over an array copies its indexes
		if arr, isArr := b.([]any); isArr {
			for i, v := range arr {
				g.mergeKey(a, strconv.Itoa(i), v)
			}
		}
		return a
	}
	if fn, ok := g.thunks[bo]; ok {
		g.thunks[a] = fn
	}
	for _, key := range bo.Keys() {
		g.mergeKey(a, key, bo.Value(key))
	}
	return a
}

func (g *Generator) mergeKey(a *jsonv.Object, key string, bv any) {
	switch x := bv.(type) {
	case []any:
		av, isArr := a.Value(key).([]any)
		if !jsrt.Truthy(a.Value(key)) {
			av, isArr = []any{}, true
		}
		if !isArr {
			// a[key] is not an array: indexOf/push on it would throw or misbehave
			jsrt.Throw("TypeError", "a[key].indexOf is not a function")
		}
		for _, v := range x {
			if jsrt.IndexOf(av, v) == -1 {
				av = append(av, v)
			}
		}
		a.Set(key, av)
	case *jsonv.Object:
		if x == nil {
			a.Set(key, nil)
			return
		}
		if ao, ok := a.Value(key).(*jsonv.Object); ok && ao != nil {
			a.Set(key, g.merge(ao, x))
		} else {
			a.Set(key, g.merge(jsonv.NewObject(), x))
		}
	default:
		a.Set(key, bv)
	}
}

// clean is utils.clean(obj, isArray, requiredProps).
func clean(obj any, isArray bool, required any) any {
	switch x := obj.(type) {
	case []any:
		out := []any{}
		for _, v := range x {
			if c := clean(v, true, required); defined(c) {
				out = append(out, c)
			}
		}
		return out
	case *jsonv.Object:
		if x == nil {
			return obj
		}
		for _, k := range append([]string(nil), x.Keys()...) {
			if !jsrt.Truthy(required) || !requiredHas(required, k) {
				if arr, ok := x.Value(k).([]any); ok && len(arr) == 0 {
					x.Delete(k)
				}
			} else {
				x.Set(k, clean(x.Value(k), false, nil))
			}
		}
		if x.Len() == 0 && isArray {
			return jsrt.Undefined
		}
		return x
	}
	return obj
}

// requiredHas is requiredProps.indexOf(k) !== -1.
func requiredHas(required any, k string) bool {
	switch r := required.(type) {
	case []any:
		return jsrt.IndexOf(r, k) != -1
	case string:
		return strings.Contains(r, k)
	}
	jsrt.Throw("TypeError", "requiredProps.indexOf is not a function")
	return false
}

func (g *Generator) anyValue() any {
	a, b := g.MathRandom(), g.MathRandom()
	list := []any{false, true, nil, -1.0, math.NaN(), math.Pi, math.Inf(1), jsrt.Undefined, []any{}, jsonv.NewObject(), a, jsrt.Substr(toRadix36(b), 2, 1<<30)}
	return list[g.pick(len(list))]
}

// notValue is utils.notValue(schema, parent).
func (g *Generator) notValue(schema, parent *jsonv.Object) *jsonv.Object {
	cp := g.merge(jsonv.NewObject(), parent)
	if v := schema.Value("minimum"); defined(v) {
		cp.Set("maximum", v)
		cp.Set("exclusiveMaximum", true)
	}
	if v := schema.Value("maximum"); defined(v) {
		if jsrt.Greater(v, cp.Value("maximum")) {
			cp.Set("minimum", 0.0)
		} else {
			cp.Set("minimum", v)
		}
		cp.Set("exclusiveMinimum", true)
	}
	if v := schema.Value("minLength"); defined(v) {
		cp.Set("maxLength", v)
	}
	if v := schema.Value("maxLength"); defined(v) {
		if jsrt.Greater(v, cp.Value("maxLength")) {
			cp.Set("minLength", 0.0)
		} else {
			cp.Set("minLength", v)
		}
	}
	if t := schema.Value("type"); jsrt.Truthy(t) {
		var types []string
		for _, x := range allTypes {
			if x == "number" || x == "integer" {
				if t != "number" && t != "integer" {
					types = append(types, x)
				}
				continue
			}
			if !jsrt.StrictEqual(x, t) {
				types = append(types, x)
			}
		}
		idx := g.pick(len(types))
		if idx < len(types) {
			cp.Set("type", types[idx])
		} else {
			cp.Set("type", jsrt.Undefined)
		}
	} else if enum := schema.Value("enum"); jsrt.Truthy(enum) {
		list, _ := enum.([]any)
		var value any
		for {
			value = g.anyValue()
			if jsrt.IndexOf(list, value) == -1 {
				break
			}
		}
		cp.Set("enum", []any{value})
	}
	if req, ok := schema.Value("required").([]any); ok {
		if props, ok := cp.Value("properties").(*jsonv.Object); ok && props != nil {
			for _, p := range req {
				props.Delete(jsrt.ToString(p))
			}
		}
	}
	return cp
}

// validateEnum is utils.validate(value, schemas).
func validateEnum(value any, schemas []any) bool {
	for _, x := range schemas {
		ok := false
		if v := get(x, "minimum"); defined(v) && jsrt.GreaterEq(value, v) {
			ok = true
		} else if v := get(x, "maximum"); defined(v) && jsrt.LessEq(value, v) {
			ok = true
		}
		if !ok {
			return true
		}
	}
	return false
}

func isKey(prop string) bool {
	return prop == "enum" || prop == "default" || prop == "required" || prop == "definitions"
}

// omitProps is utils.omitProps(obj, props).
func (g *Generator) omitProps(obj *jsonv.Object, props ...string) *jsonv.Object {
	cp := jsonv.NewObject()
	for _, k := range obj.Keys() {
		if jsrt.IncludesString(props, k) {
			continue
		}
		v := obj.Value(k)
		switch x := v.(type) {
		case []any:
			cp.Set(k, append([]any{}, x...))
		case *jsonv.Object:
			if x == nil {
				cp.Set(k, g.merge(jsonv.NewObject(), nil))
			} else {
				cp.Set(k, g.merge(jsonv.NewObject(), x))
			}
		default:
			if v == nil {
				cp.Set(k, jsonv.NewObject())
			} else {
				cp.Set(k, v)
			}
		}
	}
	return cp
}

// short is utils.short (only its use in error messages matters).
func short(v any) string {
	s, _ := jsonv.Stringify(v)
	return s
}

func parseError(msg string, path []string) {
	panic(&jsrt.Error{Name: "ParseError", Message: msg, Path: path, HasPath: true})
}

// ---- inferType ----

var inferredOrder = []string{"array", "integer", "object", "string", "number"}

var inferredProperties = map[string][]string{
	"array":   {"additionalItems", "items", "maxItems", "minItems", "uniqueItems"},
	"integer": {"exclusiveMaximum", "exclusiveMinimum", "maximum", "minimum", "multipleOf"},
	"object":  {"additionalProperties", "dependencies", "maxProperties", "minProperties", "patternProperties", "properties", "required"},
	"string":  {"maxLength", "minLength", "pattern"},
	"number":  {"exclusiveMaximum", "exclusiveMinimum", "maximum", "minimum", "multipleOf"},
}

var subschemaProperties = []string{"additionalItems", "items", "additionalProperties", "dependencies", "patternProperties", "properties"}

func inferType(obj any, path []string) string {
	last := ""
	hasLast := len(path) > 0
	if hasLast {
		last = path[len(path)-1]
	}
	isSub := hasLast && jsrt.IncludesString(subschemaProperties, last)
	for _, typ := range inferredOrder {
		for _, prop := range jsrt.Keys(obj) {
			if jsrt.IncludesString(inferredProperties[typ], prop) && !isSub {
				return typ
			}
		}
	}
	return ""
}

func appendPath(path []string, parts ...string) []string {
	return append(append([]string(nil), path...), parts...)
}
