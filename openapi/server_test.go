package openapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Over a real connection net/http sniffs a Content-Type when the header map has no
// canonical key; Prism's "Content-type" must stay the only one.
func TestServeHTTPNoSniffedContentType(t *testing.T) {
	m, err := New([]byte(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{"/x":{"get":{"responses":{"200":{"description":"ok","content":{"application/json":{"example":{"a":1}}}}}}}}}`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(m)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Values("Content-Type"); len(got) != 1 || got[0] != "application/json" {
		t.Errorf("Content-Type %q", got)
	}
}
