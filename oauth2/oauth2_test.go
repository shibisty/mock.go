package oauth2

// Ports of oauth2-mock-server's tests (test/*.test.ts) that are about the library API:
// the key store, the issuer, the service hooks and routes, PKCE and the server.

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mock/internal/jsonv"
)

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func expectErr(t *testing.T, err error, msg string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), msg) {
		t.Errorf("error %v, want %q", err, msg)
	}
}

func TestKeyStoreGenerate(t *testing.T) {
	for _, c := range [][2]string{{"RS256", "RSA"}, {"RS384", "RSA"}, {"RS512", "RSA"}, {"PS256", "RSA"}, {"PS384", "RSA"}, {"PS512", "RSA"},
		{"ES256", "EC"}, {"ES384", "EC"}, {"ES512", "EC"}, {"Ed25519", "OKP"}, {"EdDSA", "OKP"}} {
		t.Run(c[0], func(t *testing.T) {
			store := NewKeyStore()
			key := must[JWK](t)(store.Generate(c[0]))
			if key.Alg() != c[0] || key.Kty() != c[1] || !regexp.MustCompile(`^[\w-]+$`).MatchString(key.Kid()) {
				t.Errorf("key %s", must[[]byte](t)(key.MarshalJSON()))
			}
			// The members come in jose's order, and the key signs verifiable tokens.
			want := map[string]string{"RSA": "kty,n,e,d,p,q,dp,dq,qi,kid,alg", "EC": "kty,x,y,crv,d,kid,alg", "OKP": "crv,d,x,kty,kid,alg"}[c[1]]
			if got := strings.Join(key.obj.Keys(), ","); got != want {
				t.Errorf("members %s, want %s", got, want)
			}
			issuer := NewIssuer()
			issuer.SetURL("https://issuer.example.com")
			must[JWK](t)(issuer.Keys().Add(key))
			token := must[string](t)(issuer.BuildToken(TokenOptions{}))
			if _, err := VerifyJWT(token, issuer.Keys().Keys(false)); err != nil {
				t.Error(err)
			}
		})
	}
	t.Run("EdDSA crv", func(t *testing.T) {
		key := must[JWK](t)(NewKeyStore().Generate("EdDSA", GenerateOptions{Crv: "Ed25519"}))
		if key.Get("crv") != "Ed25519" || key.Alg() != "EdDSA" {
			t.Errorf("%v", key)
		}
	})
	for _, alg := range []string{"RS123", "dunno"} {
		_, err := NewKeyStore().Generate(alg)
		expectErr(t, err, `Invalid or unsupported "alg" (Algorithm) value`)
	}
	for _, crv := range []string{"Ed007", "dunno"} {
		_, err := NewKeyStore().Generate("EdDSA", GenerateOptions{Crv: crv})
		expectErr(t, err, "Invalid or unsupported crv option provided, supported values are: Ed25519")
	}
	key := must[JWK](t)(NewKeyStore().Generate("RS256"))
	for _, p := range []string{"e", "n", "d", "p", "q", "dp", "dq", "qi"} {
		if !key.Has(p) {
			t.Errorf("no %s", p)
		}
	}
	if k := must[JWK](t)(NewKeyStore().Generate("RS256", GenerateOptions{Kid: "mine"})); k.Kid() != "mine" {
		t.Error(k.Kid())
	}
}

func keyObject(t *testing.T, name string) *Object { return testKey(t, name).Object() }

