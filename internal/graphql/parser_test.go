package graphql

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"mock/internal/js"
)

type recordedParse struct {
	Source      []uint16     `json:"source"`
	Definitions []Definition `json:"definitions"`
	Error       string       `json:"error"`
	Position    int          `json:"position"`
}

// TestParseRecorded replays graphql-js parse() over the documents recorded by
// scripts/fixtures/js/graphql.mjs.
func TestParseRecorded(t *testing.T) {
	data, err := os.ReadFile("testdata/parse.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []recordedParse
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	failed := 0
	for i, c := range cases {
		source := js.String(c.Source).String()
		// Lone surrogates do not survive a Go string; parse the code units directly.
		doc, err := parseUnits(js.String(c.Source))
		if c.Error != "" {
			se, ok := err.(*SyntaxError)
			if !ok || se.Message != c.Error || se.Position != c.Position {
				failed++
				if failed < 20 {
					t.Errorf("#%d %q: got %v (doc %v), want %q at %d", i, source, err, doc, c.Error, c.Position)
				}
			}
			continue
		}
		if err != nil {
			failed++
			if failed < 20 {
				t.Errorf("#%d %q: unexpected error %v", i, source, err)
			}
			continue
		}
		if !reflect.DeepEqual(doc.Definitions, c.Definitions) {
			failed++
			if failed < 20 {
				t.Errorf("#%d %q: got %+v, want %+v", i, source, doc.Definitions, c.Definitions)
			}
		}
	}
	t.Logf("%d documents, %d failed", len(cases), failed)
}

func TestParseErrorString(t *testing.T) {
	_, err := Parse("query {")
	if err == nil || err.Error() != "Syntax Error: Expected Name, found <EOF>." {
		t.Fatalf("got %v", err)
	}
}
