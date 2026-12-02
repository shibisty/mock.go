package o2p

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"mock/internal/jsf"
	"mock/internal/jsonv"
	"mock/postman/internal/pmjsf"
)

// TestJSFCalls replays json-schema-faker calls recorded from openapi-to-postmanv2
// (testdata/postman/jsf-calls.jsonl.gz) and on the schemas of jsf-cases.jsonl (or JSF_CALLS: a JSON-lines file of {seed, opts,
// schema, result, error}).
func TestJSFCalls(t *testing.T) {
	var r io.Reader
	if path := os.Getenv("JSF_CALLS"); path != "" {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		r = f
	} else {
		f, err := os.Open("../../../testdata/postman/jsf-calls.jsonl.gz")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		cases, err := os.Open("../../../testdata/postman/jsf-cases.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		defer cases.Close()
		r = io.MultiReader(zr, cases)
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<28)
	n, fails := 0, 0
	for sc.Scan() {
		var rec struct {
			Seed   string
			Opts   map[string]any
			Schema string
			Result *string
			Error  *string
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		n++
		if only := os.Getenv("JSF_SEED"); only != "" && only != rec.Seed {
			continue
		}
		if rec.Opts["reuseIdenticalSubSchemas"] == true {
			// the recorded JSON lost the sharing between sub-schemas that reuse relies on
			continue
		}
		schema, err := jsonv.Parse(rec.Schema)
		if err != nil {
			t.Fatal(err)
		}
		g := pmjsf.New(jsf.SeedRandom(rec.Seed))
		if os.Getenv("JSF_TRACE") != "" {
			r := g.Random
			count := 0
			g.Random = func() float64 {
				count++
				pc := make([]uintptr, 6)
				n := runtime.Callers(2, pc)
				frames := runtime.CallersFrames(pc[:n])
				var names []string
				for {
					f, more := frames.Next()
					names = append(names, strings.TrimPrefix(f.Function, "mock/postman/internal/pmjsf.(*Generator)."))
					if !more {
						break
					}
				}
				fmt.Fprintln(os.Stderr, count, strings.Join(names, "<"))
				return r()
			}
			g.MathRandom = g.Random
		}
		g.Now = func() float64 { return 1767225600000 }
		g.UseExamplesValue, _ = rec.Opts["useExamplesValue"].(bool)
		g.DefaultMinItems, _ = rec.Opts["defaultMinItems"].(float64)
		g.DefaultMaxItems, _ = rec.Opts["defaultMaxItems"].(float64)
		g.ReuseIdenticalSubSchemas, _ = rec.Opts["reuseIdenticalSubSchemas"].(bool)
		g.ValidateExample = func(s *jsonv.Object, ex any) bool {
			errs, ok := validateSchema(s, ex, validateOptions{ignoreUnresolvedVariables: true})
			return ok && len(errs) == 0
		}
		got, gerr := g.Generate(schema)
		if rec.Error != nil {
			if gerr == nil {
				fails++
				if fails <= 10 {
					t.Errorf("%s: want error %q, got success", rec.Seed, *rec.Error)
				}
			}
			continue
		}
		if gerr != nil {
			fails++
			if fails <= 10 {
				t.Errorf("%s: unexpected error %v\nschema %.300s", rec.Seed, gerr, rec.Schema)
			}
			continue
		}
		s, ok := jsonv.Stringify(got)
		if !ok {
			s = "<undefined>"
		}
		if s != *rec.Result {
			fails++
			if os.Getenv("JSF_LIST") != "" {
				t.Logf("FAIL %s %d", rec.Seed, len(rec.Schema))
			}
			if os.Getenv("JSF_SEED") != "" {
				t.Logf("got  %s\nwant %s", s, *rec.Result)
			}
			if fails <= 10 && os.Getenv("JSF_LIST") == "" {
				i := 0
				for i < len(s) && i < len(*rec.Result) && s[i] == (*rec.Result)[i] {
					i++
				}
				lo := i - 150
				if lo < 0 {
					lo = 0
				}
				t.Errorf("%s at %d:\n got %.300s\nwant %.300s\nschema %.300s", rec.Seed, i, s[lo:], (*rec.Result)[lo:], rec.Schema)
			}
		}
	}
	t.Logf("%d calls, %d failures", n, fails)
}
