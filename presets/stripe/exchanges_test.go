package stripe

// Replays testdata/stripe/exchanges.jsonl: what stripe-mock 0.206.0 answered to every
// request of stripe-python 16.0.0's test suite (scripts/fixtures/stripe/export.sh).
// The answers must be the same, except for the IDs stripe-mock makes up at random.

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"regexp"
	"testing"
)

type exchange struct {
	Request struct {
		Method  string            `json:"method"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"request"`
	Response struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	} `json:"response"`
}

// randomIDTail is the time and random part of an ID stripe-mock generates (randomID),
// also inside URLs.
var randomIDTail = regexp.MustCompile(`^(.*_)[0-9A-Za-z]{15}$`)
var randomIDs = regexp.MustCompile(`([a-z][a-z0-9]*_)[0-9A-Za-z]{15}\b`)

// sameJSON compares JSON values; two strings that are both random IDs with the same
// prefix are the same.
func sameJSON(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !sameJSON(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameJSON(x[i], y[i]) {
				return false
			}
		}
		return true
	case string:
		y, ok := b.(string)
		if !ok {
			return false
		}
		if x == y {
			return true
		}
		mx, my := randomIDTail.FindStringSubmatch(x), randomIDTail.FindStringSubmatch(y)
		return mx != nil && my != nil && mx[1] == my[1]
	}
	return reflect.DeepEqual(a, b)
}

func TestStripePythonExchanges(t *testing.T) {
	f, err := os.Open("../../testdata/stripe/exchanges.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := stub(t)
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	n, failed := 0, 0
	for sc.Scan() {
		var ex exchange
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
		h.ServeHTTP(rec, req)
		var got, want any
		gerr := json.Unmarshal(randomIDs.ReplaceAll(rec.Body.Bytes(), []byte("${1}RANDOM")), &got)
		werr := json.Unmarshal([]byte(randomIDs.ReplaceAllString(ex.Response.Body, "${1}RANDOM")), &want)
		ok := rec.Code == ex.Response.Status && (gerr == nil) == (werr == nil) &&
			(gerr != nil && rec.Body.String() == ex.Response.Body || gerr == nil && sameJSON(got, want))
		for k, v := range ex.Response.Headers {
			if k != "stripe-mock-version" && rec.Header().Get(k) != v {
				ok = false
			}
		}
		if !ok {
			failed++
			if failed <= 10 {
				t.Errorf("%s %s: got %d %s\nwant %d %s", ex.Request.Method, ex.Request.URL, rec.Code, rec.Body.String(), ex.Response.Status, ex.Response.Body)
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d exchanges", n)
	}
	t.Logf("%d of %d stripe-python exchanges match stripe-mock", n-failed, n)
	_ = http.StatusOK
}
