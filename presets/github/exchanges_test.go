package github

// Replays testdata/github/exchanges.jsonl: what @octokit/fixtures-server 8.1.7 answered
// when every scenario was played against it, and its error cases
// (scripts/fixtures/github/export.sh).

import (
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"mock/internal/jsonv"
)

type ghExchange struct {
	Name    string
	ID      string
	Request struct {
		Method, URL string
		Headers     map[string]string
		Body        *string
	}
	Response struct {
		Status  int
		Headers map[string]string
		Body    *string
		BodyHex *string
	}
}

func TestFixturesServerExchanges(t *testing.T) {
	data, err := os.ReadFile("../../testdata/github/exchanges.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var exchanges []ghExchange
	var ids []string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var ex ghExchange
		if err := json.Unmarshal([]byte(line), &ex); err != nil {
			t.Fatal(err)
		}
		if ex.Request.URL == "/fixtures" && ex.Response.Status == 201 {
			ids = append(ids, ex.ID)
		}
		exchanges = append(exchanges, ex)
	}
	// The server makes up the recorded ids, in order.
	next := 0
	srv := NewServer(Options{newID: func() string { id := ids[next]; next++; return id }})
	failed := 0
	for _, ex := range exchanges {
		body := ""
		if ex.Request.Body != nil {
			body = *ex.Request.Body
		}
		req := httptest.NewRequest(ex.Request.Method, strings.ReplaceAll(ex.Request.URL, "{id}", ex.ID), strings.NewReader(body))
		req.Header.Set("Connection", "close")
		for k, v := range ex.Request.Headers {
			if k != "host" {
				req.Header.Set(k, v)
			}
		}
		if body == "" {
			req.ContentLength = 0
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		got := rec.Body.String()
		ok := rec.Code == ex.Response.Status
		gotHeaders := map[string]string{}
		for k, v := range rec.Header() {
			gotHeaders[strings.ToLower(k)] = strings.Join(v, ", ")
		}
		if ex.Response.BodyHex != nil {
			ok = ok && hex.EncodeToString(rec.Body.Bytes()) == *ex.Response.BodyHex
		} else if strings.Contains(*ex.Response.Body, "Nock: No match for request") {
			// The request headers in the detail come in Go's order, not Node's.
			a, _ := jsonv.Parse(got)
			b, _ := jsonv.Parse(*ex.Response.Body)
			ok = ok && dataEqual(a, b)
		} else {
			ok = ok && got == *ex.Response.Body
		}
		if !reflect.DeepEqual(gotHeaders, ex.Response.Headers) {
			ok = false
		}
		if !ok {
			failed++
			if failed <= 8 {
				t.Errorf("%s: %s %s\n got %d %v %.600s\nwant %d %v %.600s", ex.Name, ex.Request.Method, ex.Request.URL,
					rec.Code, gotHeaders, got, ex.Response.Status, ex.Response.Headers, deref(ex.Response.Body))
			}
		}
	}
	if len(exchanges) < 100 {
		t.Fatalf("only %d exchanges", len(exchanges))
	}
	t.Logf("%d of %d fixtures-server exchanges match", len(exchanges)-failed, len(exchanges))
}

func wantID(body string) string {
	var v struct{ ID string }
	_ = json.Unmarshal([]byte(body), &v)
	return v.ID
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
