package whatwg

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
)

type urlTest struct {
	Input    string  `json:"input"`
	Base     *string `json:"base"`
	Failure  bool    `json:"failure"`
	Href     string  `json:"href"`
	Origin   *string `json:"origin"`
	Protocol string  `json:"protocol"`
	Username string  `json:"username"`
	Password string  `json:"password"`
	Host     string  `json:"host"`
	Hostname string  `json:"hostname"`
	Port     string  `json:"port"`
	Pathname string  `json:"pathname"`
	Search   string  `json:"search"`
	Hash     string  `json:"hash"`
}

func loadURLTests(t *testing.T) []urlTest {
	t.Helper()
	b, err := os.ReadFile("testdata/urltestdata.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	var out []urlTest
	for _, r := range raw {
		if len(r) > 0 && r[0] == '"' {
			continue // comment
		}
		var c urlTest
		if err := json.Unmarshal(r, &c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

// TestWPTURL runs web-platform-tests' urltestdata.json. Cases that need UTS #46 processing
// of a non-ASCII host are counted as pending.
func TestWPTURL(t *testing.T) {
	cases := loadURLTests(t)
	passed, pending := 0, 0
	for _, c := range cases {
		var base *URL
		if c.Base != nil {
			b, err := Parse(*c.Base, nil)
			if err != nil {
				if errors.Is(err, ErrIDNA) {
					pending++
					continue
				}
				if !c.Failure {
					t.Errorf("base %q: %v", *c.Base, err)
				}
				continue
			}
			base = b
		}
		u, err := Parse(c.Input, base)
		if errors.Is(err, ErrIDNA) {
			pending++
			continue
		}
		if c.Failure {
			if err == nil {
				t.Errorf("%q (base %v): expected failure, got %q", c.Input, deref(c.Base), u.Href())
			} else {
				passed++
			}
			continue
		}
		if err != nil {
			t.Errorf("%q (base %v): %v, want %q", c.Input, deref(c.Base), err, c.Href)
			continue
		}
		got := map[string]string{
			"href": u.Href(), "protocol": u.Protocol(), "username": u.Username, "password": u.Password,
			"host": u.HostPort(), "hostname": u.Hostname(), "port": u.PortString(),
			"pathname": u.Pathname(), "search": u.Search(), "hash": u.Hash(),
		}
		want := map[string]string{
			"href": c.Href, "protocol": c.Protocol, "username": c.Username, "password": c.Password,
			"host": c.Host, "hostname": c.Hostname, "port": c.Port,
			"pathname": c.Pathname, "search": c.Search, "hash": c.Hash,
		}
		if c.Origin != nil {
			got["origin"], want["origin"] = u.Origin(), *c.Origin
		}
		ok := true
		for k, w := range want {
			if got[k] != w {
				t.Errorf("%q (base %v): %s = %q, want %q", c.Input, deref(c.Base), k, got[k], w)
				ok = false
			}
		}
		if ok {
			passed++
		}
	}
	t.Logf("urltestdata: %d passed, %d pending (IDNA), %d total", passed, pending, len(cases))
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
