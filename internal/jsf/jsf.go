// Package jsf is a port of json-schema-faker 0.5.8, the generator behind Prism's dynamic
// responses: it builds random data that follows a JSON Schema. Values are jsonv values
// (JavaScript's property order, undefined, float64 numbers).
//
// The port follows json-schema-faker statement by statement, quirks included, so that a
// seeded generator gives the same data: the random source is the one Prism installs
// (seedrandom's ARC4 for a seed), patterns go through a port of randexp, and the "faker"
// keyword calls faker.go, which gives the same values as faker.js for the same seed.
package jsf

import (
	"math"
	"strings"

	"faker"

	"mock/internal/jsonv"
)

// Defaults returns json-schema-faker's default options (api/defaults.mjs). Dates are
// milliseconds since the epoch.
func Defaults() map[string]any {
	return map[string]any{
		"defaultInvalidTypeProduct": jsonv.Undefined{},
		"defaultRandExpMax":         10.0,
		"maxRegexRetry":             100.0,
		"pruneProperties":           []any{},
		"ignoreProperties":          []any{},
		"ignoreMissingRefs":         false,
		"failOnInvalidTypes":        true,
		"failOnInvalidFormat":       true,
		"alwaysFakeOptionals":       false,
		"optionalsProbability":      nil,
		"fixedProbabilities":        false,
		"useExamplesValue":          false,
		"useDefaultValue":           false,
		"requiredOnly":              false,
		"omitNulls":                 false,
		"minItems":                  0.0,
		"maxItems":                  nil,
		"minLength":                 0.0,
		"maxLength":                 nil,
		"resolveJsonPath":           false,
		"reuseProperties":           false,
		"fillProperties":            true,
		"sortProperties":            false,
		"replaceEmptyByRandomValue": false,
		"minDateTime":               jsDate(-2524608000000), // 1889-12-31T00:00:00.000Z
		"maxDateTime":               jsDate(1000),           // 1970-01-01T00:00:01.000Z
		"renderTitle":               true,
		"renderDescription":         true,
		"renderComment":             false,
	}
}

// Generator holds json-schema-faker's options and extensions (its module state).
type Generator struct {
	opts map[string]any
	// random is option("random"); mathRandom stands for Math.random, which json-schema-faker
	// calls for decimal multipleOf values and "not" values. Both default to the same
	// source.
	random     func() float64
	mathRandom func() float64
	faker      *faker.Faker
	// RefRoot, when set, is where local $refs ("#/...") are looked up instead of the
	// schema itself: the document a schema was taken from. Each generation works on its own
	// copy.
	RefRoot any
}

// New returns a generator with the default options and the given random source.
func New(random func() float64) *Generator {
	return &Generator{opts: Defaults(), random: random, mathRandom: random}
}

// Option sets an option (jsf.option(name, value)); values are jsonv values.
func (g *Generator) Option(name string, value any) {
	if jsonv.IsUndefined(value) {
		return
	}
	g.opts[name] = value
}

// SetRandom replaces the random source (option "random") and Math.random.
func (g *Generator) SetRandom(random func() float64) {
	g.random, g.mathRandom = random, random
}

// SetFaker installs faker for the "faker" keyword (jsf.extend("faker", () => faker)).
func (g *Generator) SetFaker(f *faker.Faker) { g.faker = f }

func (g *Generator) opt(name string) any {
	v, ok := g.opts[name]
	if !ok {
		return jsonv.Undefined{}
	}
	return v
}

// Error is a generation error; Message is what json-schema-faker's error says.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Generate is JSONSchemaFaker.generate(schema, refs).
func (g *Generator) Generate(schema any, refs []any) (value any, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(*jsError)
			if !ok {
				panic(r)
			}
			value, err = nil, &Error{Message: e.Message}
		}
	}()
	return g.run(g.getRefs(refs, schema), schema), nil
}

func (g *Generator) getRefs(refs []any, schema any) map[string]any {
	out := map[string]any{}
	for _, r := range refs {
		if o, ok := r.(*jsonv.Object); ok {
			id := o.Value("$id")
			if !jsonv.Truthy(id) {
				id = o.Value("id")
			}
			out[jsonv.ToString(id)] = o
		}
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case []any:
			for _, e := range x {
				walk(e)
			}
		case *jsonv.Object:
			id := x.Value("$id")
			if !jsonv.Truthy(id) {
				id = x.Value("id")
			}
			if s, ok := id.(string); ok {
				if !jsonv.Truthy(out[s]) {
					out[s] = x
				}
			}
			for _, k := range x.Keys() {
				walk(x.Value(k))
			}
		}
	}
	for _, r := range refs {
		walk(r)
	}
	walk(schema)
	return out
}

// ctx is one generation: the state buildResolveSchema keeps in its closure, plus the
// hidden generate functions json-schema-faker defines on schema objects.
type ctx struct {
	g                        *Generator
	refs                     map[string]any
	schema                   any // the schema given to run, where local $refs are looked up
	refDepthMin, refDepthMax float64
	seenRefs                 map[string]float64
	depth                    float64
	lastRef                  string
	hasLastRef               bool
	lastPath                 []string
	hasLastPath              bool
	generate                 map[*jsonv.Object]func(root any, path []string) any
	refRootCopy              any
	anyTypeSchema            *jsonv.Object
}

