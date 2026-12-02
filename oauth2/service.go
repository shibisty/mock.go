package oauth2

// The OAuth 2 / OpenID Connect endpoints (oauth2-service.ts).

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"

	"mock/internal/jsonv"
)

// Event names a hook of the service.
type Event string

// Events. The handler of each receives a mutable value and the request.
const (
	// func(*MutableResponse, *Request): the OpenID configuration.
	BeforeWellKnownOpenIdConfiguration Event = "beforeWellKnownOpenIdConfiguration"
	// func(*Token, *Request): the token before it is signed.
	BeforeTokenSigning Event = "beforeTokenSigning"
	// func(*MutableResponse, *Request): the token endpoint response.
	BeforeResponse Event = "beforeResponse"
	// func(*MutableResponse, *Request): the userinfo response.
	BeforeUserinfo Event = "beforeUserinfo"
	// func(*StatusCodeMutableResponse, *Request): the revoke response.
	BeforeRevoke Event = "beforeRevoke"
	// func(*MutableRedirectURI, *Request): the authorize redirect.
	BeforeAuthorizeRedirect Event = "beforeAuthorizeRedirect"
	// func(*MutableRedirectURI, *Request): the post-logout redirect.
	BeforePostLogoutRedirect Event = "beforePostLogoutRedirect"
	// func(*MutableResponse, *Request): the introspection response.
	BeforeIntrospect Event = "beforeIntrospect"
)

var eventHandlerTypes = map[Event]reflect.Type{
	BeforeWellKnownOpenIdConfiguration: reflect.TypeOf(func(*MutableResponse, *Request) {}),
	BeforeTokenSigning:                 reflect.TypeOf(func(*Token, *Request) {}),
	BeforeResponse:                     reflect.TypeOf(func(*MutableResponse, *Request) {}),
	BeforeUserinfo:                     reflect.TypeOf(func(*MutableResponse, *Request) {}),
	BeforeRevoke:                       reflect.TypeOf(func(*StatusCodeMutableResponse, *Request) {}),
	BeforeAuthorizeRedirect:            reflect.TypeOf(func(*MutableRedirectURI, *Request) {}),
	BeforePostLogoutRedirect:           reflect.TypeOf(func(*MutableRedirectURI, *Request) {}),
	BeforeIntrospect:                   reflect.TypeOf(func(*MutableResponse, *Request) {}),
}

// MutableResponse is a response hooks can change. Body is an *Object, another JSON value,
// or "" for an empty JSON string.
type MutableResponse struct {
	Body       any
	StatusCode int
}

// StatusCodeMutableResponse is a response whose status hooks can change.
type StatusCodeMutableResponse struct{ StatusCode int }

// MutableRedirectURI is a redirect hooks can change.
type MutableRedirectURI struct{ URL *URL }

// Endpoints are the paths of the endpoints; empty ones keep the default.
type Endpoints struct {
	WellKnownDocument string // /.well-known/openid-configuration
	Token             string // /token
	JWKS              string // /jwks
	Authorize         string // /authorize
	Userinfo          string // /userinfo
	Revoke            string // /revoke
	EndSession        string // /endsession
	Introspect        string // /introspect
}

// DefaultEndpoints are the default paths.
var DefaultEndpoints = Endpoints{
	WellKnownDocument: "/.well-known/openid-configuration",
	Token:             "/token",
	JWKS:              "/jwks",
	Authorize:         "/authorize",
	Userinfo:          "/userinfo",
	Revoke:            "/revoke",
	EndSession:        "/endsession",
	Introspect:        "/introspect",
}

func (e Endpoints) entries() [][2]string {
	return [][2]string{
		{"wellKnownDocument", e.WellKnownDocument}, {"token", e.Token}, {"jwks", e.JWKS},
		{"authorize", e.Authorize}, {"userinfo", e.Userinfo}, {"revoke", e.Revoke},
		{"endSession", e.EndSession}, {"introspect", e.Introspect},
	}
}

// RouteHandler handles a route. A returned *AssertionError answers 400, other errors 500.
type RouteHandler func(r *Request, w *ResponseWriter) error

// Supported HTTP methods of routes.
var SupportedHTTPMethods = []string{"GET", "POST", "PUT", "DELETE", "PATCH"}

// CodeChallenge is a PKCE challenge.
type CodeChallenge struct {
	Challenge string
	Method    string // plain or S256
}

