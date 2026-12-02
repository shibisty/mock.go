package o2p

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mock/internal/jsf"
	"mock/internal/jsonv"
)

var uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

func optionSet(name string) Options {
	o := DefaultOptions()
	switch name {
	case "tags":
		o.FolderStrategy = "tags"
	case "example":
		o.ParametersResolution = "example"
	case "plain":
		o.RequestNameSource = "url"
		o.IncludeAuthInfoInExample = false
	case "all":
		o.FolderStrategy = "tags"
		o.NestedFolderHierarchy = true
		o.IncludeWebhooks = true
		o.IncludeDeprecated = false
		o.EnableOptionalParameters = false
		o.KeepImplicitHeaders = true
		o.AlwaysInheritAuthentication = true
		o.IndentCharacter = "\t"
		o.PreferredRequestBodyType = "x-www-form-urlencoded"
		o.ParametersResolution = "example"
	}
	return o
}

// knownDifferences are recorded conversions the port does not reproduce.
var knownDifferences = map[string]string{
	// js-yaml's message for this syntax error (yaml.v3 words it differently)
	"invalid_openapi/invalid-yaml-syntax.yaml": "YAML error message",
}

// specSource reads the specifications: from O2P_TESTDATA (openapi-to-postmanv2's
// test/data directory) when set, otherwise from the archive of the small ones.
func specSource(t *testing.T) func(name string) ([]byte, bool) {
	if dir := os.Getenv("O2P_TESTDATA"); dir != "" {
		return func(name string) ([]byte, bool) {
			b, err := os.ReadFile(filepath.Join(dir, name))
			return b, err == nil
		}
	}
	f, err := os.Open("../../../testdata/postman/openapi-to-postman-specs.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		files[strings.TrimPrefix(h.Name, "./")] = b
	}
	return func(name string) ([]byte, bool) {
		b, ok := files[name]
		return b, ok
	}
}

// TestCorpus converts openapi-to-postmanv2's test data with every recorded option set and
// compares the collections with testdata/postman/openapi-to-postman.jsonl (SHA-256 of
// JSON.stringify, UUIDs masked). O2P_FULL names a recording made with --full, for the
// first difference of a failure (with O2P_VERBOSE).
func TestCorpus(t *testing.T) {
	read := specSource(t)
	full := map[string]string{}
	if p := os.Getenv("O2P_FULL"); p != "" {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<30)
		for sc.Scan() {
			var r struct{ Name, Options, Collection string }
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			full[r.Name+" "+r.Options] = r.Collection
		}
		f.Close()
	}
	f, err := os.Open("../../../testdata/postman/openapi-to-postman.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	only := os.Getenv("O2P_ONLY")
	sc := bufio.NewScanner(f)
	n, fails := 0, 0
	byKind := map[string]int{}
	for sc.Scan() {
		var rec struct {
			Name, Options, Sha256, Error string
			Length                       int
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		if only != "" && !strings.Contains(rec.Name+" "+rec.Options, only) {
			continue
		}
		if _, known := knownDifferences[rec.Name]; known {
			continue
		}
		data, ok := read(rec.Name)
		if !ok {
			continue
		}
		n++
		opts := optionSet(rec.Options)
		opts.Random = jsf.SeedRandom(rec.Name + " " + rec.Options)
		opts.Now = func() float64 { return 1767225600000 }
		coll, cerr := Convert(string(data), opts)
		if rec.Error != "" {
			if cerr == nil || cerr.Error() != rec.Error {
				fails++
				byKind["error"]++
				t.Errorf("%s %s: want error %q, got %v", rec.Name, rec.Options, rec.Error, cerr)
			}
			continue
		}
		if cerr != nil {
			fails++
			byKind["unexpected error"]++
			t.Errorf("%s %s: %v", rec.Name, rec.Options, cerr)
			continue
		}
		text, _ := jsonv.Stringify(coll)
		text = uuidRe.ReplaceAllString(text, "<uuid>")
		sum := sha256.Sum256([]byte(text))
		if hex.EncodeToString(sum[:]) != rec.Sha256 {
			fails++
			byKind["mismatch"]++
			if want, ok := full[rec.Name+" "+rec.Options]; ok && os.Getenv("O2P_VERBOSE") != "" {
				i := 0
				for i < len(text) && i < len(want) && text[i] == want[i] {
					i++
				}
				lo := i - 200
				if lo < 0 {
					lo = 0
				}
				t.Errorf("%s %s at %d:\n got %.400s\nwant %.400s", rec.Name, rec.Options, i, text[lo:], want[lo:])
			} else {
				t.Errorf("%s %s: the collection differs", rec.Name, rec.Options)
			}
		}
	}
	t.Logf("%d conversions, %d failures %v", n, fails, byKind)
}
