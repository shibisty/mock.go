package discovery

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// TestCases replays testdata/google/discovery-cases.jsonl: small documents that reach
// every branch of google-discovery-to-swagger (draft 3 schemas, defaults, media upload,
// merged resources, every error), and ICU's order of ASCII keys.
func TestCases(t *testing.T) {
	f, err := os.Open("../../testdata/google/discovery-cases.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := NewConverter()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n := 0
	for sc.Scan() {
		var rec struct {
			Name, Input, Output, Error string
			Keys                       []string
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		n++
		if rec.Keys != nil {
			got := append([]string(nil), rec.Keys...)
			sort.Slice(got, func(i, j int) bool { return got[i] > got[j] })
			sort.SliceStable(got, func(i, j int) bool { return localeCompare(got[i], got[j]) < 0 })
			if strings.Join(got, "\x00") != strings.Join(rec.Keys, "\x00") {
				for i := range got {
					if got[i] != rec.Keys[i] {
						t.Errorf("localeCompare: at %d got %q, want %q", i, got[i], rec.Keys[i])
						break
					}
				}
			}
			continue
		}
		out, err := c.ConvertJSON([]byte(rec.Input))
		if rec.Error != "" {
			if err == nil || err.Error() != rec.Error {
				t.Errorf("%s: error %v, want %q", rec.Name, err, rec.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", rec.Name, err)
		} else if string(out) != rec.Output {
			t.Errorf("%s:\n got %s\nwant %s", rec.Name, out, rec.Output)
		}
	}
	if n < 20 {
		t.Fatalf("%d cases", n)
	}
}

func TestConvertInvalidJSON(t *testing.T) {
	if _, err := Convert([]byte("{")); err == nil {
		t.Error("invalid JSON")
	}
	if _, err := NewConverter().ConvertValue(nil); err == nil || err.Error() != "Cannot read properties of null (reading 'discoveryVersion')" {
		t.Error(err)
	}
}