// thunkFn is a thunk returned for oneOf/anyOf schemas: it is stored as the value of the
// "thunk" property, as json-schema-faker stores a function there.
type thunkFn func(root any) *jsonv.Object

func (g *Generator) run(refs map[string]any, schema any) any {
	if _, ok := schema.(*jsonv.Object); !ok {
		throwJS("Error", "Invalid input, expecting object but given "+typeofJS(schema))
	}
	c := &ctx{
		g: g, refs: refs, schema: schema,
		refDepthMin: orNumber(g.opt("refDepthMin"), 0),
		refDepthMax: orNumber(g.opt("refDepthMax"), 3),
		seenRefs:    map[string]float64{},
		generate:    map[*jsonv.Object]func(any, []string) any{},
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(*jsError); ok && e.hasPath {
				panic(&jsError{Name: "Error", Message: e.Message + " in /" + strings.Join(e.path, "/")})
			}
			panic(r)
		}
	}()
	result := c.traverse(clone(schema), []string{}, nil)
	if jsonv.Truthy(g.opt("resolveJsonPath")) {
		return resolveJSONPath(c, result)
	}
	return result
}

// orNumber is `option || def` for numeric options.
func orNumber(v any, def float64) float64 {
	if jsonv.Truthy(v) {
		return num(v)
	}
	return def
}

// typeofJS is the typeof operator.
func typeofJS(v any) string {
	switch v.(type) {
	case nil, *jsonv.Object, []any:
		return "object"
	case thunkFn:
		return "function"
	}
	return jsonv.TypeOf(v)
}

func parseError(msg string, path []string) *jsError {
	return &jsError{Name: "ParseError", Message: msg, path: append([]string(nil), path...), hasPath: true}
}

// --- random (core/random.mjs) -------------------------------------------------------

const (
	minInteger = -100000000.0
	maxInteger = 100000000.0
	minNumber  = -100.0
	maxNumber  = 100.0
)

func (g *Generator) getRandomInteger(min, max float64) float64 {
	return math.Floor(g.random()*((max-min)+1)) + min
}

func (g *Generator) randexp(pattern string) string {
	r := &randExp{
		max: int(num(g.opt("defaultRandExpMax"))),
		randInt: func(a, b int) int {
			return a + int(math.Floor(g.random()*float64(1+(b-a))))
		},
	}
	return r.gen(pattern)
}

func (g *Generator) pick(n int) int {
	return int(math.Floor(g.random() * float64(n)))
}

// pickValue is random.pick(collection): an element, or undefined past the end.
func (g *Generator) pickValue(list []any) any {
	i := g.pick(len(list))
	if i < 0 || i >= len(list) {
		return jsonv.Undefined{}
	}
	return list[i]
}

func shuffle[T any](g *Generator, list []T) []T {
	cp := append([]T(nil), list...)
	for length := len(cp); length > 0; {
		key := int(math.Floor(g.random() * float64(length)))
		length--
		cp[length], cp[key] = cp[key], cp[length]
	}
	return cp
}

func (g *Generator) getRandom(min, max float64) float64 {
	return float64(g.random()*(max-min)) + min // no FMA on arm64
}

// number is random.number(min, max, defMin, defMax, hasPrecision); undefined arguments
// are jsonv.Undefined.
func (g *Generator) number(min, max, defMin, defMax any, hasPrecision bool) float64 {
	dmin, dmax := minNumber, maxNumber
	if !isUndef(defMin) {
		dmin = num(defMin)
	}
	if !isUndef(defMax) {
		dmax = num(defMax)
	}
	lo, hi := dmin, dmax
	if !isUndef(min) {
		lo = num(min)
	}
	if !isUndef(max) {
		hi = num(max)
	}
	if hi < lo {
		hi += lo
	}
	if hasPrecision {
		return g.getRandom(lo, hi)
	}
	return g.getRandomInteger(lo, hi)
}

// num2 is random.number(min, max) with numbers.
func (g *Generator) num2(min, max float64) float64 {
	return g.number(min, max, jsonv.Undefined{}, jsonv.Undefined{}, false)
}

func (g *Generator) by(step string) float64 {
	switch step {
	case "seconds":
		return g.num2(0, 60) * 60
	case "minutes":
		return g.num2(15, 50) * 612
	case "hours":
		return g.num2(12, 72) * 36123
	case "days":
		return g.num2(7, 30) * 86412345
	case "weeks":
		return g.num2(4, 52) * 604812345
	case "months":
		return g.num2(2, 13) * 2592012345
	case "years":
		return g.num2(1, 20) * 31104012345
	}
	return math.NaN()
}

func dateOption(v any) jsDate {
	switch x := v.(type) {
	case jsDate:
		return x
	case string:
		return parseDate(x)
	case float64:
		return timeClip(nowMillis() + x)
	}
	return jsDate(math.NaN())
}

// date is random.date(): a date between minDateTime and maxDateTime.
func (g *Generator) date() jsDate {
	earliest := dateOption(g.opt("minDateTime"))
	latest := dateOption(g.opt("maxDateTime"))
	return timeClip(g.getRandom(float64(earliest), float64(latest)))
}