func TestKeyStoreAdd(t *testing.T) {
	cases := [][2]string{{"RSA", "rs256"}, {"EC", "es256"}, {"OKP", "eddsa"}, {"OKP", "ed25519"}}
	for _, c := range cases {
		key := must[JWK](t)(NewKeyStore().Add(testKey(t, c[1])))
		if key.Kty() != c[0] || key.Kid() != "test-"+c[1]+"-key" {
			t.Errorf("%v", key)
		}
		o := keyObject(t, c[1])
		o.Delete("alg")
		_, err := NewKeyStore().Add(o)
		expectErr(t, err, `Unspecified JWK "alg" property`)
		o = keyObject(t, c[1])
		o.Set("alg", "DUNNO256")
		_, err = NewKeyStore().Add(o)
		expectErr(t, err, `Unsupported JWK "alg" value ("DUNNO256")`)
	}
	pub := must[JWK](t)(PublicKey(testKey(t, "rs256")))
	_, err := NewKeyStore().Add(pub)
	expectErr(t, err, `Invalid JWK type. No "private" key related data has been found.`)
	for _, name := range []string{"es256", "eddsa"} {
		o := keyObject(t, name)
		o.Delete("d")
		_, err = NewKeyStore().Add(o)
		expectErr(t, err, `Invalid JWK type. No "private" key related data has been found.`)
	}
	o := keyObject(t, "eddsa")
	o.Set("crv", "Ed448")
	_, err = NewKeyStore().Add(o)
	expectErr(t, err, "Invalid or unsupported crv option provided, supported values are: Ed25519")

	// What jose and WebCrypto refuse (recorded with Node.js 22).
	invalid := []struct {
		name, key string
		change    func(o *Object)
		msg       string
	}{
		{"rsa without n", "rs256", func(o *Object) { o.Delete("n") }, "Invalid keyData"},
		{"rsa without p", "rs256", func(o *Object) { o.Delete("p") }, "Invalid keyData"},
		{"rsa as ES256", "rs256", func(o *Object) { o.Set("alg", "ES256") }, `Invalid or unsupported JWK "alg" (Algorithm) Parameter value`},
		{"ec as RS256", "es256", func(o *Object) { o.Set("alg", "RS256") }, `Invalid or unsupported JWK "alg" (Algorithm) Parameter value`},
		{"ec of another curve", "es256", func(o *Object) { o.Set("crv", "P-384") }, `JWK "crv" does not match the requested algorithm`},
		{"ec as ES384", "es256", func(o *Object) { o.Set("alg", "ES384") }, `JWK "crv" does not match the requested algorithm`},
		{"ec with a bad d", "es256", func(o *Object) { o.Set("d", "AAAA") }, "Invalid keyData"},
		{"ec with another d", "es256", func(o *Object) { o.Set("d", o.Value("x")) }, "Invalid keyData"},
		{"okp with a bad x", "eddsa", func(o *Object) { o.Set("x", "AAAA") }, "Invalid keyData"},
		{"okp as RS256", "eddsa", func(o *Object) { o.Set("alg", "RS256") }, `Invalid or unsupported JWK "alg" (Algorithm) Parameter value`},
	}
	for _, c := range invalid {
		o := keyObject(t, c.key)
		c.change(o)
		_, err := NewKeyStore().Add(o)
		if err == nil || err.Error() != c.msg {
			t.Errorf("%s: %v, want %q", c.name, err, c.msg)
		}
	}
	_, err = NewKeyStore().Add(map[string]any{"kty": "oct", "k": "AAAA", "alg": "HS256", "kid": "x"})
	expectErr(t, err, `Unsupported JWK "alg" value ("HS256")`)
	_, err = NewKeyStore().Add(map[string]any{"kty": "oct", "k": "AAAA", "alg": "RS256", "kid": "x"})
	expectErr(t, err, `Invalid JWK type. No "private" key related data has been found.`)
	_, err = NewKeyStore().Add(map[string]any{"kty": "XYZ", "alg": "RS256", "kid": "x"})
	expectErr(t, err, `Unsupported "kty" (Key Type) Parameter value`)
	o = keyObject(t, "es256")
	o.Delete("kid")
	if k := must[JWK](t)(NewKeyStore().Add(o)); len(k.Kid()) != 80 {
		t.Errorf("kid %q", k.Kid())
	}
	for _, bad := range []any{42, "[1]", []byte("{"), json.RawMessage("null")} {
		if _, err := NewKeyStore().Add(bad); err == nil {
			t.Errorf("%v added", bad)
		}
	}

	store := NewKeyStore()
	one := keyObject(t, "rs256")
	one.Set("kid", "new_id")
	must[JWK](t)(store.Add(one))
	if k, ok := store.Get("new_id"); !ok || k.Kty() != "RSA" {
		t.Error(k)
	}
	two := keyObject(t, "es256")
	two.Set("kid", "new_id")
	must[JWK](t)(store.Add(two))
	if k, ok := store.Get("new_id"); !ok || k.Kty() != "EC" || store.Len() != 1 {
		t.Error(k)
	}
}

func TestKeyStoreGetAndKeys(t *testing.T) {
	store := NewKeyStore()
	key1 := must[JWK](t)(store.Generate("RS256", GenerateOptions{Kid: "key-one"}))
	key2 := must[JWK](t)(store.Generate("RS256", GenerateOptions{Kid: "key-two"}))
	if k, _ := store.Get("key-one"); k.obj != key1.obj {
		t.Error("key-one")
	}
	if k, _ := store.Get("key-two"); k.obj != key2.obj {
		t.Error("key-two")
	}
	if _, ok := store.Get("non-existing-kid"); ok {
		t.Error("non-existing")
	}
	must[JWK](t)(store.Generate("RS256", GenerateOptions{Kid: "key-three"}))
	var seen []string
	for i := 0; i < 4; i++ {
		k, _ := store.Get("")
		seen = append(seen, k.Kid())
	}
	if seen[0] == seen[1] || seen[1] == seen[2] || seen[0] == seen[2] || seen[3] != seen[0] {
		t.Errorf("round robin %v", seen)
	}
	if _, ok := NewKeyStore().Get(""); ok {
		t.Error("empty store")
	}
	for _, private := range []bool{false, true} {
		keys := store.Keys(private)
		if len(keys) != 3 {
			t.Fatal(len(keys))
		}
		for _, k := range keys {
			for _, p := range []string{"e", "n"} {
				if !k.Has(p) {
					t.Errorf("no %s", p)
				}
			}
			for _, p := range rsaPrivate {
				if k.Has(p) != private {
					t.Errorf("%s exposed: %v", p, k.Has(p))
				}
			}
		}
	}
	for name, fields := range map[string][]string{"rs256": rsaPrivate, "es256": {"d"}, "eddsa": {"d"}, "ed25519": {"d"}} {
		s := NewKeyStore()
		must[JWK](t)(s.Add(testKey(t, name)))
		for _, f := range fields {
			if s.Keys(false)[0].Has(f) {
				t.Errorf("%s: %s exposed", name, f)
			}
		}
	}
	_, err := PublicKey(JWK{jsonv.FromPairs(jsonv.Pair{Key: "alg", Value: "HS256"})})
	expectErr(t, err, "Unsupported algo 'HS256'")
}

func TestIssuer(t *testing.T) {
	for _, c := range []struct {
		trailing *bool
		value    string
		want     string
	}{
		{nil, "https://issuer.example.com", "https://issuer.example.com"},
		{ptr(false), "https://issuer.example.com", "https://issuer.example.com"},
		{ptr(true), "https://issuer.example.com", "https://issuer.example.com/"},
		{nil, "https://issuer.example.com/", "https://issuer.example.com/"},
		{ptr(false), "https://issuer.example.com/", "https://issuer.example.com"},
		{ptr(true), "https://issuer.example.com/", "https://issuer.example.com/"},
	} {
		var i *Issuer
		if c.trailing != nil {
			i = NewIssuer(*c.trailing)
		} else {
			i = NewIssuer()
		}
		i.SetURL(c.value)
		if got, _ := i.URL(); got != c.want {
			t.Errorf("%s / %v => %s", c.value, c.trailing, got)
		}
	}

	issuer := NewIssuer()
	issuer.SetURL("https://issuer.example.com")
	for _, k := range []string{"rs256", "es256", "eddsa"} {
		must[JWK](t)(issuer.Keys().Add(testKey(t, k)))
	}
	_, err := issuer.BuildToken(TokenOptions{Kid: "unknown-kid"})
	expectErr(t, err, "Cannot build token: Unknown key.")
	noURL := NewIssuer()
	must[JWK](t)(noURL.Keys().Add(testKey(t, "rs256")))
	_, err = noURL.BuildToken(TokenOptions{})
	expectErr(t, err, "Unknown issuer url")

	verify := func(token string) (*Object, *Object) {
		t.Helper()
		payload, err := VerifyJWT(token, issuer.Keys().Keys(false))
		if err != nil {
			t.Fatal(err)
		}
		header, _, _ := DecodeJWT(token)
		return header, payload
	}
	for kid, alg := range map[string]string{"test-rs256-key": "RS256", "test-es256-key": "ES256", "test-eddsa-key": "EdDSA"} {
		now := float64(time.Now().Unix())
		expires := 1000
		token := must[string](t)(issuer.BuildToken(TokenOptions{Kid: kid, ExpiresIn: &expires}))
		if !regexp.MustCompile(`^[\w-]+\.[\w-]+\.[\w-]+$`).MatchString(token) {
			t.Error(token)
		}
		header, p := verify(token)
		if s, _ := jsonv.Stringify(header); s != fmt.Sprintf(`{"typ":"JWT","kid":"%s","alg":"%s"}`, kid, alg) {
			t.Errorf("header %s", s)
		}
		iat, exp, nbf := p.Value("iat").(float64), p.Value("exp").(float64), p.Value("nbf").(float64)
		if p.Value("iss") != "https://issuer.example.com" || iat < now || exp-iat != 1000 || nbf >= now {
			t.Errorf("payload %v", p)
		}
	}
	for _, scopes := range []any{"urn:scope-1 urn:scope-2", []string{"urn:scope-1", "urn:scope-2"},
		Transform(func(_, p *Object) { p.Set("scope", "urn:scope-1 urn:scope-2") })} {
		_, p := verify(must[string](t)(issuer.BuildToken(TokenOptions{Kid: "test-rs256-key", ScopesOrTransform: scopes})))
		if p.Value("scope") != "urn:scope-1 urn:scope-2" {
			t.Errorf("scope %v", p.Value("scope"))
		}
	}
	h, p := verify(must[string](t)(issuer.BuildToken(TokenOptions{Kid: "test-rs256-key", ScopesOrTransform: func(h, p *Object) {
		h.Set("x5t", "a-new-value")
		p.Set("sub", "the-subject")
	}})))
	if h.Value("x5t") != "a-new-value" || p.Value("sub") != "the-subject" {
		t.Error(h, p)
	}
	issuer.OnBeforeSigning(func(tok *Token) {
		tok.Header.Set("alg", "an-algorithm")
		tok.Header.Set("typ", "at+jwt")
		tok.Header.Set("x5t", "a-new-value")
		tok.Payload.Set("sub", "the-subject")
	}, true)
	h, p = verify(must[string](t)(issuer.BuildToken(TokenOptions{Kid: "test-rs256-key"})))
	if h.Value("x5t") != "a-new-value" || h.Value("typ") != "at+jwt" || h.Value("alg") != "RS256" || p.Value("sub") != "the-subject" {
		t.Error(h, p)
	}
	_, p = verify(must[string](t)(issuer.BuildToken(TokenOptions{Kid: "test-rs256-key"})))
	if p.Has("sub") {
		t.Error("the once listener ran again")
	}
}

func ptr[T any](v T) *T { return &v }

type harness struct {
	t       *testing.T
	service *Service
}

func newHarness(t *testing.T, issuerURL string, endpoints ...Endpoints) *harness {
	issuer := NewIssuer()
	issuer.SetURL(issuerURL)
	must[JWK](t)(issuer.Keys().Add(testKey(t, "rs256")))
	return &harness{t, must[*Service](t)(NewService(issuer, endpoints...))}
}

type result struct {
	status int
	header http.Header
	body   string
}

func (r result) json() *Object {
	v, _ := jsonv.Parse(r.body)
	o, _ := v.(*Object)
	return o
}

func (h *harness) do(method, target string, body string, headers ...string) result {
	h.t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	h.service.ServeHTTP(rec, r)
	return result{rec.Code, rec.Header(), rec.Body.String()}
}

func (h *harness) form(target, body string, headers ...string) result {
	return h.do("POST", target, body, append([]string{"Content-Type", "application/x-www-form-urlencoded"}, headers...)...)
}

func expectProblem(t *testing.T, r result, detail string) {
	t.Helper()
	if r.status != 400 || r.json() == nil || r.json().Value("detail") != detail || r.json().Value("title") != "Bad Request" {
		t.Errorf("got %d %s, want 400 %q", r.status, r.body, detail)
	}
}

func TestServiceEndpoints(t *testing.T) {
	_, err := NewService(NewIssuer(), Endpoints{Token: "invalid-token", Authorize: "/valid-auth", JWKS: "invalid-jwks"})
	expectErr(t, err, `All endpoint paths must start with a forward slash. Invalid endpoints: "token": "invalid-token", "jwks": "invalid-jwks"`)
	must[*Service](t)(NewService(NewIssuer()))

	for _, issuerURL := range []string{"https://issuer.example.com", "https://issuer.example.com/"} {
		h := newHarness(t, issuerURL, Endpoints{WellKnownDocument: "/custom-well-known", JWKS: "/custom-jwks", Token: "/custom-token",
			Authorize: "/custom-authorize", Userinfo: "/custom-userinfo", Introspect: "/custom-introspect"})
		prefix := strings.TrimSuffix(issuerURL, "/")
		doc := h.do("GET", "/custom-well-known", "").json()
		for k, v := range map[string]string{"jwks_uri": "/custom-jwks", "token_endpoint": "/custom-token", "authorization_endpoint": "/custom-authorize",
			"userinfo_endpoint": "/custom-userinfo", "revocation_endpoint": "/revoke", "end_session_endpoint": "/endsession", "introspection_endpoint": "/custom-introspect"} {
			if doc.Value(k) != prefix+v {
				t.Errorf("%s = %v", k, doc.Value(k))
			}
		}
		for _, c := range []struct {
			method, target string
			status         int
		}{
			{"GET", "/custom-jwks", 200}, {"GET", "/jwks", 404}, {"GET", "/custom-userinfo", 200}, {"GET", "/userinfo", 404}, {"GET", "/authorize", 404},
			{"GET", "/custom-authorize?redirect_uri=http://example.com&scope=dummy_scope&state=1", 302},
			{"GET", "/endsession?post_logout_redirect_uri=http://example.com", 302},
			{"POST", "/custom-token", 400}, {"POST", "/token", 404}, {"POST", "/revoke", 200}, {"POST", "/custom-introspect", 200},
		} {
			if r := h.do(c.method, c.target, ""); r.status != c.status {
				t.Errorf("%s %s: %d, want %d", c.method, c.target, r.status, c.status)
			}
		}
	}
}

func TestServiceHooks(t *testing.T) {
	h := newHarness(t, "https://issuer.example.com")
	s := h.service
	t.Run("discovery", func(t *testing.T) {
		original := h.do("GET", "/.well-known/openid-configuration", "")
		var seen *Request
		s.On(BeforeWellKnownOpenIdConfiguration, func(r *MutableResponse, req *Request) {
			seen = req
			r.Body.(*Object).Set("authorization_endpoint", "http://localhost:8080/browser-authorize")
		})
		changed := h.do("GET", "/.well-known/openid-configuration", "", "X-Scenario", "browser-host")
		if seen == nil || seen.URL.Path != "/.well-known/openid-configuration" || seen.Header.Get("X-Scenario") != "browser-host" {
			t.Error("request")
		}
		want := original.json()
		want.Set("authorization_endpoint", "http://localhost:8080/browser-authorize")
		if s, _ := jsonv.Stringify(want); changed.body != s {
			t.Errorf("changed %s", changed.body)
		}
		if next := h.do("GET", "/.well-known/openid-configuration", ""); next.body != changed.body {
			t.Error("persistent")
		}
		s.RemoveAllListeners()
		s.Once(BeforeWellKnownOpenIdConfiguration, func(r *MutableResponse, _ *Request) {
			r.Body = map[string]string{"error": "temporarily_unavailable"}
			r.StatusCode = 503
		})
		if r := h.do("GET", "/.well-known/openid-configuration", ""); r.status != 503 || r.body != `{"error":"temporarily_unavailable"}` {
			t.Errorf("%d %s", r.status, r.body)
		}
		if r := h.do("GET", "/.well-known/openid-configuration", ""); r.body != original.body {
			t.Error("once")
		}
		s.Once(BeforeWellKnownOpenIdConfiguration, func(r *MutableResponse, _ *Request) {
			r.Body = ""
			r.StatusCode = 204
		})
		if r := h.do("GET", "/.well-known/openid-configuration", ""); r.status != 204 || r.body != "" {
			// Node.js sends no body with a 204.
			t.Errorf("%d %q", r.status, r.body)
		}
		other := must[*Service](t)(NewService(s.Issuer()))
		s.Once(BeforeWellKnownOpenIdConfiguration, func(r *MutableResponse, _ *Request) {
			o := r.Body.(*Object)
			o.Set("code_challenge_methods_supported", append(o.Value("code_challenge_methods_supported").([]any), "custom-test-method"))
		})
		if r := h.do("GET", "/.well-known/openid-configuration", "").json(); jsString(r.Value("code_challenge_methods_supported")) != "plain,S256,custom-test-method" {
			t.Error(r)
		}
		rec := httptest.NewRecorder()
		other.ServeHTTP(rec, httptest.NewRequest("GET", "/.well-known/openid-configuration", nil))
		if h.do("GET", "/.well-known/openid-configuration", "").body != original.body || rec.Body.String() != original.body {
			t.Error("mutations are not local")
		}
	})
	t.Run("authorize redirect", func(t *testing.T) {
		s.Once(BeforeAuthorizeRedirect, func(r *MutableRedirectURI, _ *Request) {
			if !regexp.MustCompile(`http://example.com/callback\?code=[^&]+&state=state123`).MatchString(r.URL.String()) {
				t.Error(r.URL)
			}
			r.URL.SetHostname("foo.com")
			r.URL.SetPathname("/cb")
			r.URL.SetProtocol("https")
			r.URL.SetParam("code", "testcode")
			r.URL.SetParam("extra_param", "value")
			r.URL.DeleteParam("state")
		})
		r := h.do("GET", "/authorize?response_type=code&redirect_uri=http://example.com/callback&scope=dummy_scope&state=state123&client_id=abcecedf", "")
		if loc := r.header.Get("Location"); loc != "https://foo.com/cb?code=testcode&extra_param=value" {
			t.Errorf("location %s", loc)
		}
	})
	t.Run("token response", func(t *testing.T) {
		s.Once(BeforeResponse, func(r *MutableResponse, _ *Request) {
			o := r.Body.(*Object)
			o.Set("expires_in", 9000)
			o.Set("some_stuff", "whatever")
			r.StatusCode = 302
		})
		r := h.form("/token", "grant_type=authorization_code&code=6b575dd1&redirect_uri=https%3A%2F%2Fexample.com%2Fcallback",
			"Authorization", "Basic "+b64std("dummy_client_id:dummy_client_secret"))
		o := r.json()
		if r.status != 302 || o.Value("expires_in") != 9000.0 || o.Value("some_stuff") != "whatever" || o.Value("scope") != "dummy" || !o.Has("id_token") || !o.Has("refresh_token") {
			t.Errorf("%d %s", r.status, r.body)
		}
	})
	t.Run("token signing", func(t *testing.T) {
		s.Once(BeforeTokenSigning, func(tok *Token, req *Request) {
			tok.Payload.Set("custom_header", req.Header.Get("Custom-Header"))
			tok.Payload.Set("iss", "https://tada.com")
			body := req.ParsedBody.(*Object)
			tok.Payload.Set("client_id_from_request_body", body.Value("client_id"))
		})
		r := h.form("/token", "grant_type=client_credentials&scope=a-test-scope&client_id=a-body-client-id", "Custom-Header", "custom-token-value")
		if r.header.Get("Cache-Control") != "no-store" || r.header.Get("Pragma") != "no-cache" {
			t.Error(r.header)
		}
		p := must[*Object](t)(VerifyJWT(r.json().Value("access_token").(string), s.Issuer().Keys().Keys(false)))
		if p.Value("iss") != "https://tada.com" || p.Value("scope") != "a-test-scope" || p.Value("custom_header") != "custom-token-value" || p.Value("client_id_from_request_body") != "a-body-client-id" {
			t.Error(p)
		}
	})
	t.Run("userinfo, revoke, introspect", func(t *testing.T) {
		s.Once(BeforeUserinfo, func(r *MutableResponse, _ *Request) {
			r.Body = map[string]string{"error": "invalid_token", "error_description": "token is expired"}
			r.StatusCode = 401
		})
		if r := h.do("GET", "/userinfo", ""); r.status != 401 || r.json().Value("error") != "invalid_token" {
			t.Errorf("%d %s", r.status, r.body)
		}
		s.Once(BeforeRevoke, func(r *StatusCodeMutableResponse, _ *Request) { r.StatusCode = 204 })
		if r := h.form("/revoke", "token=x"); r.status != 204 || r.body != "" {
			t.Errorf("%d %s", r.status, r.body)
		}
		s.Once(BeforeIntrospect, func(r *MutableResponse, _ *Request) {
			r.Body = map[string]any{"active": true, "scope": "dummy", "username": "johndoe"}
		})
		if r := h.do("POST", "/introspect", ""); r.json().Value("username") != "johndoe" {
			t.Error(r.body)
		}
	})
	t.Run("post logout", func(t *testing.T) {
		called := false
		s.Once(BeforePostLogoutRedirect, func(*MutableRedirectURI, *Request) { called = true })
		if r := h.do("GET", "/endsession", ""); r.status != 200 || called {
			t.Error("called without a redirect URI")
		}
		s.RemoveAllListeners(BeforePostLogoutRedirect)
		s.Once(BeforePostLogoutRedirect, func(r *MutableRedirectURI, _ *Request) {
			if r.URL.String() != "http://example.com/signin?param=test" {
				t.Error(r.URL)
			}
			r.URL.SetHostname("post-logout.com")
		})
		r := h.do("GET", "/endsession?post_logout_redirect_uri="+url.QueryEscape("http://example.com/signin?param=test"), "")
		if loc := r.header.Get("Location"); loc != "http://post-logout.com/signin?param=test" {
			t.Error(loc)
		}
	})
	t.Run("listeners", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Error("a handler of the wrong type was accepted")
			}
		}()
		if s.ListenerCount(BeforeIntrospect) != 0 {
			t.Error("count")
		}
		s.On(BeforeIntrospect, func(*Token, *Request) {})
	})
}

func b64std(s string) string {
	return strings.TrimRight(strings.NewReplacer("-", "+", "_", "/").Replace(b64.EncodeToString([]byte(s))), "") + strings.Repeat("=", (4-len(b64.EncodeToString([]byte(s)))%4)%4)
}

func TestServicePKCE(t *testing.T) {
	h := newHarness(t, "https://issuer.example.com")
	codeOf := func(r result) string {
		u, _ := url.Parse(r.header.Get("Location"))
		return u.Query().Get("code")
	}
	authorize := func(challenge, method string) string {
		q := url.Values{"response_type": {"code"}, "redirect_uri": {"http://example.com/callback"}, "code_challenge": {challenge}}
		if method != "" {
			q.Set("code_challenge_method", method)
		}
		return codeOf(h.do("GET", "/authorize?"+q.Encode(), ""))
	}
	verifier := NewPKCEVerifier()
	if !IsValidPKCECodeVerifier(verifier) {
		t.Fatal(verifier)
	}
	for _, method := range []string{"S256", "plain", ""} {
		m := method
		if m == "" {
			m = "plain"
		}
		challenge := must[string](t)(PKCECodeChallenge(verifier, m))
		code := authorize(challenge, method)
		r := h.form("/token", "grant_type=authorization_code&code="+code+"&code_verifier="+verifier)
		if r.status != 200 {
			t.Errorf("%s: %d %s", method, r.status, r.body)
		}
	}
	code := authorize(verifier, "S256")
	expectProblem(t, h.form("/token", "grant_type=authorization_code&code="+code+"&code_verifier="+verifier), "code_verifier provided does not match code_challenge")
	code = authorize(verifier, "plain")
	expectProblem(t, h.form("/token", "grant_type=authorization_code&code="+code+"&code_verifier=invalid"),
		"Invalid 'code_verifier'. The verifier does not conform with the RFC7636 spec. Ref: https://datatracker.ietf.org/doc/html/rfc7636#section-4.1")
	expectProblem(t, h.do("GET", "/authorize?response_type=code&redirect_uri=http://a&code_challenge=x&code_challenge_method=S512", ""),
		"Unsupported code_challenge method S512. The following code_challenge_method are supported: plain, S256")
	if _, err := PKCECodeChallenge("x", "S512"); err == nil {
		t.Error("S512")
	}
	for _, v := range []string{strings.Repeat("a", 43), strings.Repeat("A-._~9", 21)} {
		if !IsValidPKCECodeVerifier(v) {
			t.Error(v)
		}
	}
	for _, v := range []string{strings.Repeat("a", 42), strings.Repeat("a", 129), strings.Repeat("a", 42) + "!"} {
		if IsValidPKCECodeVerifier(v) {
			t.Error(v)
		}
	}
	if c := must[string](t)(PKCECodeChallenge("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk", "S256")); c != "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM" {
		t.Error(c)
	}
}

func TestAddRoute(t *testing.T) {
	newService := func() *harness { return newHarness(t, "https://example.com") }
	hello := func(r *Request, w *ResponseWriter) error {
		name := "Nope!"
		if o, ok := r.ParsedBody.(*Object); ok {
			if n, ok := o.Value("name").(string); ok {
				name = n
			}
		}
		query, _ := jsonv.Stringify(r.Query)
		w.SendJSON(map[string]string{"message": "Hello " + name, "query": query}, 200)
		return nil
	}
	for _, method := range []string{"GET", "DELETE", "POST", "PUT", "PATCH"} {
		h := newService()
		if err := h.service.AddRoute(method, "/custom", hello); err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct{ query, want string }{{"", "{}"}, {"a=one", `{"a":"one"}`}, {"a=one&a=two", `{"a":["one","two"]}`}} {
			r := h.do(method, "/custom?"+c.query, "")
			if r.json().Value("query") != c.want {
				t.Errorf("%s %s: %s", method, c.query, r.body)
			}
		}
		if method == "GET" || method == "DELETE" {
			continue
		}
		for _, c := range [][3]string{
			{"application/json", `{ "name": "World!" }`, "Hello World!"},
			{"application/x-www-form-urlencoded", "name=World!", "Hello World!"},
			{"text/plain", `{ "name": "World!" }`, "Hello Nope!"},
			{"text/plain", "name=World!", "Hello Nope!"},
		} {
			if r := h.do(method, "/custom", c[1], "Content-Type", c[0]); r.json().Value("message") != c[2] {
				t.Errorf("%s %s: %s", method, c[0], r.body)
			}
		}
	}
	h := newService()
	must[struct{}](t)(struct{}{}, h.service.AddRoute("GET", "/bad", func(*Request, *ResponseWriter) error {
		return &AssertionError{Message: "This is a bad request"}
	}))
	expectProblem(t, h.do("GET", "/bad", ""), "This is a bad request")
	must[struct{}](t)(struct{}{}, h.service.AddRoute("GET", "/oops", func(*Request, *ResponseWriter) error {
		return errors.New("Error thrown on purpose for testing. Nothing to worry about :)")
	}))
	if r := h.do("GET", "/oops", ""); r.status != 500 || !strings.Contains(r.header.Get("Content-Type"), "application/problem+json") ||
		r.json().Value("detail") != "Most certainly a bug in the library code. Check the logs for more details and report this to the maintainers." {
		t.Errorf("%d %s", r.status, r.body)
	}
	must[struct{}](t)(struct{}{}, h.service.AddRoute("GET", "/panic", func(*Request, *ResponseWriter) error { panic("boom") }))
	if r := h.do("GET", "/panic", ""); r.status != 500 {
		t.Error(r.status)
	}
	for _, m := range []string{"OPTIONS", "HEAD", "TRACE", "CONNECT"} {
		expectErr(t, h.service.AddRoute(m, "/custom", hello), "Invalid HTTP method: "+m)
	}
	expectErr(t, h.service.AddRoute("GET", "custom", hello), "Invalid path: 'custom'. Path should start with a forward slash ('/').")
	expectErr(t, h.service.AddRoute("POST", "/token", hello), "Route already exists: 'POST /token'")
	must[struct{}](t)(struct{}{}, h.service.AddRoute("GET", "/custom", hello))
	expectErr(t, h.service.AddRoute("GET", "/custom", hello), "Route already exists: 'GET /custom'")
	expectErr(t, h.service.AddRoute("GET", "/custom/", hello), "Route already exists: 'GET /custom'")
}

