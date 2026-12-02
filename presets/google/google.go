// Package google is the preset of Google's REST APIs: Gmail, Drive, Calendar, Sheets,
// YouTube Data, Firebase Cloud Messaging, Firebase Authentication (Identity Toolkit),
// Places (New) and OAuth2 (userinfo). Each API is Google's own Discovery document (as
// published in google-api-go-client v0.317.0), converted to OpenAPI 3.0 with
// mock/google/discovery (a port of APIs-guru's google-discovery-to-swagger) and answered by
// mock.go's Prism engine (mock/openapi), with Google's conventions on top:
//
//   - errors are google.rpc.Status bodies (mock/google): a missing credential is 401
//     UNAUTHENTICATED with an ErrorInfo, an invalid request 400 INVALID_ARGUMENT with a
//     BadRequest listing the violations, an unknown path 404 NOT_FOUND;
//   - JSON is written as Google's front end writes it: indented unless the request says
//     prettyPrint=false, with "Content-Type: application/json; charset=UTF-8".
//
// Where Prism's static sampler gives up on a large schema (it answers 500 "schema too
// complex", as for Sheets' Spreadsheet), the preset answers with data generated for the
// schema's required properties instead.
//
// Before conversion the preset makes two changes to a document, both needed to answer
// real requests: methods whose path has a reserved parameter ("v1/{+name}", which can
// hold slashes) use their flatPath ("v1/places/{placesId}") with its parameters, and a
// method's inline request or response schema gets a name. After conversion it adds API
// keys (the "key" query parameter and the X-Goog-Api-Key header) as an alternative to
// OAuth 2 on every operation (Discovery documents do not say which methods take them),
// and lets media upload methods take JSON metadata, as Google does.
//
//	api, _ := google.New("gmail:v1", google.Options{})
//	srv := mock.NewServer(api.Handlers()...)   // intercepts https://gmail.googleapis.com/
//
// NewSignIn is Google sign-in: Google's OAuth 2.0 and OpenID Connect endpoints
// (accounts.google.com, oauth2.googleapis.com ...), with Google's ID tokens.
package google

import (
	"bytes"
	"compress/gzip"
	"embed"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"

	"mock"
	gapi "mock/google"
	"mock/google/discovery"
	"mock/internal/jsonv"
	"mock/openapi"
)

//go:embed discovery/*.json.gz
var discoveryFS embed.FS

// DiscoveryVersion is the google-api-go-client release the Discovery documents come from.
const DiscoveryVersion = "v0.317.0"

// APIs lists the bundled APIs ("gmail:v1", ...), sorted.
func APIs() []string {
	entries, _ := discoveryFS.ReadDir("discovery")
	var out []string
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".json.gz")
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			out = append(out, name[:i]+":"+name[i+1:])
		}
	}
	sort.Strings(out)
	return out
}