// SupportedPKCEAlgorithms are the code challenge methods.
var SupportedPKCEAlgorithms = []string{"plain", "S256"}

// JWTBearerGrantType is the JWT bearer grant (RFC 7523).
const JWTBearerGrantType = "urn:ietf:params:oauth:grant-type:jwt-bearer"

var grantsIssuingIDToken = map[string]bool{"authorization_code": true, "password": true, "refresh_token": true}

type eventListener struct {
	fn   reflect.Value
	once bool
}

// Service is the OAuth 2 / OpenID Connect service: an http.Handler with the endpoints.
type Service struct {
	issuer     *Issuer
	endpoints  Endpoints
	mu         sync.Mutex
	routes     map[string]RouteHandler
	nonce      map[string]string
	challenges map[string]CodeChallenge
	listeners  map[Event][]eventListener
	newUUID    func() string
}

// NewService makes the service of an issuer; endpoints change paths.
func NewService(issuer *Issuer, endpoints ...Endpoints) (*Service, error) {
	e := DefaultEndpoints
	if len(endpoints) > 0 {
		var invalid []string
		for _, p := range endpoints[0].entries() {
			if p[1] != "" && !strings.HasPrefix(p[1], "/") {
				invalid = append(invalid, fmt.Sprintf(`"%s": "%s"`, p[0], p[1]))
			}
		}
		if len(invalid) > 0 {
			return nil, assertion("All endpoint paths must start with a forward slash. Invalid endpoints: %s", strings.Join(invalid, ", "))
		}
		custom := endpoints[0]
		set := func(dst *string, v string) {
			if v != "" {
				*dst = v
			}
		}
		set(&e.WellKnownDocument, custom.WellKnownDocument)
		set(&e.Token, custom.Token)
		set(&e.JWKS, custom.JWKS)
		set(&e.Authorize, custom.Authorize)
		set(&e.Userinfo, custom.Userinfo)
		set(&e.Revoke, custom.Revoke)
		set(&e.EndSession, custom.EndSession)
		set(&e.Introspect, custom.Introspect)
	}
	s := &Service{
		issuer: issuer, endpoints: e, routes: map[string]RouteHandler{},
		nonce: map[string]string{}, challenges: map[string]CodeChallenge{},
		listeners: map[Event][]eventListener{}, newUUID: randomUUID,
	}
	builtIn := []struct {
		method, path string
		h            RouteHandler
	}{
		{"GET", e.WellKnownDocument, s.openidConfiguration},
		{"GET", e.JWKS, s.jwks},
		{"POST", e.Token, s.token},
		{"GET", e.Authorize, s.authorize},
		{"GET", e.Userinfo, s.userinfo},
		{"POST", e.Revoke, s.revoke},
		{"GET", e.EndSession, s.endSession},
		{"POST", e.Introspect, s.introspect},
	}
	for _, r := range builtIn {
		if err := s.addRoute(r.method, r.path, r.h); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Issuer is the service's issuer.
func (s *Service) Issuer() *Issuer { return s.issuer }

// Endpoints are the service's paths.
func (s *Service) Endpoints() Endpoints { return s.endpoints }

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// On adds a hook; the handler's type depends on the event (see the Event constants).
func (s *Service) On(event Event, handler any) { s.listen(event, handler, false) }

// Once adds a hook for the next request only.
func (s *Service) Once(event Event, handler any) { s.listen(event, handler, true) }

func (s *Service) listen(event Event, handler any, once bool) {
	want, ok := eventHandlerTypes[event]
	if !ok {
		panic(fmt.Sprintf("oauth2: unknown event %q", event))
	}
	v := reflect.ValueOf(handler)
	if !v.IsValid() || v.Type() != want {
		panic(fmt.Sprintf("oauth2: a %s handler is a %s, not %T", event, want, handler))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listeners[event] = append(s.listeners[event], eventListener{v, once})
}

// RemoveAllListeners removes the hooks of the events (of all events without arguments).
func (s *Service) RemoveAllListeners(events ...Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(events) == 0 {
		s.listeners = map[Event][]eventListener{}
		return
	}
	for _, e := range events {
		delete(s.listeners, e)
	}
}

// ListenerCount is the number of hooks of an event.
func (s *Service) ListenerCount(event Event) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.listeners[event])
}

func (s *Service) emit(event Event, args ...any) {
	s.mu.Lock()
	listeners := append([]eventListener(nil), s.listeners[event]...)
	var kept []eventListener
	for _, l := range s.listeners[event] {
		if !l.once {
			kept = append(kept, l)
		}
	}
	s.listeners[event] = kept
	s.mu.Unlock()
	in := make([]reflect.Value, len(args))
	for i, a := range args {
		in[i] = reflect.ValueOf(a)
	}
	for _, l := range listeners {
		l.fn.Call(in)
	}
}

// AddRoute adds a route; the request's body and query are parsed before the handler runs.
func (s *Service) AddRoute(method, path string, handler RouteHandler) error {
	return s.addRoute(method, path, func(r *Request, w *ResponseWriter) error {
		body, err := parseBody(r.Request)
		if err != nil {
			return err
		}
		r.ParsedBody = body
		r.Query = parseQuery(r.Request)
		return handler(r, w)
	})
}

func (s *Service) addRoute(method, path string, handler RouteHandler) error {
	supported := false
	for _, m := range SupportedHTTPMethods {
		supported = supported || m == method
	}
	if !supported {
		return fmt.Errorf("Invalid HTTP method: %s", method)
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("Invalid path: '%s'. Path should start with a forward slash ('/').", path)
	}
	key := method + ":" + normalizePath(path)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.routes[key]; ok {
		return fmt.Errorf("Route already exists: '%s %s'", method, normalizePath(path))
	}
	s.routes[key] = handler
	return nil
}

// ServeHTTP dispatches a request: CORS headers, OPTIONS preflights, routes, 404.
func (s *Service) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	w := &ResponseWriter{ResponseWriter: rw}
	err := func() (err error) {
		defer func() {
			if v := recover(); v != nil {
				if e, ok := v.(error); ok {
					err = e
					return
				}
				err = fmt.Errorf("%v", v)
			}
		}()
		applyCorsHeaders(rw)
		if r.Method == http.MethodOptions {
			w.SendEmpty(http.StatusNoContent)
			return nil
		}
		s.mu.Lock()
		handler := s.routes[r.Method+":"+normalizePath(requestURI(r))]
		s.mu.Unlock()
		if handler == nil {
			w.SendEmpty(http.StatusNotFound)
			return nil
		}
		return handler(&Request{Request: r}, w)
	}()
	if err != nil && !w.started {
		errorHandler(err, w)
	}
}

