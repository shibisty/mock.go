package discovery

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestCorpus converts every Discovery document under $GOOGLE_DISCOVERY_DIR (a checkout of
// google-api-go-client, as scripts/fixtures/google/export.sh makes) in the recorded order
// and compares with what google-discovery-to-swagger made of it
// (testdata/google/discovery.jsonl).
func TestCorpus(t *testing.T) {
	dir := os.Getenv("GOOGLE_DISCOVERY_DIR")
	if dir == "" {
		t.Skip("GOOGLE_DISCOVERY_DIR is not set")
	}
	f, err := os.Open("../../testdata/google/discovery.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c := NewConverter()
	sc := bufio.NewScanner(f)
	n, failed := 0, 0
	for sc.Scan() {
		var rec struct {
			File, SHA256, Error string
			Length              int
		}
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rec.File)))
		if err != nil {
			t.Fatal(err)
		}
		n++
		out, err := c.ConvertJSON(data)
		switch {
		case rec.Error != "":
			if err == nil || err.Error() != rec.Error {
				failed++
				t.Errorf("%s: error %v, want %q", rec.File, err, rec.Error)
			}
		case err != nil:
			failed++
			t.Errorf("%s: %v", rec.File, err)
		default:
			sum := sha256.Sum256(out)
			if hex.EncodeToString(sum[:]) != rec.SHA256 {
				failed++
				if failed <= 5 {
					t.Errorf("%s: %d bytes, want %d", rec.File, len(out), rec.Length)
					_ = os.WriteFile(filepath.Join(os.TempDir(), "disco-got.json"), out, 0o644)
				}
			}
		}
	}
	t.Logf("%d of %d documents converted as google-discovery-to-swagger does", n-failed, n)
}
