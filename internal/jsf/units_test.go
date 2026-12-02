package jsf

import (
	"bufio"
	"math"
	"os"
	"testing"

	"mock/internal/jsonv"
)

func numberOf(v any) float64 {
	if o, ok := v.(*jsonv.Object); ok {
		switch o.Value("$number") {
		case "NaN":
			return math.NaN()
		case "Infinity":
			return math.Inf(1)
		case "-Infinity":
			return math.Inf(-1)
		case "-0":
			return math.Copysign(0, -1)
		}
	}
	return v.(float64)
}

// TestUnitsRecorded replays randexp and the JavaScript number and date functions recorded
// by scripts/fixtures/prism/jsf.mjs.
func TestUnitsRecorded(t *testing.T) {
	f, err := os.Open("../../testdata/prism/jsf.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	counts := map[string]int{}
	for sc.Scan() {
		v, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		o := v.(*jsonv.Object)
		unit, ok := o.Value("unit").(string)
		if !ok {
			continue
		}
		counts[unit]++
		want := o.Value("value")
		var got any
		switch unit {
		case "randexp":
			g := New(SeedRandom(o.Value("seed").(string)))
			got = catchJS(func() any { return g.randexp(o.Value("pattern").(string)) })
			if e, ok := o.Value("error").(string); ok {
				want = "throws " + e
			}
		case "toFixed":
			got = toFixed(numberOf(o.Value("n")), o.Value("digits").(float64))
		case "toExponential":
			got = toExponential(numberOf(o.Value("n")))
		case "radix36":
			got = radix36(o.Value("n").(float64))
		case "date":
			d := parseDate(o.Value("input").(string))
			if math.IsNaN(float64(d)) {
				got = nil
			} else {
				got = d.toISOString()
			}
		}
		if got != want {
			t.Errorf("%s %s: got %#v, want %#v", unit, sc.Text(), got, want)
		}
	}
	t.Logf("units: %v", counts)
}

func catchJS(fn func() any) (v any) {
	defer func() {
		if r := recover(); r != nil {
			e := r.(*jsError)
			v = "throws " + e.Name + ": " + e.Message
		}
	}()
	return fn()
}
