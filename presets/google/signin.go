package google

// Google sign-in: Google's OAuth 2.0 and OpenID Connect endpoints, as Google documents
// them (developers.google.com/identity: OpenID Connect, OAuth 2.0 for web server
// applications, service accounts, ID token verification) and as Google's
// openid-configuration lists them. There is no official mock to port; the check is
// Google's own client library (google-auth-library) running its flows against it.

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mock"
	gapi "mock/google"
	"mock/internal/jsonv"
)

// Google's addresses for sign-in.
const (
	Issuer                = "https://accounts.google.com"
	AuthorizationEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
	DeviceEndpoint        = "https://oauth2.googleapis.com/device/code"
	TokenEndpoint         = "https://oauth2.googleapis.com/token"
	UserinfoEndpoint      = "https://openidconnect.googleapis.com/v1/userinfo"
	RevocationEndpoint    = "https://oauth2.googleapis.com/revoke"
	JWKSEndpoint          = "https://www.googleapis.com/oauth2/v3/certs"
	PEMCertsEndpoint      = "https://www.googleapis.com/oauth2/v1/certs"
	TokenInfoEndpoint     = "https://oauth2.googleapis.com/tokeninfo"
)

// User is a Google account that signs in.
type User struct {
	// Sub is the account's unique ID (a decimal number, as Google's).
	Sub           string
	Email         string
	EmailVerified bool
	Name          string
	GivenName     string
	FamilyName    string
	Picture       string
	Locale        string
	// HostedDomain is the Google Workspace domain ("hd"); empty for consumer accounts.
	HostedDomain string
}

// DefaultUser signs in when SignInOptions.Users is empty.
var DefaultUser = User{
	Sub: "110248495921238986420", Email: "test.user@gmail.com", EmailVerified: true,
	Name: "Test User", GivenName: "Test", FamilyName: "User",
	Picture: "https://lh3.googleusercontent.com/a/default-user=s96-c",
}

// SignInOptions configure SignIn.
type SignInOptions struct {
	// Users can sign in; the authorization endpoint picks one by login_hint (email or
	// sub), otherwise the first. Default: DefaultUser.
	Users []User
	// BaseURL, if set, replaces Google's hosts in the endpoints of the openid-
	// configuration ("http://localhost:4010"): every endpoint is served by one handler.
	// Tokens keep Google's issuer.
	BaseURL string
	// ServiceAccounts are the public keys of service accounts by email: their JWT
	// assertions are checked against them. Assertions of other accounts are accepted
	// unchecked.
	ServiceAccounts map[string]*rsa.PublicKey
	// Now is the clock (default time.Now).
	Now func() time.Time
}

type signingKey struct {
	kid     string
	priv    *rsa.PrivateKey
	certPEM string
}

// signingKeys are made once per process: Google publishes two keys; the first signs.
var signingKeys = sync.OnceValue(func() []*signingKey {
	var out []*signingKey
	for i := 0; i < 2; i++ {
		priv, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		der, _ := x509.MarshalPKIXPublicKey(&priv.PublicKey)
		sum := sha1.Sum(der)
		kid := hex.EncodeToString(sum[:])
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(int64(i + 1)),
			Subject:      pkix.Name{CommonName: "accounts.google.com"},
			NotBefore:    time.Now().Add(-24 * time.Hour),
			NotAfter:     time.Now().Add(14 * 24 * time.Hour),
			KeyUsage:     x509.KeyUsageDigitalSignature,
		}
		cert, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
		if err != nil {
			panic(err)
		}
		out = append(out, &signingKey{kid: kid, priv: priv,
			certPEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}))})
	}
	return out
})

// SignIn is Google's sign-in: the authorization, token, device, userinfo, tokeninfo,
// revocation and certificate endpoints. It is an http.Handler (routing by path: the
// paths of Google's hosts do not collide) and gives Handlers for Google's hosts.
//
// Consent is given at once: the authorization endpoint redirects back with a code
// without a page. Client IDs and secrets are not checked, but a code, a refresh token or
// a device code only works for the client it was issued to.
type SignIn struct {
	opts  SignInOptions
	keys  []*signingKey
	mu    sync.Mutex
	codes map[string]*grant // authorization codes and device codes
	// tokens are the access and refresh tokens.
	tokens map[string]*grant
}

type grant struct {
	kind                  string // "code", "device", "access", "refresh"
	clientID, redirectURI string
	scopes                []string
	user                  User
	nonce                 string
	challenge, method     string
	offline, used         bool
	expires               time.Time
	refresh               string // the refresh token an access token came from
	serviceAccount        string
}

