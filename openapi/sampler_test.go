package openapi

import (
	"bufio"
	"errors"
	"os"
	"testing"

	"mock/internal/jsonv"
)

// TestSamplerRecorded replays testdata/prism/sampler.jsonl: @stoplight/json-schema-sampler
// (Prism's static examples) on a set of schemas.
func TestSamplerRecorded(t *testing.T) {
	f, err := os.Open("../testdata/prism/sampler.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 4<<20), 4<<20)
	n := 0
	for sc.Scan() {
		v, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := v.(*jsonv.Object)
		n++
		name := c.Value("name").(string)
		schema := c.Value("schema")
		got, err := sample(schema, schema)
		if want, ok := c.Value("error").(string); ok {
			if want != "SchemaSizeExceededError" || !errors.Is(err, errSchemaTooComplex) {
				t.Errorf("%s: error %v, want %s", name, err, want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		want := c.Value("value")
		if o, ok := want.(*jsonv.Object); ok && o.Len() == 1 && o.Value("$undefined") == true {
			want = jsonv.Undefined{}
		}
		gs, _ := jsonv.Stringify(got)
		ws, _ := jsonv.Stringify(want)
		if gs != ws {
			t.Errorf("%s:\n got %s\nwant %s", name, gs, ws)
		}
	}
	if n == 0 {
		t.Fatal("no cases")
	}
}