// requestURI is req.url: the request target as sent.
func requestURI(r *http.Request) string {
	if r.RequestURI != "" {
		return r.RequestURI
	}
	return r.URL.RequestURI()
}

func assertIsString(v any, message string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", &AssertionError{Message: message}
	}
	return s, nil
}

func assertIsStringOrUndefined(v any, message string) error {
	switch v.(type) {
	case string, nil, jsonv.Undefined:
		if v == nil {
			return nil
		}
		return nil
	}
	return &AssertionError{Message: message}
}

func value(o *Object, key string) any {
	if o == nil {
		return jsonv.Undefined{}
	}
	v, ok := o.Get(key)
	if !ok {
		return jsonv.Undefined{}
	}
	return v
}

func (s *Service) openidConfiguration(r *Request, w *ResponseWriter) error {
	issuer, ok := s.issuer.URL()
	if !ok {
		return &AssertionError{Message: "Unknown issuer url."}
	}
	e := s.endpoints
	methods := make([]any, len(SupportedPKCEAlgorithms))
	for i, m := range SupportedPKCEAlgorithms {
		methods[i] = m
	}
	config := jsonv.FromPairs(
		jsonv.Pair{Key: "issuer", Value: issuer},
		jsonv.Pair{Key: "token_endpoint", Value: urlCombine(issuer, e.Token)},
		jsonv.Pair{Key: "authorization_endpoint", Value: urlCombine(issuer, e.Authorize)},
		jsonv.Pair{Key: "userinfo_endpoint", Value: urlCombine(issuer, e.Userinfo)},
		jsonv.Pair{Key: "token_endpoint_auth_methods_supported", Value: []any{"none"}},
		jsonv.Pair{Key: "jwks_uri", Value: urlCombine(issuer, e.JWKS)},
		jsonv.Pair{Key: "response_types_supported", Value: []any{"code"}},
		jsonv.Pair{Key: "grant_types_supported", Value: []any{"client_credentials", "authorization_code", "password", JWTBearerGrantType}},
		jsonv.Pair{Key: "token_endpoint_auth_signing_alg_values_supported", Value: []any{"RS256"}},
		jsonv.Pair{Key: "response_modes_supported", Value: []any{"query"}},
		jsonv.Pair{Key: "id_token_signing_alg_values_supported", Value: []any{"RS256"}},
		jsonv.Pair{Key: "revocation_endpoint", Value: urlCombine(issuer, e.Revoke)},
		jsonv.Pair{Key: "subject_types_supported", Value: []any{"public"}},
		jsonv.Pair{Key: "end_session_endpoint", Value: urlCombine(issuer, e.EndSession)},
		jsonv.Pair{Key: "introspection_endpoint", Value: urlCombine(issuer, e.Introspect)},
		jsonv.Pair{Key: "code_challenge_methods_supported", Value: methods},
	)
	resp := &MutableResponse{Body: config, StatusCode: 200}
	s.emit(BeforeWellKnownOpenIdConfiguration, resp, r)
	w.SendJSON(resp.Body, resp.StatusCode)
	return nil
}