// NewSignIn returns Google's sign-in.
func NewSignIn(opts SignInOptions) *SignIn {
	if len(opts.Users) == 0 {
		opts.Users = []User{DefaultUser}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	opts.BaseURL = strings.TrimSuffix(opts.BaseURL, "/")
	return &SignIn{opts: opts, keys: signingKeys(), codes: map[string]*grant{}, tokens: map[string]*grant{}}
}

func (s *SignIn) endpoint(google string) string {
	if s.opts.BaseURL == "" {
		return google
	}
	u, _ := url.Parse(google)
	return s.opts.BaseURL + u.Path
}

// OpenIDConfiguration is accounts.google.com/.well-known/openid-configuration.
func (s *SignIn) OpenIDConfiguration() *jsonv.Object {
	strs := func(v ...string) []any {
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = x
		}
		return out
	}
	return jsonv.FromPairs(
		jsonv.Pair{Key: "issuer", Value: Issuer},
		jsonv.Pair{Key: "authorization_endpoint", Value: s.endpoint(AuthorizationEndpoint)},
		jsonv.Pair{Key: "device_authorization_endpoint", Value: s.endpoint(DeviceEndpoint)},
		jsonv.Pair{Key: "token_endpoint", Value: s.endpoint(TokenEndpoint)},
		jsonv.Pair{Key: "userinfo_endpoint", Value: s.endpoint(UserinfoEndpoint)},
		jsonv.Pair{Key: "revocation_endpoint", Value: s.endpoint(RevocationEndpoint)},
		jsonv.Pair{Key: "jwks_uri", Value: s.endpoint(JWKSEndpoint)},
		jsonv.Pair{Key: "response_types_supported", Value: strs("code", "token", "id_token", "code token", "code id_token", "token id_token", "code token id_token", "none")},
		jsonv.Pair{Key: "response_modes_supported", Value: strs("query", "fragment", "form_post")},
		jsonv.Pair{Key: "subject_types_supported", Value: strs("public")},
		jsonv.Pair{Key: "id_token_signing_alg_values_supported", Value: strs("RS256")},
		jsonv.Pair{Key: "scopes_supported", Value: strs("openid", "email", "profile")},
		jsonv.Pair{Key: "token_endpoint_auth_methods_supported", Value: strs("client_secret_post", "client_secret_basic")},
		jsonv.Pair{Key: "claims_supported", Value: strs("aud", "email", "email_verified", "exp", "family_name", "given_name", "iat", "iss", "name", "picture", "sub")},
		jsonv.Pair{Key: "code_challenge_methods_supported", Value: strs("plain", "S256")},
		jsonv.Pair{Key: "grant_types_supported", Value: strs("authorization_code", "refresh_token", "urn:ietf:params:oauth:grant-type:device_code", "urn:ietf:params:oauth:grant-type:jwt-bearer")},
		jsonv.Pair{Key: "authorization_response_iss_parameter_supported", Value: true},
	)
}

// Handlers answer requests to Google's sign-in hosts: accounts.google.com,
// oauth2.googleapis.com, openidconnect.googleapis.com and www.googleapis.com/oauth2/.
func (s *SignIn) Handlers() []mock.Handler {
	var out []mock.Handler
	for _, base := range []string{"https://accounts.google.com", "https://oauth2.googleapis.com", "https://openidconnect.googleapis.com", "https://www.googleapis.com/oauth2"} {
		out = append(out, mock.All(base+"/*", func(c *mock.Context) *mock.Response {
			return serveToResponse(s, c.Request)
		}))
	}
	return out
}

// serveToResponse runs a handler for a mock resolver.
func serveToResponse(h http.Handler, r *http.Request) *mock.Response {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return mock.NewResponse(rec.Body.Bytes(), mock.Init{Status: rec.Code, Header: rec.Header()})
}

func (s *SignIn) now() time.Time { return s.opts.Now() }

// ServeHTTP answers a sign-in request.
func (s *SignIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		s.writeJSON(w, http.StatusOK, s.OpenIDConfiguration())
	case "/o/oauth2/v2/auth", "/o/oauth2/auth":
		s.authorize(w, r)
	case "/token", "/o/oauth2/token", "/oauth2/v4/token":
		s.token(w, r)
	case "/device/code", "/o/oauth2/device/code":
		s.deviceCode(w, r)
	case "/tokeninfo", "/oauth2/v3/tokeninfo":
		s.tokenInfo(w, r)
	case "/revoke", "/o/oauth2/revoke":
		s.revoke(w, r)
	case "/v1/userinfo", "/oauth2/v3/userinfo":
		s.userinfo(w, r)
	case "/oauth2/v2/userinfo", "/oauth2/v1/userinfo":
		s.userinfoV2(w, r)
	case "/oauth2/v3/certs":
		s.certs(w, true)
	case "/oauth2/v1/certs":
		s.certs(w, false)
	default:
		s.writeJSON(w, http.StatusNotFound, gapi.Errorf(gapi.NotFound, "The requested URL %s was not found on this server.", r.URL.Path).Body())
	}
}

