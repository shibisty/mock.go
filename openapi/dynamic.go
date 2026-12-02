package openapi

// Dynamic responses: prism-http's mocker/generator/JSONSchema.ts and the CLI's
// configureExtensionsUserProvided over json-schema-faker (internal/jsf).

import (
	"errors"
	"hash/fnv"
	"math/rand"
	"sort"
	"strconv"
	"time"

	"faker"

	"mock/internal/js"
	"mock/internal/jsf"
	"mock/internal/jsonv"
)

// jsfOptions are the json-schema-faker options Prism sets (JSON_SCHEMA_FAKER_DEFAULT_OPTIONS
// with resetGenerator's overrides) on top of json-schema-faker's defaults.
func jsfOptions() map[string]any {
	opts := jsf.Defaults()
	for k, v := range map[string]any{
		"defaultInvalidTypeProduct": nil,
		"defaultRandExpMax":         10.0,
		"pruneProperties":           []any{},
		"ignoreProperties":          []any{},
		"ignoreMissingRefs":         true,
		"failOnInvalidTypes":        false,
		"failOnInvalidFormat":       false,
		"alwaysFakeOptionals":       true,
		"optionalsProbability":      1.0,
		"fixedProbabilities":        true,
		"useExamplesValue":          false,
		"useDefaultValue":           false,
		"requiredOnly":              false,
		"minItems":                  0.0,
		"maxItems":                  nil,
		"minLength":                 0.0,
		"maxLength":                 nil,
		"refDepthMin":               0.0,
		"refDepthMax":               3.0,
		"resolveJsonPath":           false,
		"reuseProperties":           false,
		"sortProperties":            nil,
		"fillProperties":            true,
		"replaceEmptyByRandomValue": false,
		"omitNulls":                 false,
	} {
		opts[k] = v
	}
	return opts
}

// configureJSF applies the document's x-json-schema-faker options, then the command-line
// ones (configureExtensionsUserProvided).
func configureJSF(root any, noFillProperties bool) map[string]any {
	opts := jsfOptions()
	set := func(name string, value any) {
		name = camelCase(name)
		if name == "locale" || name == "random" {
			// faker's locale is not configurable this way in faker 10 (Prism fails to start);
			// a random function cannot come from a document.
			return
		}
		opts[name] = value
		if name == "fillProperties" && value == false {
			opts["useDefaultValue"] = true
		}
	}
	if doc, ok := root.(*jsonv.Object); ok {
		if ext, ok := doc.Value("x-json-schema-faker").(*jsonv.Object); ok {
			for _, k := range ext.Keys() {
				set(k, ext.Value(k))
			}
		}
	}
	if noFillProperties {
		set("fillProperties", false)
	}
	return opts
}

// seedNumber turns a --seed string into faker's seed.
func seedNumber(seed string) int64 {
	h := fnv.New64a()
	h.Write([]byte(seed))
	return int64(h.Sum64() >> 1)
}

var errCannotStrip = errors.New("Cannot strip writeOnly properties")

// generateDynamic is prism-http's generate(): strip writeOnly properties, run
// json-schema-faker (seeded by --seed), sort object keys.
func (m *Mock) generateDynamic(op *Operation, schema *jsonv.Object, seed string) (any, error) {
	stripped := stripProperties(schema, "writeOnly")
	if stripped == nil {
		return nil, errCannotStrip
	}
	var random func() float64
	var f *faker.Faker
	if seed != "" {
		random = jsf.SeedRandom(seed)
		f = faker.New(seedNumber(seed))
	} else {
		r := rand.New(rand.NewSource(time.Now().UnixNano()))
		random = r.Float64
		f = faker.New()
	}
	g := jsf.New(random)
	for k, v := range m.jsfOpts {
		g.Option(k, v)
	}
	g.SetFaker(f)
	g.RefRoot = op.root
	value, err := g.Generate(jsonv.DeepCopy(stripped), nil)
	if err != nil {
		return nil, err
	}
	return sortSchemaAlphabetically(value), nil
}

// sortSchemaAlphabetically is Prism's function of that name, bug included: array elements
// are only visited when an element's value names an index of the array.
func sortSchemaAlphabetically(source any) any {
	switch x := source.(type) {
	case []any:
		for _, v := range x {
			k := jsonv.ToString(v)
			if i, err := strconv.Atoi(k); err == nil && strconv.Itoa(i) == k && i >= 0 && i < len(x) {
				if typeofJSObject(x[i]) {
					x[i] = sortSchemaAlphabetically(x[i])
				}
			}
		}
		return x
	case *jsonv.Object:
		if x == nil {
			return source
		}
		for _, k := range x.Keys() {
			if typeofJSObject(x.Value(k)) {
				x.Set(k, sortSchemaAlphabetically(x.Value(k)))
			}
		}
		type entry struct {
			key, text string
			value     any
		}
		entries := make([]entry, 0, x.Len())
		for _, k := range x.Keys() {
			v := x.Value(k)
			text := k + ","
			if !jsonv.Nullish(v) {
				text += jsonv.ToString(v)
			}
			entries = append(entries, entry{k, text, v})
		}
		// Array.prototype.sort without a comparator: by the entries' string forms, in
		// UTF-16 code unit order, stable.
		sort.SliceStable(entries, func(i, j int) bool { return lessUnits(entries[i].text, entries[j].text) })
		out := jsonv.NewObject()
		for _, e := range entries {
			out.Set(e.key, e.value)
		}
		return out
	}
	return source
}

func typeofJSObject(v any) bool {
	switch v.(type) {
	case nil, []any, *jsonv.Object:
		return true
	}
	return false
}

func lessUnits(a, b string) bool {
	ua, ub := js.S(a), js.S(b)
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			return ua[i] < ub[i]
		}
	}
	return len(ua) < len(ub)
}
