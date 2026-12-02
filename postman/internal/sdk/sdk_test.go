package sdk

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"mock/internal/jsonv"
)

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

type sdkRecord struct {
	Kind, Name, Input, Output, SHA256, JSON, String, Error string
	Length                                                 int
	RawInput                                               json.RawMessage `json:"input"`
}

func collectionJSON(t *testing.T, input string) string {
	t.Helper()
	v, err := jsonv.Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := jsonv.Stringify(NewCollection(v).ToJSON())
	return uuidRe.ReplaceAllString(out, "<uuid>")
}

// TestSDKRecording replays testdata/postman/sdk.jsonl: postman-collection 5.3.1's toJSON
// of collections, and its URL parsing.
func TestSDKRecording(t *testing.T) {
	f, err := os.Open("../../../testdata/postman/sdk.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	counts := map[string]int{}
	failed := 0
	for sc.Scan() {
		var r sdkRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		switch r.Kind {
		case "collection":
			if r.Output == "" {
				continue
			}
			var input string
			_ = json.Unmarshal(r.RawInput, &input)
			counts["collection"]++
			if got := collectionJSON(t, input); got != r.Output {
				failed++
				if failed <= 5 {
					t.Errorf("%s: %s", r.Name, firstDiff(got, r.Output))
				}
			}
		case "url":
			counts["url"]++
			var in any
			_ = json.Unmarshal(r.RawInput, &in)
			var def any
			if s, ok := in.(string); ok {
				def = s
			} else {
				def, _ = jsonv.Parse(string(r.RawInput))
			}
			u := NewURL(def)
			got, _ := jsonv.Stringify(u.ToJSON())
			if got != r.JSON || URLString(u) != r.String {
				failed++
				if failed <= 20 {
					t.Errorf("url %s:\n got %s %q\nwant %s %q", r.RawInput, got, URLString(u), r.JSON, r.String)
				}
			}
		case "query":
			counts["query"]++
			var in string
			_ = json.Unmarshal(r.RawInput, &in)
			got, _ := jsonv.Stringify(ParseQuery(in))
			if got != r.JSON {
				t.Errorf("query %q: got %s want %s", in, got, r.JSON)
			}
		}
	}
	t.Logf("%v, %d failed", counts, failed)
}

// TestSDKCorpus checks the collections of testdata/postman/sdk-corpus.jsonl under
// $POSTMAN_SDK_CORPUS (the converter's collections, scripts/fixtures/postman).
func TestSDKCorpus(t *testing.T) {
	dir := os.Getenv("POSTMAN_SDK_CORPUS")
	if dir == "" {
		t.Skip("POSTMAN_SDK_CORPUS is not set")
	}
	f, err := os.Open("../../../testdata/postman/sdk-corpus.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n, failed := 0, 0
	for sc.Scan() {
		var r sdkRecord
		_ = json.Unmarshal(sc.Bytes(), &r)
		data, err := os.ReadFile(filepath.Join(dir, filepath.Base(r.Name)))
		if err != nil {
			t.Fatal(err)
		}
		n++
		got := collectionJSON(t, string(data))
		sum := sha256.Sum256([]byte(got))
		if hex.EncodeToString(sum[:]) != r.SHA256 {
			failed++
			if failed <= 3 {
				t.Errorf("%s: %d bytes, want %d", r.Name, len(got), r.Length)
				_ = os.WriteFile(filepath.Join(os.TempDir(), "sdk-got.json"), []byte(got), 0o644)
			}
		}
	}
	t.Logf("%d of %d collections as postman-collection writes them", n-failed, n)
}

func firstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	lo := i - 200
	if lo < 0 {
		lo = 0
	}
	hiA, hiB := i+200, i+200
	if hiA > len(a) {
		hiA = len(a)
	}
	if hiB > len(b) {
		hiB = len(b)
	}
	return "at " + itoa(i) + "\n got …" + a[lo:hiA] + "\nwant …" + b[lo:hiB]
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }
