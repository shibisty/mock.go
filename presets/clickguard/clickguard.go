// Package clickguard is the ClickGuard Website API preset (clickguardforyou.com): the
// API's own OpenAPI document (Website API 1.9.0, /api/public/v1/openapi.json) answered by
// mock.go's Prism engine (mock/openapi), with the behaviour its guide
// (/api/public/v1/docs) describes on top:
//
//   - keys: Authorization: Bearer tbk_… (site key: leads, bookings and reads) or tbc_…
//     (read key: reads only); anything else is 401 invalid_key;
//   - leads (POST /api/intake/lead, /lead/{site_id} with X-Webhook-Signature, /lead/u/{token}):
//     415 json_required, 413 body_too_large (64 KB), 422 invalid_json / invalid_lead with
//     errors field by field, test deliveries, duplicates by submission_id, warnings,
//     wrapped bodies and other field names, HMAC-SHA256 signatures (hex or base64, with or
//     without sha256=);
//   - online booking with state: /booking/options from today, POST /bookings (409
//     slot_taken with alternatives, 422 invalid_booking / unknown_zip / unknown_window /
//     date_not_bookable, 404 for an unknown person, test bookings, retries by
//     submission_id, backup_unavailable), GET /bookings/{id}, POST /bookings/{id}/cancel
//     (409 already_confirmed); Confirm and Decline play the team's part;
//   - photos and videos as real files: a JPEG 1600 or 640 px wide, an MP4 (H.264 + AAC)
//     with range requests (206, 416);
//   - a malformed parameter answers FastAPI's 422 {"detail": [...]};
//   - with RateLimits: 120 reads, 60 leads and 30 bookings a minute, 429 rate_limited
//     with Retry-After.
//
// Cases, people, availability and matches are the document's examples (or, with Dynamic,
// data generated from its schemas), as `prism mock` answers them.
//
//	m, _ := clickguard.New(clickguard.Options{SigningSecret: "tbs_test"}) // an http.Handler
//	srv := mock.NewServer(clickguard.Handlers(m)...)                       // or intercept clickguardforyou.com
//
// From the command line: `mock clickguard` (prism mock's options, plus --signing-secret
// and --rate-limits).
package clickguard

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata" // the API's timezone (America/Los_Angeles) on systems without zoneinfo

	"mock"
	"mock/openapi"
	"mock/ratelimit"
)

//go:embed openapi.json.gz
var specGz []byte

// SpecVersion is the version of the bundled document (info.version).
const SpecVersion = "1.9.0"

// BaseURL is the API's address (the document's server).
const BaseURL = "https://clickguardforyou.com"