// writeJSON writes JSON as Google's OAuth endpoints do: indented with two spaces.
func (s *SignIn) writeJSON(w http.ResponseWriter, status int, v any) {
	text, _ := jsonv.StringifyIndent(v, "  ")
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-cache, no-store, max-age=0, must-revalidate")
	h.Set("Pragma", "no-cache")
	h.Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

func (s *SignIn) oauthError(w http.ResponseWriter, status int, code, description string) {
	s.writeJSON(w, status, jsonv.FromPairs(
		jsonv.Pair{Key: "error", Value: code},
		jsonv.Pair{Key: "error_description", Value: description},
	))
}

func randomToken(prefix string, n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return prefix + base64.RawURLEncoding.EncodeToString(b)
}

func (s *SignIn) user(hint string) User {
	for _, u := range s.opts.Users {
		if hint != "" && (strings.EqualFold(u.Email, hint) || u.Sub == hint) {
			return u
		}
	}
	return s.opts.Users[0]
}

// grantedScopes are the scopes as Google reports them: "email" and "profile" become the
// userinfo scopes.
func grantedScopes(scope string) []string {
	var out []string
	seen := map[string]bool{}
	for _, sc := range strings.Fields(scope) {
		switch sc {
		case "email":
			sc = "https://www.googleapis.com/auth/userinfo.email"
		case "profile":
			sc = "https://www.googleapis.com/auth/userinfo.profile"
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	return out
}

func hasScope(scopes []string, sc string) bool {
	for _, x := range scopes {
		if x == sc {
			return true
		}
	}
	return false
}

const (
	scopeEmail   = "https://www.googleapis.com/auth/userinfo.email"
	scopeProfile = "https://www.googleapis.com/auth/userinfo.profile"
)

// authorize is the authorization endpoint: it signs the user in and consents at once.
func (s *SignIn) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		q = r.Form
	}
	for _, p := range []string{"client_id", "redirect_uri", "response_type", "scope"} {
		if q.Get(p) == "" {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, "<!DOCTYPE html><html lang=en><meta charset=utf-8><title>Error 400 (invalid_request)</title><p><b>Access blocked: Authorization Error</b></p><p>Missing required parameter: %s</p><p>Error 400: invalid_request</p></html>\n", p)
			return
		}
	}
	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || !redirect.IsAbs() {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "<!DOCTYPE html><html lang=en><meta charset=utf-8><title>Error 400 (invalid_request)</title><p>Invalid parameter value for redirect_uri: Missing scheme</p><p>Error 400: invalid_request</p></html>\n")
		return
	}
	types := map[string]bool{}
	for _, t := range strings.Fields(q.Get("response_type")) {
		types[t] = true
	}
	params := url.Values{}
	if st := q.Get("state"); st != "" {
		params.Set("state", st)
	}
	valid := len(types) > 0
	for t := range types {
		if t != "code" && t != "token" && t != "id_token" && t != "none" {
			valid = false
		}
	}
	mode := q.Get("response_mode")
	fragment := mode == "fragment" || (mode == "" && (types["token"] || types["id_token"]))
	if !valid {
		params.Set("error", "unsupported_response_type")
		s.redirect(w, redirect, params, fragment)
		return
	}
	scopes := grantedScopes(q.Get("scope"))
	user := s.user(q.Get("login_hint"))
	g := &grant{clientID: q.Get("client_id"), redirectURI: q.Get("redirect_uri"), scopes: scopes, user: user,
		nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), method: q.Get("code_challenge_method"),
		offline: q.Get("access_type") == "offline"}
	if g.challenge != "" && g.method == "" {
		g.method = "plain"
	}
	params.Set("iss", Issuer)
	if types["code"] {
		code := randomToken("4/0", 48)
		cg := *g
		cg.kind, cg.expires = "code", s.now().Add(10*time.Minute)
		s.mu.Lock()
		s.codes[code] = &cg
		s.mu.Unlock()
		params.Set("code", code)
	}
	var access string
	if types["token"] {
		access = s.issueAccess(g, "")
		params.Set("access_token", access)
		params.Set("token_type", "Bearer")
		params.Set("expires_in", "3599")
	}
	if types["id_token"] && hasScope(scopes, "openid") {
		params.Set("id_token", s.idToken(g.user, g.clientID, g.scopes, g.nonce, access))
	}
	params.Set("scope", strings.Join(scopes, " "))
	params.Set("authuser", "0")
	params.Set("prompt", "consent")
	if mode == "form_post" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var b strings.Builder
		fmt.Fprintf(&b, "<!DOCTYPE html><html><body onload=\"document.forms[0].submit()\"><form method=post action=%q>", redirect.String())
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "<input type=hidden name=%q value=%q>", k, params.Get(k))
		}
		b.WriteString("</form></body></html>\n")
		_, _ = io.WriteString(w, b.String())
		return
	}
	s.redirect(w, redirect, params, fragment)
}