func (s *Service) jwks(_ *Request, w *ResponseWriter) error {
	keys := []any{}
	for _, k := range s.issuer.keys.Keys(false) {
		keys = append(keys, k.obj)
	}
	w.SendJSON(jsonv.FromPairs(jsonv.Pair{Key: "keys", Value: keys}), 200)
	return nil
}

var pkceVerifierRe = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)

// IsValidPKCECodeVerifier tells whether a code verifier follows RFC 7636.
func IsValidPKCECodeVerifier(verifier string) bool { return pkceVerifierRe.MatchString(verifier) }

// NewPKCEVerifier makes a random code verifier.
func NewPKCEVerifier() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return b64.EncodeToString(b)
}

// PKCECodeChallenge makes the challenge of a verifier ("plain" or "S256").
func PKCECodeChallenge(verifier, method string) (string, error) {
	switch method {
	case "plain":
		return verifier, nil
	case "S256":
		sum := sha256.Sum256([]byte(verifier))
		return b64.EncodeToString(sum[:]), nil
	}
	return "", fmt.Errorf(`Unsupported PKCE method ("%s")`, method)
}

func (s *Service) assertValidPKCE(code, verifier string) error {
	s.mu.Lock()
	saved, ok := s.challenges[code]
	delete(s.challenges, code)
	s.mu.Unlock()
	if !ok {
		return &AssertionError{Message: "code_challenge required"}
	}
	if !IsValidPKCECodeVerifier(verifier) {
		return &AssertionError{Message: "Invalid 'code_verifier'. The verifier does not conform with the RFC7636 spec. Ref: https://datatracker.ietf.org/doc/html/rfc7636#section-4.1"}
	}
	challenge, err := PKCECodeChallenge(verifier, saved.Method)
	if err != nil {
		return err
	}
	if challenge != saved.Challenge {
		return &AssertionError{Message: "code_verifier provided does not match code_challenge"}
	}
	return nil
}

// assertIsValidTokenRequest checks the token request body.
func assertIsValidTokenRequest(body any) (*Object, error) {
	o, ok := body.(*Object)
	if !ok {
		return nil, &AssertionError{Message: "Invalid token request body"}
	}
	if _, err := assertIsString(value(o, "grant_type"), "Invalid 'grant_type' type"); err != nil {
		return nil, err
	}
	for _, f := range []string{"scope", "code"} {
		if o.Has(f) {
			if _, err := assertIsString(o.Value(f), fmt.Sprintf("Invalid '%s' type", f)); err != nil {
				return nil, err
			}
		}
	}
	if o.Has("aud") {
		aud := o.Value("aud")
		if arr, isArr := aud.([]any); isArr {
			for _, a := range arr {
				if _, err := assertIsString(a, "Invalid 'aud' type"); err != nil {
					return nil, err
				}
			}
		} else if _, err := assertIsString(aud, "Invalid 'aud' type"); err != nil {
			return nil, err
		}
	}
	if o.Has("assertion") {
		if _, err := assertIsString(o.Value("assertion"), "Invalid 'assertion' type"); err != nil {
			return nil, err
		}
	}
	return o, nil
}