// Spec returns the bundled OpenAPI document (JSON), as served at
// /api/public/v1/openapi.json.
func Spec() []byte {
	r, err := gzip.NewReader(bytes.NewReader(specGz))
	if err != nil {
		panic(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		panic(err)
	}
	return b
}

// operations are loaded once and shared by mocks with different options.
var operations = sync.OnceValues(func() ([]*openapi.Operation, error) { return openapi.Load(Spec()) })

// Options configure the mock.
type Options struct {
	// Prism are the options of the answers that come from the document (prism mock's).
	Prism openapi.Options
	// SiteKey and ReadKey, when set, are the only site key (tbk_…) and read key (tbc_…)
	// accepted; otherwise any key with that prefix is.
	SiteKey, ReadKey string
	// SiteID, when set, is the only website number accepted by the signed webhook
	// (POST /api/intake/lead/{site_id}); another one is 401 invalid_site.
	SiteID int
	// SigningSecret is the website's tbs_… secret for X-Webhook-Signature; empty, the
	// signed webhook answers 401 signature_not_configured, as for a website without one.
	SigningSecret string
	// LinkToken, when set, is the only webhook link token (tbu_…) accepted; otherwise any
	// token with that prefix is.
	LinkToken string
	// RateLimits enforces the documented limits per website: 120 reads, 60 leads and 30
	// bookings a minute.
	RateLimits bool
	// Now is the clock (time.Now by default): bookable days start tomorrow in the API's
	// timezone.
	Now func() time.Time
}

// Mock is the ClickGuard Website API: an http.Handler with the requests at the paths of
// clickguardforyou.com.
type Mock struct {
	prism *openapi.Mock
	opts  Options
	setup bookingSetup

	mu           sync.Mutex
	leads        map[string]bool // submission ids received
	bookings     map[string]*booking
	bySubmission map[string]string // submission id → booking id
	seq          int

	reads, leadLimit, bookingLimit ratelimit.Policy

	photos     sync.Map // token|size → JPEG
	photoCount atomic.Int32
}

// New returns a mock of the API.
func New(opts Options) (*Mock, error) {
	ops, err := operations()
	if err != nil {
		return nil, err
	}
	p, err := openapi.FromOperations(ops, opts.Prism)
	if err != nil {
		return nil, err
	}
	setup, err := loadBookingSetup(Spec())
	if err != nil {
		return nil, err
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	m := &Mock{prism: p, opts: opts, setup: setup, leads: map[string]bool{}, bookings: map[string]*booking{}, bySubmission: map[string]string{}}
	if opts.RateLimits {
		m.reads = ratelimit.NewWindow(120, time.Minute)
		m.leadLimit = ratelimit.NewWindow(60, time.Minute)
		m.bookingLimit = ratelimit.NewWindow(30, time.Minute)
	}
	return m, nil
}

// Operations are the operations of the document (for listing them).
func (m *Mock) Operations() []*openapi.Operation { return m.prism.Operations() }

const (
	intakePrefix = "/api/intake/lead"
	publicPrefix = "/api/public/v1"
)

// ServeHTTP answers a request at a path of clickguardforyou.com.
func (m *Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if r.Method == http.MethodOptions {
		m.prism.ServeHTTP(w, r) // CORS preflight, as Prism answers it
		return
	}
	m.cors(w.Header())
	switch {
	case path == intakePrefix || strings.HasPrefix(path, intakePrefix+"/"):
		if r.Method == http.MethodPost {
			m.lead(w, r, strings.TrimPrefix(path, intakePrefix))
			return
		}
	case strings.HasPrefix(path, publicPrefix+"/photos/") && strings.HasSuffix(path, ".jpg"):
		m.photo(w, r, strings.TrimSuffix(strings.TrimPrefix(path, publicPrefix+"/photos/"), ".jpg"))
		return
	case strings.HasPrefix(path, publicPrefix+"/videos/") && strings.HasSuffix(path, ".mp4"):
		m.video(w, r)
		return
	case path == publicPrefix+"/openapi.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(Spec())
		return
	case strings.HasPrefix(path, publicPrefix+"/"):
		m.public(w, r, strings.TrimPrefix(path, publicPrefix))
		return
	}
	m.prism.ServeHTTP(w, r)
}

// cors adds the headers Prism adds to its answers, unless they are off.
func (m *Mock) cors(h http.Header) {
	if m.opts.Prism.NoCORS {
		return
	}
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "*")
	h.Set("Access-Control-Allow-Credentials", "true")
	h.Set("Access-Control-Expose-Headers", "*")
}

// keyKind is "site" for a site key, "read" for a read key, "" for anything else.
func (m *Mock) keyKind(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	scheme, key, ok := strings.Cut(auth, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	key = strings.TrimSpace(key)
	switch {
	case strings.HasPrefix(key, "tbk_") && len(key) > 4 && (m.opts.SiteKey == "" || key == m.opts.SiteKey):
		return "site"
	case strings.HasPrefix(key, "tbc_") && len(key) > 4 && (m.opts.ReadKey == "" || key == m.opts.ReadKey):
		return "read"
	}
	return ""
}

// apiError is ApiError: the errors of the public API.
type apiError struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error"`
	Message string `json:"message"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, apiError{Error: code, Message: message})
}

const invalidKeyMessage = "No key, a wrong key, or the website is switched off. Send Authorization: Bearer tbk_… (or tbc_… to read)."

// limited counts a request against p and answers 429 when it is over; it reports whether
// the request was answered.
func (m *Mock) limited(w http.ResponseWriter, p ratelimit.Policy, write func()) bool {
	if p == nil {
		return false
	}
	res := p.Take("site", 1, m.opts.Now())
	if res.Allowed {
		return false
	}
	ratelimit.RetryAfter(w.Header(), res)
	write()
	return true
}

// public answers /api/public/v1 (photos and videos aside): the key, the limit, then
// booking from the mock's state and the rest from the document.
func (m *Mock) public(w http.ResponseWriter, r *http.Request, path string) {
	kind := m.keyKind(r)
	if kind == "" {
		writeError(w, http.StatusUnauthorized, "invalid_key", invalidKeyMessage)
		return
	}
	booking := r.Method == http.MethodPost && (path == "/bookings" || strings.HasPrefix(path, "/bookings/"))
	if booking && kind != "site" {
		writeError(w, http.StatusUnauthorized, "invalid_key", "The read key tbc_… can show calendars but not book: use the site key tbk_….")
		return
	}
	policy := m.reads
	if r.Method == http.MethodPost && path == "/bookings" {
		policy = m.bookingLimit
	}
	if m.limited(w, policy, func() {
		writeError(w, http.StatusTooManyRequests, "rate_limited", "Too many requests for this website. Wait for Retry-After seconds and cache on your side.")
	}) {
		return
	}
	switch {
	case r.Method == http.MethodGet && path == "/booking/options":
		writeJSON(w, http.StatusOK, m.bookingOptions())
		return
	case r.Method == http.MethodPost && path == "/bookings":
		m.createBooking(w, r)
		return
	case strings.HasPrefix(path, "/bookings/"):
		id, rest, _ := strings.Cut(strings.TrimPrefix(path, "/bookings/"), "/")
		switch {
		case r.Method == http.MethodGet && rest == "" && id != "":
			m.getBooking(w, id)
			return
		case r.Method == http.MethodPost && rest == "cancel" && id != "":
			m.cancelBooking(w, id)
			return
		}
	}
	m.fromDocument(w, r)
}

// fromDocument answers from the document as Prism does, but a request Prism finds invalid
// gets FastAPI's 422 {"detail": [...]}, as the API answers a malformed parameter.
func (m *Mock) fromDocument(w http.ResponseWriter, r *http.Request) {
	// The key was checked: Prism wants the scheme spelled "Bearer".
	if _, key, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok {
		r = r.Clone(r.Context())
		r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(key))
	}
	rec := httptest.NewRecorder()
	m.prism.ServeHTTP(rec, r)
	res := rec.Result()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusUnprocessableEntity {
		if detail := requestViolations(headerValue(res.Header, "sl-violations"), r, m.prism.Operations()); len(detail) > 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": detail})
			return
		}
	}
	for k, v := range res.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(body)
}

// headerValue is a header Prism set, by any spelling of its name ("sl-violations").
func headerValue(h http.Header, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return v[0]
		}
	}
	return ""
}

// Handlers returns mock handlers that answer requests to BaseURL with h (New's mock, or
// any handler).
func Handlers(h http.Handler) []mock.Handler {
	return []mock.Handler{mock.All(BaseURL+"/*", func(c *mock.Context) *mock.Response {
		var body []byte
		if c.Request.Body != nil {
			body, _ = io.ReadAll(c.Request.Body)
		}
		req := c.Request.Clone(c.Request.Context())
		req.Body = io.NopCloser(bytes.NewReader(body))
		req.RequestURI = req.URL.RequestURI()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		res := rec.Result()
		out, _ := io.ReadAll(res.Body)
		return mock.NewResponse(out, mock.Init{Status: res.StatusCode, Header: res.Header})
	})}
}
