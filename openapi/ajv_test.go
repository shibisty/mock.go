package openapi

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"mock/internal/jsonv"
)

// TestAjvRecorded replays testdata/prism/ajv.jsonl: Prism's validateAgainstSchema (Ajv 8
// with Prism's options) on schema/data pairs, compared diagnostic by diagnostic.
func TestAjvRecorded(t *testing.T) {
	f, err := os.Open("../testdata/prism/ajv.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n := 0
	for sc.Scan() {
		v, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := v.(*jsonv.Object)
		n++
		name := c.Value("name").(string)
		schema := c.Value("schema").(*jsonv.Object)
		data := jsonv.DeepCopy(c.Value("data"))
		ctx := contextInput
		if c.Value("context") == "output" {
			ctx = contextOutput
		}
		diags, out := validateAgainstSchema(data, schema, c.Value("coerce") == true, ctx, c.Value("prefix").(string), nil)
		var got []string
		for _, d := range diags {
			o := jsonv.NewObject()
			path := make([]any, len(d.Path))
			for i, p := range d.Path {
				path[i] = p
			}
			o.Set("path", path)
			o.Set("code", d.Code)
			o.Set("message", d.Message)
			o.Set("severity", float64(d.Severity))
			s, _ := jsonv.Stringify(o)
			got = append(got, s)
		}
		var want []string
		for _, d := range c.Value("diagnostics").([]any) {
			s, _ := jsonv.Stringify(d)
			want = append(want, s)
		}
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s:\n got %s\nwant %s", name, strings.Join(got, "\n     "), strings.Join(want, "\n     "))
		}
		if !jsonv.Equal(out, c.Value("coerced")) {
			gs, _ := jsonv.Stringify(out)
			ws, _ := jsonv.Stringify(c.Value("coerced"))
			t.Errorf("%s: coerced data %s, want %s", name, gs, ws)
		}
	}
	if n == 0 {
		t.Fatal("no cases")
	}
}