func (s *SignIn) redirect(w http.ResponseWriter, u *url.URL, params url.Values, fragment bool) {
	if fragment {
		u.Fragment = ""
		u.RawFragment = ""
		w.Header().Set("Location", u.String()+"#"+params.Encode())
	} else {
		q := u.Query()
		for k, v := range params {
			q[k] = v
		}
		u.RawQuery = q.Encode()
		w.Header().Set("Location", u.String())
	}
	w.WriteHeader(http.StatusFound)
}

// issueAccess makes an access token for a grant.
func (s *SignIn) issueAccess(g *grant, refresh string) string {
	token := randomToken("ya29.a0", 96)
	ag := *g
	ag.kind, ag.refresh, ag.expires = "access", refresh, s.now().Add(time.Hour)
	s.mu.Lock()
	s.tokens[token] = &ag
	s.mu.Unlock()
	return token
}

// readForm reads a token request: form or JSON, with client credentials in the body or
// a Basic Authorization header.
func readForm(r *http.Request) (url.Values, error) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "application/json") {
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			return nil, err
		}
		for k, v := range m {
			form.Set(k, fmt.Sprint(v))
		}
	} else if form, err = url.ParseQuery(string(body)); err != nil {
		return nil, err
	}
	for k, v := range r.URL.Query() {
		if _, ok := form[k]; !ok {
			form[k] = v
		}
	}
	if id, secret, ok := r.BasicAuth(); ok {
		if form.Get("client_id") == "" {
			id, _ = url.QueryUnescape(id)
			form.Set("client_id", id)
		}
		if form.Get("client_secret") == "" {
			secret, _ = url.QueryUnescape(secret)
			form.Set("client_secret", secret)
		}
	}
	return form, nil
}

// token is the token endpoint.
func (s *SignIn) token(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.oauthError(w, http.StatusMethodNotAllowed, "invalid_request", "Method not allowed.")
		return
	}
	form, err := readForm(r)
	if err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "Invalid request body.")
		return
	}
	switch gt := form.Get("grant_type"); gt {
	case "authorization_code":
		s.codeGrant(w, form)
	case "refresh_token":
		s.refreshGrant(w, form)
	case "urn:ietf:params:oauth:grant-type:jwt-bearer":
		s.jwtGrant(w, form)
	case "urn:ietf:params:oauth:grant-type:device_code", "http://oauth.net/grant_type/device/1.0":
		s.deviceGrant(w, form)
	case "":
		s.oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Invalid grant_type: ")
	default:
		s.oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "Invalid grant_type: "+gt)
	}
}

func (s *SignIn) takeCode(code, kind string) *grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.codes[code]
	if g == nil || g.kind != kind || g.used || s.now().After(g.expires) {
		return nil
	}
	if kind == "code" {
		g.used = true
	}
	return g
}

func (s *SignIn) codeGrant(w http.ResponseWriter, form url.Values) {
	if form.Get("client_id") == "" {
		s.oauthError(w, http.StatusBadRequest, "invalid_request", "Could not determine client ID from request.")
		return
	}
	s.mu.Lock()
	g := s.codes[form.Get("code")]
	s.mu.Unlock()
	if g == nil || g.kind != "code" || g.used || s.now().After(g.expires) || g.clientID != form.Get("client_id") {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Bad Request")
		return
	}
	if form.Get("redirect_uri") != g.redirectURI {
		s.oauthError(w, http.StatusBadRequest, "redirect_uri_mismatch", "Bad Request")
		return
	}
	if g.challenge != "" {
		v := form.Get("code_verifier")
		if v == "" {
			s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Missing code verifier.")
			return
		}
		want := v
		if strings.EqualFold(g.method, "S256") {
			sum := sha256.Sum256([]byte(v))
			want = base64.RawURLEncoding.EncodeToString(sum[:])
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(g.challenge)) != 1 {
			s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid code verifier.")
			return
		}
	}
	if s.takeCode(form.Get("code"), "code") == nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Bad Request")
		return
	}
	s.writeTokens(w, g, true)
}