// Discovery returns the bundled Discovery document of an API ("gmail:v1").
func Discovery(id string) ([]byte, error) {
	name, version, ok := strings.Cut(id, ":")
	if !ok {
		return nil, fmt.Errorf("google: API %q: want name:version", id)
	}
	f, err := discoveryFS.Open("discovery/" + name + "." + version + ".json.gz")
	if err != nil {
		return nil, fmt.Errorf("google: unknown API %q (have %s)", id, strings.Join(APIs(), ", "))
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// OpenAPI returns the OpenAPI 3.0 document the preset serves for an API: the Discovery
// document prepared, converted, and with API keys added.
func OpenAPI(id string) ([]byte, error) {
	doc, err := Discovery(id)
	if err != nil {
		return nil, err
	}
	v, err := jsonv.Parse(string(doc))
	if err != nil {
		return nil, err
	}
	o, ok := v.(*jsonv.Object)
	if !ok {
		return nil, fmt.Errorf("google: %s: not a Discovery document", id)
	}
	Prepare(o)
	spec, err := discovery.NewConverter().ConvertValue(o)
	if err != nil {
		return nil, fmt.Errorf("google: %s: %w", id, err)
	}
	addAPIKeys(spec)
	addJSONMetadata(spec)
	s, _ := jsonv.StringifyIndent(spec, "  ")
	return []byte(s), nil
}

// loaded caches the operations of each API: loading is the slow part.
var loaded sync.Map // id → func() (*loadedAPI, error)

type loadedAPI struct {
	ops                  []*openapi.Operation
	title, root, service string
}

func load(id string) (*loadedAPI, error) {
	f, _ := loaded.LoadOrStore(id, sync.OnceValues(func() (*loadedAPI, error) {
		doc, err := Discovery(id)
		if err != nil {
			return nil, err
		}
		v, _ := jsonv.Parse(string(doc))
		spec, err := OpenAPI(id)
		if err != nil {
			return nil, err
		}
		ops, err := openapi.Load(spec)
		if err != nil {
			return nil, err
		}
		o := v.(*jsonv.Object)
		return &loadedAPI{ops: ops, title: jsonv.ToString(o.Value("title")),
			root: jsonv.ToString(o.Value("rootUrl")), service: jsonv.ToString(o.Value("servicePath"))}, nil
	}))
	return f.(func() (*loadedAPI, error))()
}

// Options configure an API mock.
type Options struct {
	// Prism are the Prism engine's options (Dynamic, Seed ...).
	Prism openapi.Options
	// PrismErrors keeps Prism's error answers (application/problem+json, 422 for invalid
	// requests) instead of Google's.
	PrismErrors bool
}

// API is the mock of one Google API: an http.Handler for requests to its paths (the
// service path included, as the client libraries send them: "/drive/v3/files").
type API struct {
	// ID is "name:version".
	ID string
	// Title is the API's title ("Gmail API").
	Title string
	// RootURL is where the API lives ("https://gmail.googleapis.com/").
	RootURL string
	// ServicePath is the path of the API below RootURL ("drive/v3/", often "").
	ServicePath string

	mock *openapi.Mock
	opts Options
	// fallback answers when the static sampler gives up on a schema (Sheets' Spreadsheet
	// is too large for Prism's 2,500 steps): data generated for the required properties.
	fallback func() (*openapi.Mock, error)
}

// New returns the mock of a bundled API ("gmail:v1"; see APIs).
func New(id string, opts Options) (*API, error) {
	l, err := load(id)
	if err != nil {
		return nil, err
	}
	m, err := openapi.FromOperations(l.ops, opts.Prism)
	if err != nil {
		return nil, err
	}
	fb := opts.Prism
	fb.Dynamic, fb.NoFillProperties = true, true
	if fb.Seed == "" {
		fb.Seed = "google"
	}
	return &API{ID: id, Title: l.title, RootURL: l.root, ServicePath: l.service, mock: m, opts: opts,
		fallback: sync.OnceValues(func() (*openapi.Mock, error) { return openapi.FromOperations(l.ops, fb) })}, nil
}

// Operations are the API's operations (paths below the service path).
func (a *API) Operations() []*openapi.Operation { return a.mock.Operations() }

// Handlers returns mock handlers that answer the API's requests at its RootURL.
func (a *API) Handlers() []mock.Handler {
	base := strings.TrimSuffix(a.RootURL, "/") + "/" + strings.TrimSuffix(a.ServicePath, "/")
	base = strings.TrimSuffix(base, "/")
	return []mock.Handler{mock.All(base+"/*", func(c *mock.Context) *mock.Response {
		var body []byte
		if c.Request.Body != nil {
			body, _ = io.ReadAll(c.Request.Body)
		}
		req := c.Request.Clone(c.Request.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		a.ServeHTTP(rec, req)
		res := rec.Result()
		out, _ := io.ReadAll(res.Body)
		return mock.NewResponse(out, mock.Init{Status: res.StatusCode, Header: res.Header})
	})}
}

// ServeHTTP answers a request to the API.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	prefix := "/" + strings.TrimSuffix(a.ServicePath, "/")
	path := r.URL.Path
	if prefix != "/" {
		if path != prefix && !strings.HasPrefix(path, prefix+"/") {
			a.writeStatus(w, r, gapi.Errorf(gapi.NotFound, "The requested URL %s was not found on this server.", path))
			return
		}
		path = strings.TrimPrefix(path, prefix)
	}
	var reqBody []byte
	if r.Body != nil {
		reqBody, _ = io.ReadAll(r.Body)
	}
	req := r.Clone(r.Context())
	req.Body = io.NopCloser(bytes.NewReader(reqBody))
	req.URL.Path = path
	req.URL.RawPath = ""
	req.RequestURI = req.URL.RequestURI()
	rec := httptest.NewRecorder()
	a.mock.ServeHTTP(rec, req)
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	ct := headerValue(res.Header, "Content-Type")
	if !a.opts.PrismErrors && res.StatusCode == http.StatusBadRequest && bytes.HasPrefix(body, []byte(`{"error":{"code":"invalid_json"`)) {
		// micri's answer to a body that is not JSON (Prism's server).
		a.writeStatus(w, r, gapi.Errorf(gapi.InvalidArgument, "Invalid JSON payload received."))
		return
	}
	if res.StatusCode == http.StatusInternalServerError && bytes.Contains(body, []byte("#SCHEMA_TOO_COMPLEX")) {
		if fb, err := a.fallback(); err == nil {
			rec = httptest.NewRecorder()
			req.Body = io.NopCloser(bytes.NewReader(reqBody))
			fb.ServeHTTP(rec, req)
			res = rec.Result()
			body, _ = io.ReadAll(res.Body)
			ct = headerValue(res.Header, "Content-Type")
		}
	}
	if !a.opts.PrismErrors && strings.HasPrefix(ct, "application/problem+json") {
		a.writeStatus(w, r, a.googleError(res.StatusCode, body, r))
		return
	}
	h := w.Header()
	for k, v := range res.Header {
		if strings.EqualFold(k, "Content-Type") || strings.EqualFold(k, "Content-Length") {
			continue
		}
		h[k] = v
	}
	if strings.HasPrefix(ct, "application/json") {
		if v, err := jsonv.Parse(string(body)); err == nil {
			writeJSON(w, r, res.StatusCode, v)
			return
		}
	}
	if ct != "" {
		h.Set("Content-Type", ct)
	}
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(body)
}

// headerValue is a header's value whatever the case of its name (Prism writes
// "content-type").
func headerValue(h http.Header, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 && v[0] != "" {
			return v[0]
		}
	}
	return ""
}

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	var text string
	if gapi.PrettyPrint(r) {
		text, _ = jsonv.StringifyIndent(v, "  ")
		text += "\n"
	} else {
		text, _ = jsonv.Stringify(v)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=UTF-8")
	h["Vary"] = []string{"Origin", "X-Origin", "Referer"}
	h.Set("Content-Length", strconv.Itoa(len(text)))
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text)
}