func TestHelpers(t *testing.T) {
	for in, want := range map[string]string{"/foo/": "/foo", "/foo": "/foo", "/": "/", "/a?b=1": "/a"} {
		if got := normalizePath(in); got != want {
			t.Errorf("normalizePath(%q) = %q", in, got)
		}
	}
	if urlCombine("https://a.b", "/x") != "https://a.b/x" || urlCombine("https://a.b/", "/x") != "https://a.b/x" {
		t.Error("urlCombine")
	}
	parse := func(ct, body string) (any, error) {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		if ct != "" {
			r.Header.Set("Content-Type", ct)
		}
		return parseBody(r)
	}
	if _, err := parse("application/json", "42"); err == nil || err.Error() != "Invalid JSON body: expected an object or array" {
		t.Error(err)
	}
	if v, _ := parse("application/json", `{"a":1}`); v.(*Object).Value("a") != 1.0 {
		t.Error(v)
	}
	if v, _ := parse("application/json", `[1]`); len(v.([]any)) != 1 {
		t.Error(v)
	}
	for _, ct := range []string{"text/plain", ""} {
		if v, _ := parse(ct, `{"a":1}`); v != nil {
			t.Error(v)
		}
	}
	if v, _ := parse("application/x-www-form-urlencoded", "a=1&b=x+y&a=2"); jsString(v.(*Object).Value("a")) != "1,2" || v.(*Object).Value("b") != "x y" {
		t.Error(v)
	}
	query := func(target string) string {
		s, _ := jsonv.Stringify(parseQuery(httptest.NewRequest("GET", target, nil)))
		return s
	}
	for target, want := range map[string]string{"/?a=1": `{"a":"1"}`, "/?a=1&a=2": `{"a":["1","2"]}`, "/?a=1&a=2&a=3": `{"a":["1","2","3"]}`, "/": "{}"} {
		if got := query(target); got != want {
			t.Errorf("%s: %s", target, got)
		}
	}
	for _, c := range []struct {
		assertion, want string
	}{
		{"nodot", "Invalid 'assertion' format: expected at least header.payload"},
		{"", "Invalid 'assertion' format: expected at least header.payload"},
		{"a." + b64.EncodeToString([]byte("{bad")), "Invalid 'assertion' payload: malformed JSON"},
		{"a." + b64.EncodeToString([]byte(`"str"`)), "Invalid 'assertion' payload: expected an object"},
		{"a." + b64.EncodeToString([]byte("1")), "Invalid 'assertion' payload: expected an object"},
		{"a." + b64.EncodeToString([]byte(`{"x":1}`)), "Invalid 'assertion' payload: 'sub' claim is expected to be a string"},
		{"a." + b64.EncodeToString([]byte(`{"sub":1}`)), "Invalid 'assertion' payload: 'sub' claim is expected to be a string"},
	} {
		_, err := ParseJWTBearerAssertion(c.assertion)
		expectErr(t, err, c.want)
	}
	for _, a := range []string{"h." + b64.EncodeToString([]byte(`{"sub":"x","n":1}`)), "h." + b64.EncodeToString([]byte(`{"sub":"x","n":1}`)) + ".s"} {
		if p := must[*Object](t)(ParseJWTBearerAssertion(a)); p.Value("sub") != "x" || p.Value("n") != 1.0 {
			t.Error(p)
		}
	}
	for _, c := range []struct {
		body any
		msg  string
	}{
		{nil, "Invalid token request body"}, {[]any{}, "Invalid token request body"},
		{jsonv.FromPairs(), "Invalid 'grant_type' type"},
		{jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "scope", Value: 1.0}), "Invalid 'scope' type"},
		{jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "code", Value: 1.0}), "Invalid 'code' type"},
		{jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "aud", Value: []any{"a", 1.0}}), "Invalid 'aud' type"},
		{jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "aud", Value: 1.0}), "Invalid 'aud' type"},
		{jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "assertion", Value: 1.0}), "Invalid 'assertion' type"},
	} {
		_, err := assertIsValidTokenRequest(c.body)
		expectErr(t, err, c.msg)
	}
	if _, err := assertIsValidTokenRequest(jsonv.FromPairs(jsonv.Pair{Key: "grant_type", Value: "x"}, jsonv.Pair{Key: "aud", Value: []any{"a"}})); err != nil {
		t.Error(err)
	}
	u := must[*URL](t)(ParseURL("http://example.com:80/a?x=1&y=2&x=3#f"))
	u.SetParam("x", "a b+c&")
	u.SetProtocol("https:")
	if u.Href() != "https://example.com/a?x=a+b%2Bc%26&y=2#f" {
		t.Error(u.Href())
	}
	if v, ok := u.Param("y"); !ok || v != "2" || len(u.Params()) != 2 {
		t.Error(u.Params())
	}
	u.DeleteParam("x")
	u.DeleteParam("y")
	if err := u.SetHref("mailto:x"); err != nil || u.Href() != "mailto:x" {
		t.Error(u.Href())
	}
	u.SetPathname("/ignored")
	if err := u.SetHref("::"); err == nil {
		t.Error("::")
	}
}