// writeTokens answers with an access token (and a refresh token if the grant is offline
// and newRefresh, and an ID token for openid).
func (s *SignIn) writeTokens(w http.ResponseWriter, g *grant, newRefresh bool) {
	refresh := g.refresh
	if newRefresh && g.offline {
		refresh = randomToken("1//0", 72)
		rg := *g
		rg.kind, rg.expires = "refresh", time.Time{}
		s.mu.Lock()
		s.tokens[refresh] = &rg
		s.mu.Unlock()
	}
	access := s.issueAccess(g, refresh)
	out := jsonv.FromPairs(
		jsonv.Pair{Key: "access_token", Value: access},
		jsonv.Pair{Key: "expires_in", Value: float64(3599)},
	)
	if hasScope(g.scopes, "openid") {
		out.Set("id_token", s.idToken(g.user, g.clientID, g.scopes, g.nonce, access))
	}
	out.Set("scope", strings.Join(g.scopes, " "))
	out.Set("token_type", "Bearer")
	if newRefresh && refresh != "" {
		out.Set("refresh_token", refresh)
	}
	s.writeJSON(w, http.StatusOK, out)
}

func (s *SignIn) refreshGrant(w http.ResponseWriter, form url.Values) {
	s.mu.Lock()
	g := s.tokens[form.Get("refresh_token")]
	s.mu.Unlock()
	if g == nil || g.kind != "refresh" {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Token has been expired or revoked.")
		return
	}
	if id := form.Get("client_id"); id != "" && id != g.clientID {
		s.oauthError(w, http.StatusUnauthorized, "unauthorized_client", "Unauthorized")
		return
	}
	ng := *g
	ng.refresh = form.Get("refresh_token")
	ng.nonce = ""
	s.writeTokens(w, &ng, false)
}

// jwtGrant is the service account flow: a JWT assertion for an access token, or for an
// ID token when it has target_audience instead of scope.
func (s *SignIn) jwtGrant(w http.ResponseWriter, form url.Values) {
	header, claims, signed, sig, err := parseJWT(form.Get("assertion"))
	if err != nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid JWT Signature.")
		return
	}
	if jsonv.ToString(header["alg"]) != "RS256" {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid JWT Signature.")
		return
	}
	email, _ := claims["iss"].(string)
	if pub, ok := s.opts.ServiceAccounts[email]; ok {
		sum := sha256.Sum256([]byte(signed))
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) != nil {
			s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid JWT Signature.")
			return
		}
	}
	if email == "" {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid email or User ID")
		return
	}
	aud, _ := claims["aud"].(string)
	switch aud {
	case TokenEndpoint, "https://www.googleapis.com/oauth2/v4/token", "https://accounts.google.com/o/oauth2/token", s.endpoint(TokenEndpoint):
	default:
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid JWT: Failed audience check. The right audience is "+TokenEndpoint)
		return
	}
	iat, _ := claims["iat"].(float64)
	exp, _ := claims["exp"].(float64)
	now := float64(s.now().Unix())
	if exp < iat || exp-iat > 3600 || exp < now-300 || iat > now+300 {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Invalid JWT: Token must be a short-lived token (60 minutes) and in a reasonable timeframe. Check your iat and exp values in the JWT claim.")
		return
	}
	user := User{Sub: serviceAccountID(email), Email: email, EmailVerified: true}
	if sub, _ := claims["sub"].(string); sub != "" {
		user = s.user(sub)
		user.Email = sub
	}
	if aud, _ := claims["target_audience"].(string); aud != "" {
		s.writeJSON(w, http.StatusOK, jsonv.FromPairs(jsonv.Pair{Key: "id_token", Value: s.signJWT(jsonv.FromPairs(
			jsonv.Pair{Key: "aud", Value: aud},
			jsonv.Pair{Key: "azp", Value: user.Sub},
			jsonv.Pair{Key: "email", Value: user.Email},
			jsonv.Pair{Key: "email_verified", Value: true},
			jsonv.Pair{Key: "exp", Value: float64(s.now().Add(time.Hour).Unix())},
			jsonv.Pair{Key: "iat", Value: float64(s.now().Unix())},
			jsonv.Pair{Key: "iss", Value: Issuer},
			jsonv.Pair{Key: "sub", Value: user.Sub},
		))}))
		return
	}
	scope, _ := claims["scope"].(string)
	if strings.TrimSpace(scope) == "" {
		s.oauthError(w, http.StatusBadRequest, "invalid_scope", "Invalid OAuth scope or ID token audience provided.")
		return
	}
	g := &grant{clientID: user.Sub, scopes: strings.Fields(scope), user: user, serviceAccount: email}
	access := s.issueAccess(g, "")
	s.writeJSON(w, http.StatusOK, jsonv.FromPairs(
		jsonv.Pair{Key: "access_token", Value: access},
		jsonv.Pair{Key: "expires_in", Value: float64(3599)},
		jsonv.Pair{Key: "token_type", Value: "Bearer"},
	))
}

