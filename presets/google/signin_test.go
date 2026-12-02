package google

import (
	"bufio"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"mock"
	"mock/internal/jsonv"
)

const testClient = "123-mock.apps.googleusercontent.com"

// Google's openid-configuration (testdata/google/openid-configuration.json, read from
// accounts.google.com) is what SignIn serves.
func TestOpenIDConfigurationIsGoogles(t *testing.T) {
	want, err := os.ReadFile("../../testdata/google/openid-configuration.json")
	if err != nil {
		t.Fatal(err)
	}
	wv, _ := jsonv.Parse(string(want))
	wantText, _ := jsonv.Stringify(wv)
	got, _ := jsonv.Stringify(NewSignIn(SignInOptions{}).OpenIDConfiguration())
	if got != wantText {
		t.Errorf("\n got %s\nwant %s", got, wantText)
	}
	local, _ := jsonv.Stringify(NewSignIn(SignInOptions{BaseURL: "http://localhost:4010/"}).OpenIDConfiguration())
	if !strings.Contains(local, `"token_endpoint":"http://localhost:4010/token"`) || !strings.Contains(local, `"issuer":"https://accounts.google.com"`) {
		t.Error(local)
	}
}

// google-auth-library's flows passed against SignIn (testdata/google/signin.jsonl).
func TestGoogleAuthLibraryRecording(t *testing.T) {
	f, err := os.Open("../../testdata/google/signin.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	steps := 0
	for sc.Scan() {
		var rec struct {
			Step  string
			OK    bool
			Error string
		}
		_ = json.Unmarshal(sc.Bytes(), &rec)
		if rec.Step == "" {
			continue
		}
		steps++
		if !rec.OK {
			t.Errorf("%s: %s", rec.Step, rec.Error)
		}
	}
	if steps < 15 {
		t.Errorf("%d steps", steps)
	}
}

type signinClient struct {
	t   *testing.T
	srv *mock.Server
	c   *http.Client
}

func newSigninClient(t *testing.T, s *SignIn) *signinClient {
	srv := mock.NewServer(s.Handlers()...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &signinClient{t: t, srv: srv, c: c}
}

func (c *signinClient) do(method, u string, form url.Values, header map[string]string) (int, http.Header, map[string]any) {
	c.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, _ := http.NewRequest(method, u, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m == nil {
		m = map[string]any{"_raw": string(b)}
	}
	return resp.StatusCode, resp.Header, m
}

func (c *signinClient) authorize(params url.Values) *url.URL {
	c.t.Helper()
	status, h, body := c.do("GET", AuthorizationEndpoint+"?"+params.Encode(), nil, nil)
	if status != 302 {
		c.t.Fatalf("authorize: %d %v", status, body)
	}
	u, _ := url.Parse(h.Get("Location"))
	return u
}

func claimsOf(t *testing.T, s *SignIn, token string) map[string]any {
	t.Helper()
	_, claims, err := s.verify(token)
	if err != nil {
		t.Fatal(err)
	}
	return claims
}

func TestSignInCodeFlow(t *testing.T) {
	user := User{Sub: "42", Email: "a@example.com", EmailVerified: true, Name: "A B", GivenName: "A", FamilyName: "B", Locale: "uk", HostedDomain: "example.com"}
	s := NewSignIn(SignInOptions{Users: []User{DefaultUser, user}})
	c := newSigninClient(t, s)
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	sum := sha256.Sum256([]byte(verifier))
	loc := c.authorize(url.Values{"client_id": {testClient}, "redirect_uri": {"http://localhost/cb?x=1"}, "response_type": {"code"},
		"scope": {"openid email profile"}, "state": {"s1"}, "nonce": {"n1"}, "access_type": {"offline"}, "login_hint": {"a@example.com"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}})
	q := loc.Query()
	if loc.Host != "localhost" || q.Get("x") != "1" || q.Get("state") != "s1" || q.Get("iss") != Issuer || !strings.HasPrefix(q.Get("code"), "4/0") ||
		q.Get("scope") != "openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile" {
		t.Fatal(loc)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "redirect_uri": {"http://localhost/cb?x=1"}, "client_id": {testClient}, "client_secret": {"s"}}
	if st, _, b := c.do("POST", TokenEndpoint, form, nil); st != 400 || b["error_description"] != "Missing code verifier." {
		t.Error(st, b)
	}
	form.Set("code_verifier", "wrong")
	if st, _, b := c.do("POST", TokenEndpoint, form, nil); st != 400 || b["error_description"] != "Invalid code verifier." {
		t.Error(st, b)
	}
	form.Set("code_verifier", verifier)
	form.Set("redirect_uri", "http://other/cb")
	if st, _, b := c.do("POST", TokenEndpoint, form, nil); st != 400 || b["error"] != "redirect_uri_mismatch" {
		t.Error(st, b)
	}
	form.Set("redirect_uri", "http://localhost/cb?x=1")
	st, h, tok := c.do("POST", TokenEndpoint, form, nil)
	if st != 200 || h.Get("Content-Type") != "application/json; charset=utf-8" || tok["token_type"] != "Bearer" || tok["expires_in"] != 3599.0 ||
		!strings.HasPrefix(tok["refresh_token"].(string), "1//") || !strings.HasPrefix(tok["access_token"].(string), "ya29.") {
		t.Fatal(st, tok)
	}
	if st, _, b := c.do("POST", TokenEndpoint, form, nil); st != 400 || b["error"] != "invalid_grant" {
		t.Error("code reused:", st, b)
	}
	claims := claimsOf(t, s, tok["id_token"].(string))
	access := tok["access_token"].(string)
	ah := sha256.Sum256([]byte(access))
	if claims["iss"] != Issuer || claims["aud"] != testClient || claims["azp"] != testClient || claims["sub"] != "42" || claims["hd"] != "example.com" ||
		claims["nonce"] != "n1" || claims["email_verified"] != true || claims["locale"] != "uk" || claims["at_hash"] != base64.RawURLEncoding.EncodeToString(ah[:16]) {
		t.Error(claims)
	}

	// userinfo, tokeninfo
	bearer := map[string]string{"Authorization": "Bearer " + access}
	if st, _, b := c.do("GET", UserinfoEndpoint, nil, bearer); st != 200 || b["sub"] != "42" || b["hd"] != "example.com" || b["given_name"] != "A" {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", "https://www.googleapis.com/oauth2/v2/userinfo", nil, bearer); st != 200 || b["id"] != "42" || b["verified_email"] != true {
		t.Error(st, b)
	}
	if st, h, b := c.do("GET", UserinfoEndpoint, nil, map[string]string{"Authorization": "Bearer nope"}); st != 401 || b["error_description"] != "Invalid Credentials" || h.Get("WWW-Authenticate") == "" {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", "https://www.googleapis.com/oauth2/v2/userinfo", nil, nil); st != 401 || !strings.Contains(jsonString(b), "UNAUTHENTICATED") {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", "https://www.googleapis.com/oauth2/v2/userinfo", nil, map[string]string{"Authorization": "Bearer nope"}); st != 401 || !strings.Contains(jsonString(b), "invalid authentication credentials") {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", TokenInfoEndpoint+"?access_token="+url.QueryEscape(access), nil, nil); st != 200 || b["aud"] != testClient || b["email"] != "a@example.com" ||
		b["email_verified"] != "true" || b["access_type"] != "offline" || b["expires_in"] == nil {
		t.Error(st, b)
	}
	if st, _, b := c.do("POST", TokenInfoEndpoint, url.Values{"id_token": {tok["id_token"].(string)}}, nil); st != 200 || b["sub"] != "42" || b["alg"] != "RS256" || b["email_verified"] != "true" {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", TokenInfoEndpoint+"?id_token=x.y.z", nil, nil); st != 400 || b["error"] != "invalid_token" {
		t.Error(st, b)
	}

	// refresh, with Basic client authentication
	rf := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}}
	st, _, r2 := c.do("POST", TokenEndpoint, rf, map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(testClient+":s"))})
	if st != 200 || r2["refresh_token"] != nil || r2["id_token"] == nil || r2["access_token"] == access {
		t.Fatal(st, r2)
	}
	if c2 := claimsOf(t, s, r2["id_token"].(string)); c2["nonce"] != nil {
		t.Error("nonce on refresh")
	}
	rf.Set("client_id", "other")
	if st, _, b := c.do("POST", TokenEndpoint, rf, nil); st != 401 || b["error"] != "unauthorized_client" {
		t.Error(st, b)
	}

	// revoke the refresh token: its access tokens go too
	if st, _, _ := c.do("POST", RevocationEndpoint+"?token="+url.QueryEscape(tok["refresh_token"].(string)), url.Values{}, nil); st != 200 {
		t.Error("revoke", st)
	}
	if st, _, _ := c.do("GET", UserinfoEndpoint, nil, map[string]string{"Authorization": "Bearer " + r2["access_token"].(string)}); st != 401 {
		t.Error("access token survived its refresh token")
	}
	rf.Del("client_id")
	if st, _, b := c.do("POST", TokenEndpoint, rf, nil); st != 400 || b["error_description"] != "Token has been expired or revoked." {
		t.Error(st, b)
	}
	if st, _, b := c.do("POST", RevocationEndpoint, url.Values{"token": {"nope"}}, nil); st != 400 || b["error"] != "invalid_token" {
		t.Error(st, b)
	}
}