func (a *API) writeStatus(w http.ResponseWriter, r *http.Request, s *gapi.Status) {
	if s.Code == gapi.Unauthenticated {
		w.Header().Set("WWW-Authenticate", `Bearer realm="https://accounts.google.com/"`)
	}
	writeJSON(w, r, s.Status(), s.Body())
}

// missingCredential is Google's message for a request without credentials.
const missingCredential = "Request is missing required authentication credential. Expected OAuth 2 access token, login cookie or other valid authentication credential. See https://developers.google.com/identity/sign-in/web/devconsole-project."

// googleError turns Prism's problem+json answer into Google's error.
func (a *API) googleError(status int, body []byte, r *http.Request) *gapi.Status {
	var detail string
	var violations []gapi.FieldViolation
	if v, err := jsonv.Parse(string(body)); err == nil {
		if o, ok := v.(*jsonv.Object); ok {
			detail = jsonv.ToString(o.Value("detail"))
			if list, ok := o.Value("validation").([]any); ok {
				for _, e := range list {
					eo, ok := e.(*jsonv.Object)
					if !ok {
						continue
					}
					var field []string
					if loc, ok := eo.Value("location").([]any); ok {
						for i, p := range loc {
							if i == 0 && len(loc) > 1 {
								continue // "body", "query", "path", "header"
							}
							field = append(field, jsonv.ToString(p))
						}
					}
					violations = append(violations, gapi.FieldViolation{
						Field: strings.Join(field, "."), Description: jsonv.ToString(eo.Value("message"))})
				}
			}
		}
	}
	host := strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(a.RootURL, "https://"), "http://"), "/")
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return gapi.Errorf(gapi.Unauthenticated, "%s", missingCredential).With(gapi.ErrorInfo{
			Reason: "CREDENTIALS_MISSING", Domain: "googleapis.com", Metadata: map[string]string{"service": host}})
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return gapi.Errorf(gapi.NotFound, "The requested URL %s was not found on this server.", r.URL.Path)
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusNotAcceptable, http.StatusUnsupportedMediaType:
		s := gapi.Errorf(gapi.InvalidArgument, "Request contains an invalid argument.")
		if len(violations) > 0 {
			s.With(gapi.BadRequest{FieldViolations: violations})
		} else if detail != "" {
			s.Message = detail
		}
		return s
	}
	if detail == "" {
		detail = http.StatusText(status)
	}
	return gapi.FromHTTP(status, detail)
}