// serviceAccountID is a stable numeric ID for a service account email.
func serviceAccountID(email string) string {
	sum := sha256.Sum256([]byte(email))
	n := new(big.Int).SetBytes(sum[:9])
	return "1" + fmt.Sprintf("%020s", n.String())[:20]
}

func (s *SignIn) deviceCode(w http.ResponseWriter, r *http.Request) {
	form, err := readForm(r)
	if err != nil || form.Get("client_id") == "" {
		s.oauthError(w, http.StatusBadRequest, "invalid_client", "The OAuth client was not found.")
		return
	}
	if form.Get("scope") == "" {
		s.oauthError(w, http.StatusBadRequest, "invalid_scope", "Missing required parameter: scope")
		return
	}
	code := randomToken("AH-1Ng", 48)
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	letters := "BCDFGHJKLMNPQRSTVWXZ"
	var uc strings.Builder
	for i, x := range b {
		if i > 0 && i%3 == 0 {
			uc.WriteByte('-')
		}
		uc.WriteByte(letters[int(x)%len(letters)])
	}
	s.mu.Lock()
	s.codes[code] = &grant{kind: "device", clientID: form.Get("client_id"), scopes: grantedScopes(form.Get("scope")),
		user: s.opts.Users[0], offline: true, expires: s.now().Add(30 * time.Minute)}
	s.mu.Unlock()
	s.writeJSON(w, http.StatusOK, jsonv.FromPairs(
		jsonv.Pair{Key: "device_code", Value: code},
		jsonv.Pair{Key: "user_code", Value: uc.String()},
		jsonv.Pair{Key: "expires_in", Value: float64(1800)},
		jsonv.Pair{Key: "interval", Value: float64(5)},
		jsonv.Pair{Key: "verification_url", Value: "https://www.google.com/device"},
	))
}

func (s *SignIn) deviceGrant(w http.ResponseWriter, form url.Values) {
	s.mu.Lock()
	g := s.codes[form.Get("device_code")]
	if g != nil && g.kind == "device" && !g.used && !s.now().After(g.expires) && g.clientID == form.Get("client_id") {
		g.used = true
	} else {
		g = nil
	}
	s.mu.Unlock()
	if g == nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_grant", "Bad Request")
		return
	}
	s.writeTokens(w, g, true)
}

// accessGrant is the grant of a valid access token.
func (s *SignIn) accessGrant(token string) *grant {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.tokens[token]
	if g == nil || g.kind != "access" || s.now().After(g.expires) {
		return nil
	}
	return g
}

func bearer(r *http.Request) string {
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		return strings.TrimSpace(a[7:])
	}
	return r.URL.Query().Get("access_token")
}

func (s *SignIn) tokenInfo(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method == http.MethodPost {
		if form, err := readForm(r); err == nil {
			q = form
		}
	}
	invalid := func() { s.oauthError(w, http.StatusBadRequest, "invalid_token", "Invalid Value") }
	if t := q.Get("id_token"); t != "" {
		header, claims, err := s.verify(t)
		if err != nil {
			invalid()
			return
		}
		out := jsonv.NewObject()
		keys := make([]string, 0, len(claims))
		for k := range claims {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			out.Set(k, claimString(claims[k]))
		}
		for _, k := range []string{"alg", "kid", "typ"} {
			out.Set(k, jsonv.ToString(header[k]))
		}
		s.writeJSON(w, http.StatusOK, out)
		return
	}
	token := q.Get("access_token")
	if token == "" {
		token = bearer(r)
	}
	g := s.accessGrant(token)
	if g == nil {
		invalid()
		return
	}
	out := jsonv.FromPairs(
		jsonv.Pair{Key: "azp", Value: g.clientID},
		jsonv.Pair{Key: "aud", Value: g.clientID},
		jsonv.Pair{Key: "sub", Value: g.user.Sub},
		jsonv.Pair{Key: "scope", Value: strings.Join(g.scopes, " ")},
		jsonv.Pair{Key: "exp", Value: strconv.FormatInt(g.expires.Unix(), 10)},
		jsonv.Pair{Key: "expires_in", Value: strconv.Itoa(int(g.expires.Sub(s.now()).Seconds()))},
	)
	if hasScope(g.scopes, scopeEmail) || g.serviceAccount != "" {
		out.Set("email", g.user.Email)
		out.Set("email_verified", strconv.FormatBool(g.user.EmailVerified))
	}
	access := "online"
	if g.offline {
		access = "offline"
	}
	out.Set("access_type", access)
	s.writeJSON(w, http.StatusOK, out)
}

