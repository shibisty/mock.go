package openai

// Replays testdata/openai/exchanges.jsonl: what Prism 5.16.0 answered, on the bundled
// specification, to every request of openai-python 3.62.2's API tests
// (scripts/fixtures/openai/export.sh). The answers must be the same.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mock/openapi"
)

func TestOpenAIPythonExchanges(t *testing.T) {
	f, err := os.Open("../../testdata/openai/exchanges.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := New(openapi.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n, failed := 0, 0
	for sc.Scan() {
		var ex struct {
			Request struct {
				Method, URL, Body string
				Headers           map[string]string
			}
			Response struct {
				Status  int
				Headers map[string]string
				Body    string
			}
		}
		if err := json.Unmarshal(sc.Bytes(), &ex); err != nil {
			t.Fatal(err)
		}
		n++
		body, _ := base64.StdEncoding.DecodeString(ex.Request.Body)
		req := httptest.NewRequest(ex.Request.Method, ex.Request.URL, bytes.NewReader(body))
		for k, v := range ex.Request.Headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		ok := rec.Code == ex.Response.Status && rec.Body.String() == ex.Response.Body
		for _, k := range []string{"content-type", "sl-violations", "location"} {
			if headerValue(rec.Header(), k) != ex.Response.Headers[k] {
				ok = false
			}
		}
		if !ok {
			failed++
			if failed <= 10 {
				t.Errorf("%s %s:\n got %d %v %.300s\nwant %d %v %.300s", ex.Request.Method, ex.Request.URL,
					rec.Code, rec.Header(), rec.Body.String(), ex.Response.Status, ex.Response.Headers, ex.Response.Body)
			}
		}
	}
	if n < 800 {
		t.Fatalf("only %d exchanges", n)
	}
	t.Logf("%d of %d openai-python exchanges match Prism", n-failed, n)
}

// headerValue is the value of a header as it goes over the wire: Prism's names are not
// always canonical ("Content-type").
func headerValue(h http.Header, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}
