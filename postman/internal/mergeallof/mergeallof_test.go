package mergeallof

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"testing"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// TestRecordedCalls replays mergeAllOf calls recorded from openapi-to-postmanv2
// (testdata/postman/merge-calls.jsonl.gz) and on the schemas of merge-cases.jsonl: JSON
// lines of {schema, result, error}.
func TestRecordedCalls(t *testing.T) {
	f, err := os.Open("../../../testdata/postman/merge-calls.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	cases, err := os.Open("../../../testdata/postman/merge-cases.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer cases.Close()
	sc := bufio.NewScanner(io.MultiReader(zr, cases))
	sc.Buffer(make([]byte, 1<<20), 1<<28)
	n, fails := 0, 0
	for sc.Scan() {
		var rec struct {
			Schema string
			Result *string
			Error  *string
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		n++
		schema, _ := jsonv.Parse(rec.Schema)
		var got any
		e := jsrt.Catch(func() { got = Merge(schema) })
		if rec.Error != nil {
			if e == nil {
				fails++
				t.Errorf("want error %q\nschema %.300s", *rec.Error, rec.Schema)
			}
			continue
		}
		if e != nil {
			fails++
			t.Errorf("error %v\nschema %.300s", e, rec.Schema)
			continue
		}
		s, _ := jsonv.Stringify(got)
		if s != *rec.Result {
			fails++
			if fails < 10 {
				t.Errorf("\n got %.600s\nwant %.600s\nschema %.600s", s, *rec.Result, rec.Schema)
			}
		}
	}
	t.Logf("%d calls, %d failures", n, fails)
}