// Prepare changes a Discovery document so that its methods can be served: a method whose
// path differs from its flatPath (a reserved parameter such as "{+name}" can hold
// slashes) takes the flatPath, its parameters, and their order; an inline request or
// response schema becomes a named schema ("<Method>Request"/"<Method>Response").
func Prepare(doc *jsonv.Object) {
	schemas, ok := doc.Value("schemas").(*jsonv.Object)
	if !ok {
		schemas = jsonv.NewObject()
	}
	var walk func(r *jsonv.Object)
	walk = func(r *jsonv.Object) {
		if methods, ok := r.Value("methods").(*jsonv.Object); ok {
			for _, k := range methods.Keys() {
				if m, ok := methods.Value(k).(*jsonv.Object); ok {
					prepareMethod(m, schemas)
				}
			}
		}
		if resources, ok := r.Value("resources").(*jsonv.Object); ok {
			for _, k := range resources.Keys() {
				if sub, ok := resources.Value(k).(*jsonv.Object); ok {
					walk(sub)
				}
			}
		}
	}
	walk(doc)
	if schemas.Len() > 0 && !doc.Has("schemas") {
		doc.Set("schemas", schemas)
	}
}

func templateParams(path string) []string {
	var out []string
	for {
		i := strings.IndexByte(path, '{')
		if i < 0 {
			return out
		}
		j := strings.IndexByte(path[i:], '}')
		if j < 0 {
			return out
		}
		out = append(out, strings.TrimLeft(path[i+1:i+j], "+"))
		path = path[i+j+1:]
	}
}

func prepareMethod(m, schemas *jsonv.Object) {
	id := jsonv.ToString(m.Value("id"))
	for _, k := range []string{"request", "response"} {
		ref, ok := m.Value(k).(*jsonv.Object)
		if !ok || ref.Has("$ref") {
			continue
		}
		name := schemaName(id, k)
		if !schemas.Has(name) {
			s := jsonv.DeepCopy(ref).(*jsonv.Object)
			s.Set("id", name)
			schemas.Set(name, s)
		}
		m.Set(k, jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: name}))
	}
	path, _ := m.Value("path").(string)
	flat, _ := m.Value("flatPath").(string)
	if flat == "" || flat == path {
		return
	}
	params, _ := m.Value("parameters").(*jsonv.Object)
	if params == nil {
		params = jsonv.NewObject()
	}
	oldNames := templateParams(path)
	newNames := templateParams(flat)
	isNew := map[string]bool{}
	for _, n := range newNames {
		isNew[n] = true
	}
	for _, n := range oldNames {
		if !isNew[n] {
			params.Delete(n)
		}
	}
	for _, n := range newNames {
		if !params.Has(n) {
			params.Set(n, jsonv.FromPairs(
				jsonv.Pair{Key: "description", Value: "Part of the resource name (" + flat + ")."},
				jsonv.Pair{Key: "location", Value: "path"},
				jsonv.Pair{Key: "required", Value: true},
				jsonv.Pair{Key: "type", Value: "string"},
			))
		}
	}
	m.Set("parameters", params)
	if order, ok := m.Value("parameterOrder").([]any); ok {
		removed := map[string]bool{}
		for _, n := range oldNames {
			if !isNew[n] {
				removed[n] = true
			}
		}
		var out []any
		inserted := false
		for _, e := range order {
			n := jsonv.ToString(e)
			if removed[n] {
				if !inserted {
					for _, nn := range newNames {
						out = append(out, nn)
					}
					inserted = true
				}
				continue
			}
			if isNew[n] && inserted {
				continue
			}
			out = append(out, e)
		}
		m.Set("parameterOrder", out)
	}
	m.Set("path", flat)
}

