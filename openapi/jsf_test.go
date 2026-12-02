package openapi

import (
	"bufio"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"faker"

	"mock/internal/jsf"
	"mock/internal/jsonv"
)

// decodeTagged turns the recorder's tagged specials back into jsonv values.
func decodeTagged(v any) any {
	switch x := v.(type) {
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = decodeTagged(e)
		}
		return out
	case *jsonv.Object:
		if x.Len() == 1 {
			switch {
			case x.Has("$undefined"):
				return jsonv.Undefined{}
			case x.Has("$number"):
				switch x.Value("$number") {
				case "NaN":
					return math.NaN()
				case "Infinity":
					return math.Inf(1)
				case "-Infinity":
					return math.Inf(-1)
				case "-0":
					return math.Copysign(0, -1)
				}
			case x.Has("$date"):
				return x.Value("$date")
			}
		}
		out := jsonv.NewObject()
		for _, k := range x.Keys() {
			out.Set(k, decodeTagged(x.Value(k)))
		}
		return out
	}
	return v
}

// encodeTagged is the recorder's encoding, for comparing values with their order.
func encodeTagged(v any) string {
	var b strings.Builder
	var rec func(v any)
	rec = func(v any) {
		switch x := v.(type) {
		case jsonv.Undefined:
			b.WriteString(`{"$undefined":1}`)
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) || (x == 0 && math.Signbit(x)) {
				s := jsonv.NumberString(x)
				if x == 0 {
					s = "-0"
				}
				b.WriteString(`{"$number":` + strconv.Quote(s) + `}`)
				return
			}
			b.WriteString(jsonv.NumberString(x))
		case []any:
			b.WriteByte('[')
			for i, e := range x {
				if i > 0 {
					b.WriteByte(',')
				}
				rec(e)
			}
			b.WriteByte(']')
		case *jsonv.Object:
			b.WriteByte('{')
			for i, k := range x.Keys() {
				if i > 0 {
					b.WriteByte(',')
				}
				b.WriteString(jsonv.QuoteString(k) + ":")
				rec(x.Value(k))
			}
			b.WriteByte('}')
		default:
			s, ok := jsonv.Stringify(v)
			if !ok {
				s = "<?>"
			}
			b.WriteString(s)
		}
	}
	rec(v)
	return b.String()
}

type jsfRecord struct {
	mode, seed, name string
	schema           any
	set              *jsonv.Object
	refs             []any
	bundle           any
	value            any
	err              string
	hasErr           bool
}

func loadJSFRecords(t *testing.T) []jsfRecord {
	f, err := os.Open("../testdata/prism/jsf.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []jsfRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		v, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		o := v.(*jsonv.Object)
		if o.Has("unit") {
			continue // replayed by internal/jsf
		}
		r := jsfRecord{mode: o.Value("mode").(string), seed: o.Value("seed").(string), name: o.Value("name").(string), schema: o.Value("schema")}
		r.set, _ = o.Value("set").(*jsonv.Object)
		r.refs, _ = o.Value("refs").([]any)
		if b, ok := o.Get("bundle"); ok {
			r.bundle = b
		}
		if e, ok := o.Value("error").(string); ok {
			r.err, r.hasErr = e, true
		} else {
			r.value = decodeTagged(o.Value("value"))
		}
		out = append(out, r)
	}
	return out
}

// jsfFakerPending are recordings that differ because of faker.go, not json-schema-faker:
// date.between with an undefined date crashes faker.js with a TypeError ("Cannot read
// properties of undefined (reading 'toString')"), while faker.go reports it as
// "Invalid from date: undefined" (faker.go's choice, extensions/README.md there).
var jsfFakerPending = map[string]bool{
	"core/issues/cleanup.json > should solve #243 > should keep faker props": true,
}

// TestJSFRecorded replays json-schema-faker 0.5.8 as Prism runs it
// (scripts/fixtures/prism/jsf.mjs).
func TestJSFRecorded(t *testing.T) {
	records := loadJSFRecords(t)
	failed, pending, pendingPassed := 0, 0, 0
	for _, r := range records {
		if jsfFakerPending[r.name] {
			pending++
		}
	}
	for i, r := range records {
		var got any
		var err error
		schema := jsonv.DeepCopy(r.schema)
		switch r.mode {
		case "jsf":
			g := jsf.New(jsf.SeedRandom(r.seed))
			g.SetFaker(faker.New(42))
			if r.set != nil {
				for _, k := range r.set.Keys() {
					g.Option(k, r.set.Value(k))
				}
			}
			if r.bundle != nil {
				if o, ok := schema.(*jsonv.Object); ok {
					o.Set("__bundled__", jsonv.DeepCopy(r.bundle))
				}
			}
			got, err = g.Generate(schema, r.refs)
		case "prism":
			opts := jsfOptions()
			if r.set != nil {
				for _, k := range r.set.Keys() {
					opts[k] = r.set.Value(k)
				}
			}
			got, err = generateForTest(schema, r.bundle, r.seed, opts)
		}
		var ok bool
		if r.hasErr {
			ok = err != nil && err.Error() == r.err
		} else {
			ok = err == nil && encodeTagged(got) == encodeTagged(r.value)
		}
		if jsfFakerPending[r.name] {
			if ok {
				pendingPassed++
			} else if os.Getenv("JSF_DEBUG") != "" {
				t.Logf("pending #%d %s [%s %s]: got %s %v\n want %s %s", i, r.name, r.mode, r.seed, encodeTagged(got), err, encodeTagged(r.value), r.err)
			}
			continue
		}
		if !ok {
			failed++
			if failed <= 25 {
				if err != nil {
					t.Errorf("#%d %s [%s %s]: error %v\n want %s%s", i, r.name, r.mode, r.seed, err, r.err, encodeTagged(r.value))
				} else {
					t.Errorf("#%d %s [%s %s]:\n got  %s\n want %s%s", i, r.name, r.mode, r.seed, encodeTagged(got), r.err, encodeTagged(r.value))
				}
			}
		}
	}
	t.Logf("%d of %d recorded generations match; %d differ because of faker.go (%d of them match)",
		len(records)-pending-failed, len(records)-pending, pending, pendingPassed)
}

// generateForTest runs Prism's generate() the way the recorder does: the schema keeps its
// "#/__bundled__/…" references and the bundle is the __bundled__ property.
func generateForTest(schema, bundle any, seed string, opts map[string]any) (any, error) {
	s, ok := schema.(*jsonv.Object)
	if !ok {
		return nil, nil
	}
	stripped := stripProperties(s, "writeOnly")
	if stripped == nil {
		return nil, errCannotStrip
	}
	g := jsf.New(jsf.SeedRandom(seed))
	for k, v := range opts {
		g.Option(k, v)
	}
	g.SetFaker(faker.New(42))
	top := jsonv.DeepCopy(stripped).(*jsonv.Object)
	if bundle == nil {
		bundle = jsonv.NewObject()
	}
	top.Set("__bundled__", jsonv.DeepCopy(bundle))
	v, err := g.Generate(top, nil)
	if err != nil {
		return nil, err
	}
	return sortSchemaAlphabetically(v), nil
}