func jsonString(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestSignInAuthorizeVariants(t *testing.T) {
	s := NewSignIn(SignInOptions{})
	c := newSigninClient(t, s)
	base := url.Values{"client_id": {testClient}, "redirect_uri": {"https://app.example/cb#frag"}, "scope": {"openid email"}, "nonce": {"n"}}
	p := url.Values{}
	for k, v := range base {
		p[k] = v
	}
	p.Set("response_type", "token id_token")
	loc := c.authorize(p)
	frag, _ := url.ParseQuery(loc.Fragment)
	if loc.RawQuery != "" || frag.Get("access_token") == "" || frag.Get("id_token") == "" || frag.Get("token_type") != "Bearer" {
		t.Error(loc)
	}
	p.Set("response_type", "code")
	p.Set("response_mode", "fragment")
	if loc := c.authorize(p); !strings.Contains(loc.Fragment, "code=") {
		t.Error(loc)
	}
	p.Set("response_type", "magic")
	p.Del("response_mode")
	if loc := c.authorize(p); loc.Query().Get("error") != "unsupported_response_type" {
		t.Error(loc)
	}
	p.Set("response_type", "code")
	p.Set("response_mode", "form_post")
	if st, _, b := c.do("GET", AuthorizationEndpoint+"?"+p.Encode(), nil, nil); st != 200 || !strings.Contains(b["_raw"].(string), `name="code"`) {
		t.Error(st, b)
	}
	p.Del("client_id")
	if st, _, b := c.do("GET", AuthorizationEndpoint+"?"+p.Encode(), nil, nil); st != 400 || !strings.Contains(b["_raw"].(string), "Missing required parameter: client_id") {
		t.Error(st, b)
	}
	p.Set("client_id", testClient)
	p.Set("redirect_uri", "cb")
	if st, _, _ := c.do("GET", AuthorizationEndpoint+"?"+p.Encode(), nil, nil); st != 400 {
		t.Error(st)
	}
	// POST to the legacy endpoint, plain PKCE
	p.Set("redirect_uri", "http://localhost/cb")
	p.Del("response_mode")
	p.Set("code_challenge", "plainverifier")
	st, h, _ := c.do("POST", "https://accounts.google.com/o/oauth2/auth", p, nil)
	loc, _ = url.Parse(h.Get("Location"))
	if st != 302 {
		t.Fatal(st)
	}
	st, _, tok := c.do("POST", "https://www.googleapis.com/oauth2/v4/token", url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"redirect_uri": {"http://localhost/cb"}, "client_id": {testClient}, "code_verifier": {"plainverifier"}}, nil)
	if st != 200 || tok["refresh_token"] != nil {
		t.Error("online access has no refresh token:", st, tok)
	}
	// JSON request body
	req, _ := http.NewRequest("POST", TokenEndpoint, strings.NewReader(`{"grant_type":"authorization_code","code":"x","client_id":"c","redirect_uri":"r"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, _ := c.c.Do(req)
	if resp.StatusCode != 400 {
		t.Error(resp.StatusCode)
	}
	resp.Body.Close()
	for _, f := range []url.Values{
		{"grant_type": {"authorization_code"}, "code": {"x"}},
		{"grant_type": {"password"}},
		{},
	} {
		if st, _, b := c.do("POST", TokenEndpoint, f, nil); st != 400 {
			t.Error(f, st, b)
		}
	}
	if st, _, _ := c.do("GET", TokenEndpoint, nil, nil); st != 405 {
		t.Error(st)
	}
	req, _ = http.NewRequest("POST", TokenEndpoint, strings.NewReader("{"))
	req.Header.Set("Content-Type", "application/json")
	resp, _ = c.c.Do(req)
	if resp.StatusCode != 400 {
		t.Error(resp.StatusCode)
	}
	resp.Body.Close()
	if st, _, b := c.do("GET", "https://accounts.google.com/nope", nil, nil); st != 404 || !strings.Contains(jsonString(b), "NOT_FOUND") {
		t.Error(st, b)
	}
}

func TestSignInCerts(t *testing.T) {
	s := NewSignIn(SignInOptions{})
	c := newSigninClient(t, s)
	token := s.IDToken(DefaultUser, testClient, []string{"openid", "email"}, "", "")
	parts := strings.Split(token, ".")
	var header struct{ Kid string }
	hb, _ := base64.RawURLEncoding.DecodeString(parts[0])
	_ = json.Unmarshal(hb, &header)
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))

	st, h, jwks := c.do("GET", JWKSEndpoint, nil, nil)
	if st != 200 || !strings.Contains(h.Get("Cache-Control"), "max-age=") {
		t.Fatal(st, h)
	}
	keys := jwks["keys"].([]any)
	if len(keys) != 2 {
		t.Fatal(keys)
	}
	k := keys[0].(map[string]any)
	n, _ := base64.RawURLEncoding.DecodeString(k["n"].(string))
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: 65537}
	if k["kid"] != header.Kid || k["e"] != "AQAB" || rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) != nil {
		t.Error("JWK does not verify the ID token")
	}
	_, _, certs := c.do("GET", PEMCertsEndpoint, nil, nil)
	block, _ := pem.Decode([]byte(certs[header.Kid].(string)))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if rsa.VerifyPKCS1v15(cert.PublicKey.(*rsa.PublicKey), crypto.SHA256, sum[:], sig) != nil {
		t.Error("certificate does not verify the ID token")
	}
	access := s.AccessToken(DefaultUser, testClient, []string{"profile"})
	if st, _, b := c.do("GET", TokenInfoEndpoint+"?access_token="+access, nil, nil); st != 200 || b["email"] != nil || b["access_type"] != "online" {
		t.Error(st, b)
	}
	if st, _, b := c.do("GET", "https://accounts.google.com/.well-known/openid-configuration", nil, nil); st != 200 || b["jwks_uri"] != JWKSEndpoint {
		t.Error(st, b)
	}
}

func signAssertion(t *testing.T, key *rsa.PrivateKey, alg string, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]any{"alg": alg, "typ": "JWT"})
	p, _ := json.Marshal(claims)
	signed := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(p)
	sum := sha256.Sum256([]byte(signed))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestSignInServiceAccounts(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	const sa = "sa@p.iam.gserviceaccount.com"
	now := time.Unix(1_800_000_000, 0)
	s := NewSignIn(SignInOptions{ServiceAccounts: map[string]*rsa.PublicKey{sa: &key.PublicKey}, Now: func() time.Time { return now }})
	c := newSigninClient(t, s)
	iat := float64(now.Unix())
	claims := func(extra map[string]any) map[string]any {
		m := map[string]any{"iss": sa, "aud": TokenEndpoint, "iat": iat, "exp": iat + 3600, "scope": "https://www.googleapis.com/auth/cloud-platform"}
		for k, v := range extra {
			if v == nil {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	grant := func(assertion string) (int, map[string]any) {
		st, _, b := c.do("POST", TokenEndpoint, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {assertion}}, nil)
		return st, b
	}
	st, b := grant(signAssertion(t, key, "RS256", claims(nil)))
	if st != 200 || b["token_type"] != "Bearer" || b["expires_in"] != 3599.0 {
		t.Fatal(st, b)
	}
	if st, _, info := c.do("GET", TokenInfoEndpoint+"?access_token="+b["access_token"].(string), nil, nil); st != 200 || info["email"] != sa {
		t.Error(st, info)
	}
	cases := []struct {
		assertion, err string
	}{
		{signAssertion(t, other, "RS256", claims(nil)), "Invalid JWT Signature."},
		{signAssertion(t, key, "HS256", claims(nil)), "Invalid JWT Signature."},
		{"not-a-jwt", "Invalid JWT Signature."},
		{signAssertion(t, key, "RS256", claims(map[string]any{"aud": "https://example.com"})), "Invalid JWT: Failed audience check. The right audience is " + TokenEndpoint},
		{signAssertion(t, key, "RS256", claims(map[string]any{"exp": iat + 7200})), "Invalid JWT: Token must be a short-lived token (60 minutes) and in a reasonable timeframe. Check your iat and exp values in the JWT claim."},
		{signAssertion(t, key, "RS256", claims(map[string]any{"scope": nil})), "Invalid OAuth scope or ID token audience provided."},
		{signAssertion(t, other, "RS256", claims(map[string]any{"iss": nil})), "Invalid email or User ID"},
	}
	for _, c := range cases {
		if st, b := grant(c.assertion); st != 400 || b["error_description"] != c.err {
			t.Errorf("%d %v, want %q", st, b, c.err)
		}
	}
	// target_audience: an ID token
	st, b = grant(signAssertion(t, key, "RS256", claims(map[string]any{"scope": nil, "target_audience": "https://svc.example"})))
	if st != 200 || len(b) != 1 {
		t.Fatal(st, b)
	}
	if cl := claimsOf(t, s, b["id_token"].(string)); cl["aud"] != "https://svc.example" || cl["email"] != sa || cl["iss"] != Issuer {
		t.Error(cl)
	}
	// impersonation with sub; an unknown account is accepted unchecked
	st, b = grant(signAssertion(t, other, "RS256", claims(map[string]any{"iss": "x@y.iam.gserviceaccount.com", "sub": "boss@example.com"})))
	if st != 200 {
		t.Fatal(st, b)
	}
	if _, _, info := c.do("GET", TokenInfoEndpoint+"?access_token="+b["access_token"].(string), nil, nil); info["email"] != "boss@example.com" {
		t.Error(info)
	}
}

func TestSignInDeviceFlow(t *testing.T) {
	s := NewSignIn(SignInOptions{})
	c := newSigninClient(t, s)
	if st, _, b := c.do("POST", DeviceEndpoint, url.Values{"scope": {"email"}}, nil); st != 400 || b["error"] != "invalid_client" {
		t.Error(st, b)
	}
	if st, _, b := c.do("POST", DeviceEndpoint, url.Values{"client_id": {testClient}}, nil); st != 400 || b["error"] != "invalid_scope" {
		t.Error(st, b)
	}
	st, _, d := c.do("POST", DeviceEndpoint, url.Values{"client_id": {testClient}, "scope": {"openid email"}}, nil)
	if st != 200 || d["verification_url"] != "https://www.google.com/device" || len(d["user_code"].(string)) != 11 || d["interval"] != 5.0 {
		t.Fatal(st, d)
	}
	f := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}, "device_code": {d["device_code"].(string)}, "client_id": {testClient}}
	if st, _, b := c.do("POST", TokenEndpoint, f, nil); st != 200 || b["refresh_token"] == nil || b["id_token"] == nil {
		t.Error(st, b)
	}
	if st, _, _ := c.do("POST", TokenEndpoint, f, nil); st != 400 {
		t.Error("device code reused:", st)
	}
	h := httptest.NewRecorder()
	s.ServeHTTP(h, httptest.NewRequest("GET", "/oauth2/v1/certs", nil))
	if h.Code != 200 {
		t.Error(h.Code)
	}
	if serviceAccountID("a") == serviceAccountID("b") || len(serviceAccountID("a")) != 21 {
		t.Error(serviceAccountID("a"))
	}
	if claimString([]any{1.0}) != "[1]" || claimString(true) != "true" {
		t.Error("claimString")
	}
}