// ParseJWTBearerAssertion reads the payload of a JWT bearer assertion (unverified).
func ParseJWTBearerAssertion(assertion string) (*Object, error) {
	parts := strings.Split(assertion, ".")
	if len(parts) < 2 {
		return nil, &AssertionError{Message: "Invalid 'assertion' format: expected at least header.payload"}
	}
	decoded := strings.ToValidUTF8(string(nodeBase64(parts[1])), "�")
	v, err := jsonv.Parse(decoded)
	if err != nil {
		return nil, &AssertionError{Message: "Invalid 'assertion' payload: malformed JSON"}
	}
	o, ok := v.(*Object)
	if !ok {
		return nil, &AssertionError{Message: "Invalid 'assertion' payload: expected an object"}
	}
	if _, ok := o.Value("sub").(string); !ok {
		return nil, &AssertionError{Message: "Invalid 'assertion' payload: 'sub' claim is expected to be a string"}
	}
	return o, nil
}

func assign(o *Object, pairs ...jsonv.Pair) {
	for _, p := range pairs {
		o.Set(p.Key, p.Value)
	}
}

func (s *Service) buildToken(r *Request, expiresIn int, scopesOrTransform any) (string, error) {
	s.issuer.OnBeforeSigning(func(t *Token) { s.emit(BeforeTokenSigning, t, r) }, true)
	return s.issuer.BuildToken(TokenOptions{ScopesOrTransform: scopesOrTransform, ExpiresIn: &expiresIn})
}

func (s *Service) token(r *Request, w *ResponseWriter) error {
	raw, err := parseBody(r.Request)
	if err != nil {
		return err
	}
	body, err := assertIsValidTokenRequest(raw)
	if err != nil {
		return err
	}
	r.ParsedBody = body
	ttl := DefaultTokenTTL
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")

	if body.Has("code_verifier") && body.Has("code") {
		if err := s.assertValidPKCE(body.Value("code").(string), jsString(body.Value("code_verifier"))); err != nil {
			return err
		}
	}
	scope := value(body, "scope")
	aud := value(body, "aud")
	grantType := body.Value("grant_type").(string)
	var xfn Transform
	switch grantType {
	case "client_credentials":
		xfn = func(_, p *Object) {
			assign(p, jsonv.Pair{Key: "scope", Value: scope}, jsonv.Pair{Key: "aud", Value: aud})
		}
	case "password":
		xfn = func(_, p *Object) {
			assign(p, jsonv.Pair{Key: "sub", Value: value(body, "username")}, jsonv.Pair{Key: "amr", Value: []any{"pwd"}}, jsonv.Pair{Key: "scope", Value: scope})
		}
	case "authorization_code", "refresh_token":
		if jsonv.Nullish(scope) {
			scope = "dummy"
		}
		xfn = func(_, p *Object) {
			assign(p, jsonv.Pair{Key: "sub", Value: "johndoe"}, jsonv.Pair{Key: "amr", Value: []any{"pwd"}}, jsonv.Pair{Key: "scope", Value: scope})
		}
	case JWTBearerGrantType:
		a, err := assertIsString(value(body, "assertion"), "Invalid 'assertion' type")
		if err != nil {
			return err
		}
		payload, err := ParseJWTBearerAssertion(a)
		if err != nil {
			return err
		}
		sub := payload.Value("sub")
		xfn = func(_, p *Object) {
			assign(p, jsonv.Pair{Key: "sub", Value: sub}, jsonv.Pair{Key: "client_id", Value: sub}, jsonv.Pair{Key: "scope", Value: scope})
		}
	default:
		return &AssertionError{Message: "Invalid grant type"}
	}
	token, err := s.buildToken(r, ttl, xfn)
	if err != nil {
		return err
	}
	res := jsonv.FromPairs(
		jsonv.Pair{Key: "access_token", Value: token},
		jsonv.Pair{Key: "token_type", Value: "Bearer"},
		jsonv.Pair{Key: "expires_in", Value: float64(ttl)},
		jsonv.Pair{Key: "scope", Value: scope},
	)
	if grantsIssuingIDToken[grantType] {
		var clientID any
		if name, ok := basicAuth(r.Header.Get("Authorization")); ok {
			clientID = name
		} else {
			clientID = value(body, "client_id")
		}
		code, hasCode := body.Value("code").(string)
		idToken, err := s.buildToken(r, ttl, Transform(func(_, p *Object) {
			assign(p, jsonv.Pair{Key: "sub", Value: "johndoe"}, jsonv.Pair{Key: "aud", Value: clientID})
			if hasCode {
				s.mu.Lock()
				nonce, ok := s.nonce[code]
				delete(s.nonce, code)
				s.mu.Unlock()
				if ok {
					p.Set("nonce", nonce)
				}
			}
		}))
		if err != nil {
			return err
		}
		res.Set("refresh_token", s.newUUID())
		res.Set("id_token", idToken)
	}
	resp := &MutableResponse{Body: res, StatusCode: 200}
	s.emit(BeforeResponse, resp, r)
	w.SendJSON(resp.Body, resp.StatusCode)
	return nil
}

func jsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = jsString(e)
		}
		return strings.Join(parts, ",")
	}
	return jsonv.ToString(v)
}

func (s *Service) authorize(r *Request, w *ResponseWriter) error {
	r.Query = parseQuery(r.Request)
	code := s.newUUID()
	q := r.Query
	redirectURI, err := assertIsString(value(q, "redirect_uri"), "Invalid redirectUri type")
	if err != nil {
		return err
	}
	for _, c := range [][2]string{{"nonce", "Invalid nonce type"}, {"scope", "Invalid scope type"}, {"state", "Invalid state type"},
		{"code_challenge", "Invalid code_challenge type"}, {"code_challenge_method", "Invalid code_challenge_method type"}} {
		if err := assertIsStringOrUndefined(value(q, c[0]), c[1]); err != nil {
			return err
		}
	}
	u, err := ParseURL(redirectURI)
	if err != nil {
		return err
	}
	if value(q, "response_type") == "code" {
		if challenge, _ := value(q, "code_challenge").(string); challenge != "" {
			method := "plain"
			if m, ok := value(q, "code_challenge_method").(string); ok {
				method = m
			}
			supported := false
			for _, a := range SupportedPKCEAlgorithms {
				supported = supported || a == method
			}
			if !supported {
				return assertion("Unsupported code_challenge method %s. The following code_challenge_method are supported: %s", method, strings.Join(SupportedPKCEAlgorithms, ", "))
			}
			s.mu.Lock()
			s.challenges[code] = CodeChallenge{Challenge: challenge, Method: method}
			s.mu.Unlock()
		}
		if nonce, ok := value(q, "nonce").(string); ok {
			s.mu.Lock()
			s.nonce[code] = nonce
			s.mu.Unlock()
		}
		u.SetParam("code", code)
	} else {
		u.SetParam("error", "unsupported_response_type")
		u.SetParam("error_description", "The authorization server does not support obtaining an access token using this response_type.")
	}
	if state, _ := value(q, "state").(string); state != "" {
		u.SetParam("state", state)
	}
	redirect := &MutableRedirectURI{URL: u}
	s.emit(BeforeAuthorizeRedirect, redirect, r)
	w.SendRedirect(redirect.URL.Href())
	return nil
}

func (s *Service) userinfo(r *Request, w *ResponseWriter) error {
	resp := &MutableResponse{Body: jsonv.FromPairs(jsonv.Pair{Key: "sub", Value: "johndoe"}), StatusCode: 200}
	s.emit(BeforeUserinfo, resp, r)
	w.SendJSON(resp.Body, resp.StatusCode)
	return nil
}

func (s *Service) revoke(r *Request, w *ResponseWriter) error {
	resp := &StatusCodeMutableResponse{StatusCode: 200}
	s.emit(BeforeRevoke, resp, r)
	w.SendEmpty(resp.StatusCode)
	return nil
}

func (s *Service) endSession(r *Request, w *ResponseWriter) error {
	r.Query = parseQuery(r.Request)
	raw := value(r.Query, "post_logout_redirect_uri")
	if err := assertIsStringOrUndefined(raw, "Invalid post_logout_redirect_uri type"); err != nil {
		return err
	}
	uri, _ := raw.(string)
	if uri == "" {
		w.SendText("Logout successful", 200)
		return nil
	}
	u, err := ParseURL(uri)
	if err != nil {
		return err
	}
	state := value(r.Query, "state")
	if err := assertIsStringOrUndefined(state, "Invalid state type"); err != nil {
		return err
	}
	if st, _ := state.(string); st != "" {
		u.SetParam("state", st)
	}
	redirect := &MutableRedirectURI{URL: u}
	s.emit(BeforePostLogoutRedirect, redirect, r)
	w.SendRedirect(redirect.URL.Href())
	return nil
}

func (s *Service) introspect(r *Request, w *ResponseWriter) error {
	resp := &MutableResponse{Body: jsonv.FromPairs(jsonv.Pair{Key: "active", Value: true}), StatusCode: 200}
	s.emit(BeforeIntrospect, resp, r)
	w.SendJSON(resp.Body, resp.StatusCode)
	return nil
}

var _ = errors.New