// schemaName is the name of a method's inline schema: "identitytoolkit.getPublicKeys" →
// "IdentitytoolkitGetPublicKeysResponse".
func schemaName(methodID, kind string) string {
	var b strings.Builder
	for _, part := range strings.FieldsFunc(methodID, func(r rune) bool { return r == '.' || r == '_' || r == '-' }) {
		b.WriteString(strings.ToUpper(part[:1]) + part[1:])
	}
	b.WriteString(strings.ToUpper(kind[:1]) + kind[1:])
	return b.String()
}

// addAPIKeys lets every secured operation take an API key instead of OAuth 2.
func addAPIKeys(spec *jsonv.Object) {
	components, ok := spec.Value("components").(*jsonv.Object)
	if !ok {
		return
	}
	schemes, ok := components.Value("securitySchemes").(*jsonv.Object)
	if !ok {
		return
	}
	schemes.Set("ApiKey", jsonv.FromPairs(
		jsonv.Pair{Key: "type", Value: "apiKey"},
		jsonv.Pair{Key: "description", Value: "API key"},
		jsonv.Pair{Key: "in", Value: "query"},
		jsonv.Pair{Key: "name", Value: "key"},
	))
	schemes.Set("ApiKeyHeader", jsonv.FromPairs(
		jsonv.Pair{Key: "type", Value: "apiKey"},
		jsonv.Pair{Key: "description", Value: "API key"},
		jsonv.Pair{Key: "in", Value: "header"},
		jsonv.Pair{Key: "name", Value: "X-Goog-Api-Key"},
	))
	forEachOperation(spec, func(op *jsonv.Object) {
		if sec, ok := op.Value("security").([]any); ok {
			sec = append(sec,
				jsonv.FromPairs(jsonv.Pair{Key: "ApiKey", Value: []any{}}),
				jsonv.FromPairs(jsonv.Pair{Key: "ApiKeyHeader", Value: []any{}}))
			op.Set("security", sec)
		}
	})
}

// addJSONMetadata lets media upload methods take their JSON metadata (the converter
// keeps only the media types the method uploads).
func addJSONMetadata(spec *jsonv.Object) {
	forEachOperation(spec, func(op *jsonv.Object) {
		rb, ok := op.Value("requestBody").(*jsonv.Object)
		if !ok {
			return
		}
		content, ok := rb.Value("content").(*jsonv.Object)
		if !ok || content.Len() == 0 || content.Has("application/json") {
			return
		}
		first := content.Value(content.Keys()[0])
		out := jsonv.FromPairs(jsonv.Pair{Key: "application/json", Value: jsonv.DeepCopy(first)})
		for _, k := range content.Keys() {
			out.Set(k, content.Value(k))
		}
		rb.Set("content", out)
	})
}

func forEachOperation(spec *jsonv.Object, fn func(op *jsonv.Object)) {
	paths, _ := spec.Value("paths").(*jsonv.Object)
	if paths == nil {
		return
	}
	for _, p := range paths.Keys() {
		item, ok := paths.Value(p).(*jsonv.Object)
		if !ok {
			continue
		}
		for _, m := range item.Keys() {
			if op, ok := item.Value(m).(*jsonv.Object); ok && m != "parameters" {
				fn(op)
			}
		}
	}
}