func claimString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (s *SignIn) revoke(w http.ResponseWriter, r *http.Request) {
	form, _ := readForm(r)
	token := form.Get("token")
	s.mu.Lock()
	g := s.tokens[token]
	if g != nil {
		delete(s.tokens, token)
		if g.kind == "refresh" {
			for t, x := range s.tokens {
				if x.refresh == token {
					delete(s.tokens, t)
				}
			}
		}
	}
	s.mu.Unlock()
	if g == nil {
		s.oauthError(w, http.StatusBadRequest, "invalid_token", "Token expired or revoked")
		return
	}
	s.writeJSON(w, http.StatusOK, jsonv.NewObject())
}

// userinfo is the OpenID Connect userinfo endpoint.
func (s *SignIn) userinfo(w http.ResponseWriter, r *http.Request) {
	g := s.accessGrant(bearer(r))
	if g == nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://accounts.google.com/", error="invalid_token"`)
		s.oauthError(w, http.StatusUnauthorized, "invalid_request", "Invalid Credentials")
		return
	}
	u := g.user
	out := jsonv.FromPairs(jsonv.Pair{Key: "sub", Value: u.Sub})
	if hasScope(g.scopes, scopeProfile) {
		profileClaims(out, u)
	}
	if hasScope(g.scopes, scopeEmail) {
		out.Set("email", u.Email)
		out.Set("email_verified", u.EmailVerified)
	}
	if u.HostedDomain != "" {
		out.Set("hd", u.HostedDomain)
	}
	s.writeJSON(w, http.StatusOK, out)
}

func profileClaims(o *jsonv.Object, u User) {
	for _, kv := range [][2]string{{"name", u.Name}, {"given_name", u.GivenName}, {"family_name", u.FamilyName}, {"picture", u.Picture}, {"locale", u.Locale}} {
		if kv[1] != "" {
			o.Set(kv[0], kv[1])
		}
	}
}

// userinfoV2 is www.googleapis.com/oauth2/v2/userinfo (the Userinfo of the oauth2 v2
// Discovery document); its errors are those of Google's API front end.
func (s *SignIn) userinfoV2(w http.ResponseWriter, r *http.Request) {
	token := bearer(r)
	g := s.accessGrant(token)
	if g == nil {
		msg := missingCredential
		if token != "" {
			msg = "Request had invalid authentication credentials. Expected OAuth 2 access token, login cookie or other valid authentication credential. See https://developers.google.com/identity/sign-in/web/devconsole-project."
		}
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://accounts.google.com/"`)
		s.writeJSON(w, http.StatusUnauthorized, gapi.Errorf(gapi.Unauthenticated, "%s", msg).Body())
		return
	}
	u := g.user
	out := jsonv.FromPairs(jsonv.Pair{Key: "id", Value: u.Sub})
	if hasScope(g.scopes, scopeEmail) {
		out.Set("email", u.Email)
		out.Set("verified_email", u.EmailVerified)
	}
	if hasScope(g.scopes, scopeProfile) {
		profileClaims(out, u)
	}
	if u.HostedDomain != "" {
		out.Set("hd", u.HostedDomain)
	}
	s.writeJSON(w, http.StatusOK, out)
}