func TestServer(t *testing.T) {
	srv := must[*Server](t)(NewServer(Options{}))
	if srv.Listening() {
		t.Error("listening")
	}
	if _, err := srv.Address(); err == nil {
		t.Error("address")
	}
	expectErr(t, srv.Stop(), "Server is not started.")
	must[JWK](t)(srv.Issuer().Keys().Generate("RS256"))
	ok(t, srv.Start(0, "127.0.0.1"))
	expectErr(t, srv.Start(0, "127.0.0.1"), "Server has already been started.")
	addr := must[*net.TCPAddr](t)(srv.Address())
	if u, _ := srv.Issuer().URL(); u != fmt.Sprintf("http://localhost:%d", addr.Port) {
		t.Error(u)
	}
	if srv.Service() == nil || !srv.Listening() {
		t.Error("service")
	}
	resp := must[*http.Response](t)(http.Post(fmt.Sprintf("http://127.0.0.1:%d/token", addr.Port), "multipart/form-data; boundary=x", strings.NewReader("--x--")))
	if resp.StatusCode != 400 {
		t.Error(resp.StatusCode)
	}
	resp = must[*http.Response](t)(http.Get(fmt.Sprintf("http://127.0.0.1:%d/.well-known/openid-configuration", addr.Port)))
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), fmt.Sprintf(`"issuer":"http://localhost:%d"`, addr.Port)) {
		t.Error(string(body))
	}
	ok(t, srv.Stop())
	if _, set := srv.Issuer().URL(); set {
		t.Error("issuer url kept")
	}

	_, err := NewServer(Options{KeyFile: "k"})
	expectErr(t, err, "Both key and cert need to be supplied to start the server with https")
	_, err = NewServer(Options{CertFile: "c"})
	expectErr(t, err, "Both key and cert need to be supplied to start the server with https")
	_, err = NewServer(Options{Endpoints: Endpoints{Token: "x"}})
	expectErr(t, err, "All endpoint paths must start with a forward slash")
	_, err = NewServer(Options{KeyFile: "missing", CertFile: "missing"})
	if err == nil {
		t.Error("missing files")
	}

	for _, c := range []struct {
		trailing *bool
		want     string
	}{{nil, "http://localhost:%d"}, {ptr(true), "http://localhost:%d/"}, {ptr(false), "http://localhost:%d"}} {
		s := must[*Server](t)(NewServer(Options{TrailingSlash: c.trailing, Endpoints: Endpoints{Token: "/custom-token"}}))
		ok(t, s.Start(0, ""))
		a, _ := s.Address()
		if u, _ := s.Issuer().URL(); u != fmt.Sprintf(c.want, a.Port) {
			t.Error(u)
		}
		ok(t, s.Stop())
	}
	if srvURL := must[*Server](t)(NewServer(Options{})).issuerURL("192.168.0.2", 80); srvURL != "http://192.168.0.2" {
		t.Error(srvURL)
	}
	if srvURL := must[*Server](t)(NewServer(Options{})).issuerURL("fe80::1", 8080); srvURL != "http://[fe80::1]:8080" {
		t.Error(srvURL)
	}
	for _, h := range []string{"0.0.0.0", "127.0.0.2", "::", "::1"} {
		if srvURL := must[*Server](t)(NewServer(Options{})).issuerURL(h, 1); srvURL != "http://localhost:1" {
			t.Error(h, srvURL)
		}
	}
}

func TestServerHTTPS(t *testing.T) {
	dir := t.TempDir()
	cert := httptest.NewUnstartedServer(nil)
	cert.StartTLS()
	cert.Close()
	_ = cert
	key, crt := writeSelfSigned(t, dir)
	srv := must[*Server](t)(NewServer(Options{KeyFile: key, CertFile: crt}))
	ok(t, srv.Start(0, "127.0.0.1"))
	defer srv.Stop()
	a, _ := srv.Address()
	if u, _ := srv.Issuer().URL(); u != fmt.Sprintf("https://localhost:%d", a.Port) {
		t.Error(u)
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp := must[*http.Response](t)(client.Get(fmt.Sprintf("https://127.0.0.1:%d/jwks", a.Port)))
	if resp.StatusCode != 200 {
		t.Error(resp.StatusCode)
	}
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeSelfSigned(t *testing.T, dir string) (string, string) {
	key := filepath.Join(dir, "key.pem")
	crt := filepath.Join(dir, "cert.pem")
	src, err := os.ReadFile("../testdata/oauth2/keys/localhost-key.pem")
	if err != nil {
		t.Skip("no certificate")
	}
	ok(t, os.WriteFile(key, src, 0o600))
	src, _ = os.ReadFile("../testdata/oauth2/keys/localhost-cert.pem")
	ok(t, os.WriteFile(crt, src, 0o600))
	return key, crt
}
