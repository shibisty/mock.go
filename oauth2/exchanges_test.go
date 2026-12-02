package oauth2

// Replays testdata/oauth2/exchanges.jsonl: oauth2-mock-server's answers to requests
// (recorded by scripts/fixtures/oauth2/record.mjs) with the same clock, UUIDs and keys.

import (
	"bufio"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"mock/internal/jsonv"
)

func testKey(t *testing.T, name string) JWK {
	t.Helper()
	b, err := os.ReadFile("../testdata/oauth2/keys/test-" + name + "-key.json")
	if err != nil {
		t.Fatal(err)
	}
	k, err := ParseJWK(b)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func counterUUID() func() string {
	n := 0
	return func() string {
		n++
		return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
	}
}

var jwtRe = regexp.MustCompile(`eyJ[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*\.[A-Za-z0-9_-]*`)

// sameTokens compares bodies; tokens signed with a randomized algorithm (ECDSA, PSS) must
// have the same header and payload and a valid signature.
func sameTokens(got, want string, keys []JWK) bool {
	if got == want {
		return true
	}
	g, w := jwtRe.FindAllString(got, -1), jwtRe.FindAllString(want, -1)
	if len(g) != len(w) || len(g) == 0 {
		return false
	}
	for i := range g {
		gp, wp := strings.Split(g[i], "."), strings.Split(w[i], ".")
		if gp[0] != wp[0] || gp[1] != wp[1] {
			return false
		}
		if _, err := VerifyJWT(g[i], keys); err != nil {
			return false
		}
		got = strings.Replace(got, g[i], w[i], 1)
	}
	return got == want
}

func TestExchangeFixtures(t *testing.T) {
	f, err := os.Open("../testdata/oauth2/exchanges.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<24)
	total := 0
	for sc.Scan() {
		raw, err := jsonv.Parse(sc.Text())
		if err != nil {
			t.Fatal(err)
		}
		c := raw.(*Object)
		t.Run(c.Value("name").(string), func(t *testing.T) {
			var issuer *Issuer
			if ts, ok := c.Value("trailingSlash").(bool); ok {
				issuer = NewIssuer(ts)
			} else {
				issuer = NewIssuer()
			}
			now := time.UnixMilli(int64(c.Value("now").(float64)))
			issuer.now = func() time.Time { return now }
			for _, k := range c.Value("keys").([]any) {
				if _, err := issuer.Keys().Add(testKey(t, k.(string))); err != nil {
					t.Fatal(err)
				}
			}
			if u, ok := c.Value("issuer").(string); ok {
				issuer.SetURL(u)
			}
			var endpoints []Endpoints
			if e, ok := c.Value("endpoints").(*Object); ok {
				str := func(k string) string { s, _ := e.Value(k).(string); return s }
				endpoints = append(endpoints, Endpoints{WellKnownDocument: str("wellKnownDocument"), Token: str("token"), JWKS: str("jwks"),
					Authorize: str("authorize"), Userinfo: str("userinfo"), Revoke: str("revoke"), EndSession: str("endSession"), Introspect: str("introspect")})
			}
			service, err := NewService(issuer, endpoints...)
			if err != nil {
				t.Fatal(err)
			}
			service.newUUID = counterUUID()
			keys := issuer.Keys().Keys(false)
			for i, ex := range c.Value("exchanges").([]any) {
				total++
				e := ex.(*Object)
				req := e.Value("request").(*Object)
				want := e.Value("response").(*Object)
				var body *strings.Reader
				if b, ok := req.Value("body").(string); ok {
					body = strings.NewReader(b)
				} else {
					body = strings.NewReader("")
				}
				r := httptest.NewRequest(req.Value("method").(string), "http://127.0.0.1"+req.Value("path").(string), body)
				r.RequestURI = req.Value("path").(string)
				r.Header = http.Header{}
				for _, k := range req.Value("headers").(*Object).Keys() {
					r.Header.Set(k, req.Value("headers").(*Object).Value(k).(string))
				}
				rec := httptest.NewRecorder()
				service.ServeHTTP(rec, r)
				res := rec.Result()
				gotBody := rec.Body.String()
				wantHeaders := want.Value("headers").(*Object)
				var gh, wh []string
				for k, v := range res.Header {
					gh = append(gh, strings.ToLower(k)+": "+strings.Join(v, ", "))
				}
				for _, k := range wantHeaders.Keys() {
					if k == "content-length" && res.Header.Get("Content-Length") != "" {
						// The length follows the body (tokens of randomized signatures differ).
						wh = append(wh, k+": "+res.Header.Get("Content-Length"))
						continue
					}
					wh = append(wh, k+": "+jsonv.ToString(wantHeaders.Value(k)))
				}
				sort.Strings(gh)
				sort.Strings(wh)
				name := fmt.Sprintf("%d %s %s", i, req.Value("method"), req.Value("path"))
				if res.StatusCode != int(want.Value("status").(float64)) {
					t.Errorf("%s: status %d, want %v (%s)", name, res.StatusCode, want.Value("status"), gotBody)
					continue
				}
				if strings.Join(gh, "\n") != strings.Join(wh, "\n") {
					if loc := res.Header.Get("Location"); loc != "" {
						if u, err := url.Parse(loc); err == nil {
							_ = u
						}
					}
					t.Errorf("%s: headers\n got: %v\nwant: %v", name, gh, wh)
				}
				if !sameTokens(gotBody, want.Value("body").(string), keys) {
					t.Errorf("%s: body\n got: %s\nwant: %s", name, gotBody, want.Value("body"))
				}
			}
		})
	}
	t.Logf("%d exchanges", total)
}