// certs answers the signing keys: a JWK set (v3) or certificates by key ID (v1).
func (s *SignIn) certs(w http.ResponseWriter, jwk bool) {
	var out *jsonv.Object
	if jwk {
		var keys []any
		for _, k := range s.keys {
			pub := k.priv.PublicKey
			keys = append(keys, jsonv.FromPairs(
				jsonv.Pair{Key: "use", Value: "sig"},
				jsonv.Pair{Key: "e", Value: base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes())},
				jsonv.Pair{Key: "alg", Value: "RS256"},
				jsonv.Pair{Key: "n", Value: base64.RawURLEncoding.EncodeToString(pub.N.Bytes())},
				jsonv.Pair{Key: "kty", Value: "RSA"},
				jsonv.Pair{Key: "kid", Value: k.kid},
			))
		}
		out = jsonv.FromPairs(jsonv.Pair{Key: "keys", Value: keys})
	} else {
		out = jsonv.NewObject()
		for _, k := range s.keys {
			out.Set(k.kid, k.certPEM)
		}
	}
	text, _ := jsonv.StringifyIndent(out, "  ")
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=UTF-8")
	h.Set("Cache-Control", "public, max-age=21600, must-revalidate, no-transform")
	h.Set("Expires", s.now().Add(6*time.Hour).UTC().Format(http.TimeFormat))
	h.Set("Content-Length", strconv.Itoa(len(text)+1))
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, text+"\n")
}

// IDToken signs a Google ID token for user and client (nonce and access token
// optional), with the claims the scopes grant.
func (s *SignIn) IDToken(user User, clientID string, scopes []string, nonce, accessToken string) string {
	return s.idToken(user, clientID, grantedScopes(strings.Join(scopes, " ")), nonce, accessToken)
}

func (s *SignIn) idToken(u User, clientID string, scopes []string, nonce, access string) string {
	now := s.now()
	c := jsonv.FromPairs(
		jsonv.Pair{Key: "iss", Value: Issuer},
		jsonv.Pair{Key: "azp", Value: clientID},
		jsonv.Pair{Key: "aud", Value: clientID},
		jsonv.Pair{Key: "sub", Value: u.Sub},
	)
	if access != "" {
		sum := sha256.Sum256([]byte(access))
		c.Set("at_hash", base64.RawURLEncoding.EncodeToString(sum[:16]))
	}
	if u.HostedDomain != "" {
		c.Set("hd", u.HostedDomain)
	}
	if hasScope(scopes, scopeEmail) {
		c.Set("email", u.Email)
		c.Set("email_verified", u.EmailVerified)
	}
	if nonce != "" {
		c.Set("nonce", nonce)
	}
	if hasScope(scopes, scopeProfile) {
		profileClaims(c, u)
	}
	c.Set("iat", float64(now.Unix()))
	c.Set("exp", float64(now.Add(time.Hour).Unix()))
	return s.signJWT(c)
}

// AccessToken issues an access token for user and client, as if consent were given.
func (s *SignIn) AccessToken(user User, clientID string, scopes []string) string {
	return s.issueAccess(&grant{clientID: clientID, scopes: grantedScopes(strings.Join(scopes, " ")), user: user}, "")
}

func (s *SignIn) signJWT(claims *jsonv.Object) string {
	k := s.keys[0]
	header, _ := jsonv.Stringify(jsonv.FromPairs(
		jsonv.Pair{Key: "alg", Value: "RS256"},
		jsonv.Pair{Key: "kid", Value: k.kid},
		jsonv.Pair{Key: "typ", Value: "JWT"},
	))
	payload, _ := jsonv.Stringify(claims)
	signed := base64.RawURLEncoding.EncodeToString([]byte(header)) + "." + base64.RawURLEncoding.EncodeToString([]byte(payload))
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, k.priv, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func parseJWT(t string) (header, claims map[string]any, signed string, sig []byte, err error) {
	parts := strings.Split(t, ".")
	if len(parts) != 3 {
		return nil, nil, "", nil, errors.New("not a JWT")
	}
	hb, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	pb, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, nil, "", nil, errors.New("not base64url")
	}
	if json.Unmarshal(hb, &header) != nil || json.Unmarshal(pb, &claims) != nil {
		return nil, nil, "", nil, errors.New("not JSON")
	}
	return header, claims, parts[0] + "." + parts[1], sig, nil
}

// verify checks an ID token this server signed.
func (s *SignIn) verify(t string) (header, claims map[string]any, err error) {
	header, claims, signed, sig, err := parseJWT(t)
	if err != nil {
		return nil, nil, err
	}
	sum := sha256.Sum256([]byte(signed))
	for _, k := range s.keys {
		if k.kid == header["kid"] && rsa.VerifyPKCS1v15(&k.priv.PublicKey, crypto.SHA256, sum[:], sig) == nil {
			if exp, _ := claims["exp"].(float64); exp < float64(s.now().Unix()) {
				return nil, nil, errors.New("expired")
			}
			return header, claims, nil
		}
	}
	return nil, nil, errors.New("bad signature")
}
