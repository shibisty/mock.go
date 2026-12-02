package jsregex

import (
	"encoding/json"
	"os"
	"testing"
)

// TestCases checks patterns against the results of new RegExp(pattern, 'u').test(input)
// recorded by scripts/fixtures/postman/regex-cases.cjs.
func TestCases(t *testing.T) {
	data, err := os.ReadFile("testdata/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Pattern, Input string
		Match, Error   bool
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		re, err := Compile(c.Pattern)
		if c.Error {
			if err == nil {
				t.Errorf("%q: compiled, want a syntax error", c.Pattern)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", c.Pattern, err)
			continue
		}
		if got := re.MatchString(c.Input); got != c.Match {
			t.Errorf("%q on %q: %v, want %v", c.Pattern, c.Input, got, c.Match)
		}
	}
}
