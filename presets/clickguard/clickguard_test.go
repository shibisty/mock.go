package clickguard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mock"
	"mock/openapi"
)

// now is a fixed clock: 2026-12-26 04:00 in Los Angeles, so bookable days are
// 2026-12-27 … 2027-01-25.
func now() time.Time { return time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC) }

func newMock(t *testing.T, opts Options) *Mock {
	t.Helper()
	if opts.Now == nil {
		opts.Now = now
	}
	m, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

type call struct {
	method, path, body string
	header             map[string]string
}

func do(m http.Handler, c call) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
	if c.body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range c.header {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

var site = map[string]string{"Authorization": "Bearer tbk_test"}
var read = map[string]string{"Authorization": "Bearer tbc_test"}

func TestKeys(t *testing.T) {
	m := newMock(t, Options{SiteKey: "tbk_test", ReadKey: "tbc_test"})
	for _, c := range []struct {
		auth   string
		status int
	}{{"", 401}, {"Bearer nope", 401}, {"Bearer tbk_other", 401}, {"Basic tbk_test", 401}, {"Bearer tbk_test", 200}, {"bearer tbc_test", 200}} {
		rec, out := do(m, call{"GET", "/api/public/v1/workers", "", map[string]string{"Authorization": c.auth}})
		if rec.Code != c.status {
			t.Errorf("%q: %d %v", c.auth, rec.Code, out)
		}
		if c.status == 401 && (out["error"] != "invalid_key" || out["ok"] != false || out["message"] == "") {
			t.Errorf("%q: %v", c.auth, out)
		}
	}
	// The read key reads but neither books nor sends leads.
	if rec, out := do(m, call{"POST", "/api/public/v1/bookings", `{}`, read}); rec.Code != 401 || out["error"] != "invalid_key" {
		t.Errorf("%d %v", rec.Code, out)
	}
	if rec, out := do(m, call{"POST", "/api/intake/lead", `{"name":"a","phone":"1"}`, read}); rec.Code != 401 || out["error"] != "invalid_key" {
		t.Errorf("%d %v", rec.Code, out)
	}
	// Any key with the prefix, when none is set.
	m = newMock(t, Options{})
	if rec, _ := do(m, call{"GET", "/api/public/v1/workers", "", map[string]string{"Authorization": "Bearer tbc_x"}}); rec.Code != 200 {
		t.Error(rec.Code)
	}
	if rec, _ := do(m, call{"GET", "/api/public/v1/workers", "", map[string]string{"Authorization": "Bearer tbk_"}}); rec.Code != 401 {
		t.Error(rec.Code)
	}
}

func TestReadsFromTheDocument(t *testing.T) {
	m := newMock(t, Options{})
	rec, out := do(m, call{"GET", "/api/public/v1/cases?limit=2", "", site})
	if rec.Code != 200 || out["ok"] != true || len(out["cases"].([]any)) == 0 || rec.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	rec, out = do(m, call{"GET", "/api/public/v1/workers/w116-Qh3sLp0VbN2xR8Tc", "", read})
	if rec.Code != 200 || out["worker"].(map[string]any)["name"] != "Anna K." {
		t.Fatalf("%d %v", rec.Code, out)
	}
	// Dynamic: generated from the schemas.
	d := newMock(t, Options{Prism: openapi.Options{Dynamic: true, Seed: "1"}})
	if rec, out := do(d, call{"GET", "/api/public/v1/workers", "", site}); rec.Code != 200 || out["ok"] != true {
		t.Fatalf("%d %v", rec.Code, out)
	}
	// The document itself.
	rec, _ = do(m, call{"GET", "/api/public/v1/openapi.json", "", nil})
	if rec.Code != 200 || !bytes.Equal(rec.Body.Bytes(), Spec()) || !strings.Contains(string(Spec()), `"version":"`+SpecVersion+`"`) {
		t.Error(rec.Code)
	}
	if len(m.Operations()) != 16 {
		t.Error(len(m.Operations()))
	}
	// A preflight is Prism's; an unknown path too.
	rec, _ = do(m, call{"OPTIONS", "/api/public/v1/cases", "", map[string]string{"Origin": "https://example.com", "Access-Control-Request-Method": "GET"}})
	if rec.Code/100 != 2 || rec.Header().Get("Access-Control-Allow-Origin") == "" {
		t.Error("preflight", rec.Code, rec.Header())
	}
	if rec, _ := do(m, call{"GET", "/nope", "", nil}); rec.Code != 404 {
		t.Error(rec.Code)
	}
	if rec, _ := do(newMock(t, Options{Prism: openapi.Options{NoCORS: true}}), call{"GET", "/api/public/v1/workers", "", nil}); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("cors")
	}
}

func TestFastAPIDetail(t *testing.T) {
	m := newMock(t, Options{})
	for _, c := range []struct {
		path  string
		want  string // type, loc and input of the first item
		input any
	}{
		{"/api/public/v1/cases?limit=999", "less_than_equal query limit", "999"},
		{"/api/public/v1/cases?limit=0", "greater_than_equal query limit", "0"},
		{"/api/public/v1/cases?zip=abc", "string_pattern_mismatch query zip", "abc"},
		{"/api/public/v1/cases?city=" + strings.Repeat("x", 81), "string_too_long query city", strings.Repeat("x", 81)},
		{"/api/public/v1/cases?service_type=nope", "enum query service_type", "nope"},
		{"/api/public/v1/cases?before_after=maybe", "bool_parsing query before_after", "maybe"},
		{"/api/public/v1/cases?since=yesterday", "date_from_datetime_parsing query since", "yesterday"},
		{"/api/public/v1/match?date=2026-12-30&window=08:00", "missing query zip", nil},
		{"/api/public/v1/match?zip=95816&date=2026-12-30&window=morning", "string_pattern_mismatch query window", "morning"},
	} {
		rec, out := do(m, call{"GET", c.path, "", site})
		detail, _ := out["detail"].([]any)
		if rec.Code != 422 || len(detail) == 0 {
			t.Errorf("%s: %d %v", c.path, rec.Code, out)
			continue
		}
		d := detail[0].(map[string]any)
		loc := d["loc"].([]any)
		if got := d["type"].(string) + " " + loc[0].(string) + " " + loc[1].(string); got != c.want || d["input"] != c.input || d["msg"] == "" {
			t.Errorf("%s: %v", c.path, d)
		}
	}
	// One error per parameter, as pydantic reports an optional (anyOf with null) one.
	if _, out := do(m, call{"GET", "/api/public/v1/cases?zip=1", "", site}); len(out["detail"].([]any)) != 1 {
		t.Error(out)
	}
	// A path parameter.
	ops := m.Operations()
	if v := pathValue(ops, "/api/public/v1/workers/w1/availability", "worker_id"); v != "w1" {
		t.Error(v)
	}
	if v := pathValue(ops, "/api/public/v1/photos/p1.jpg", "token"); v != "p1" {
		t.Error(v)
	}
	if v := pathValue(ops, "/x", "token"); v != nil {
		t.Error(v)
	}
	if d := pydanticError("path", "x", "a", float64(1), "odd"); d.Type != "value_error" || d.Msg != "odd" {
		t.Error(d)
	}
	for _, c := range []struct{ code, msg, want string }{
		{"exclusiveMaximum", "must be < 5", "less_than"}, {"exclusiveMinimum", "must be > 1", "greater_than"},
		{"minLength", "must NOT have fewer than 2 characters", "string_too_short"},
	} {
		if d := pydanticError("query", "x", "a", c.code, c.msg); d.Type != c.want {
			t.Error(c, d)
		}
	}
	if requestViolations("not json", nil, nil) != nil {
		t.Error("bad header")
	}
	req := httptest.NewRequest("GET", "/api/public/v1/workers/w1", nil)
	req.Header.Set("X-A", "b")
	if d := requestViolations(`[{"location":["request","header","X-A"],"code":"x","message":"m"},{"location":["response","body"]},{"location":["request","body"]}]`, req, ops); len(d) != 1 || d[0].Input != "b" {
		t.Error(d)
	}
}

func lead(m http.Handler, path, body string, h map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	return do(m, call{"POST", path, body, h})
}

func TestLeads(t *testing.T) {
	m := newMock(t, Options{})
	const good = `{"submission_id":"8812","name":"John Smith","phone":"+1 555 123 4567","email":"john@example.com"}`
	rec, out := lead(m, "/api/intake/lead", good, site)
	if rec.Code != 200 || out["ok"] != true || out["duplicate"] != false || len(out["warnings"].([]any)) != 0 {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if _, out := lead(m, "/api/intake/lead", good, site); out["duplicate"] != true {
		t.Error(out)
	}
	for _, c := range []struct {
		body     string
		header   map[string]string
		status   int
		code     string
		field    string
		warnings []string
	}{
		{good, nil, 401, "invalid_key", "", nil},
		{good, map[string]string{"Authorization": "Bearer tbk_test", "Content-Type": "text/plain"}, 415, "json_required", "Content-Type", nil},
		{`{"name":"` + strings.Repeat("x", 70000) + `"}`, site, 413, "body_too_large", "body", nil},
		{`{"name":`, site, 422, "invalid_json", "body", nil},
		{`{} {}`, site, 422, "invalid_json", "body", nil},
		{`[1]`, site, 422, "invalid_lead", "body", nil},
		{`{"name":"Ann"}`, site, 422, "invalid_lead", "phone", nil},
		{`{"name":"","phone":"5551234567"}`, site, 422, "invalid_lead", "name", nil},
		{`{"name":"Ann","phone":5551234567}`, site, 422, "invalid_lead", "phone", nil},
		{`{"name":"Ann","phone":"5551234567","zip":"` + strings.Repeat("1", 11) + `"}`, site, 422, "invalid_lead", "zip", nil},
		{`{"name":"Ann","phone":"5551234567","utm":"google"}`, site, 422, "invalid_lead", "utm", nil},
		{`{"name":"Ann","phone":"5551234567","extra":{"a":1}}`, site, 422, "invalid_lead", "extra.a", nil},
		{`{"name":"Ann","phone":"5551234567","utm":{"a":"1","b":"1","c":"1","d":"1","e":"1","f":"1","g":"1","h":"1","i":"1","j":"1","k":"1"}}`, site, 422, "invalid_lead", "utm", nil},
		{`{"name":"Ann","phone":"12345","email":"nope"}`, site, 200, "", "", []string{"phone_not_recognized", "email_not_valid"}},
		{`{"name":"Ann","phone":"(916) 555-0100"}`, site, 200, "", "", []string{}},
		{`{"name":"Ann","phone":"0165550100"}`, site, 200, "", "", []string{"phone_not_recognized"}},
		// Wrapped bodies and other field names.
		{`{"form":{"first_name":"Ann","last_name":"Lee","tel":"9165550100","utm_source":"google","details":"hi"}}`, site, 200, "", "", []string{}},
		{`{"data":{"name":"Ann"}}`, site, 422, "invalid_lead", "phone", nil},
	} {
		h := c.header
		if h == nil {
			h = map[string]string{"Authorization": ""}
		}
		rec, out := lead(m, "/api/intake/lead", c.body, h)
		if rec.Code != c.status {
			t.Errorf("%.80s: %d %v", c.body, rec.Code, out)
			continue
		}
		if c.code != "" {
			errs, _ := out["errors"].([]any)
			if out["error"] != c.code || out["ok"] != false || (c.field != "" && (len(errs) == 0 || errs[0].(map[string]any)["field"] != c.field)) {
				t.Errorf("%.80s: %v", c.body, out)
			}
			continue
		}
		got, _ := json.Marshal(out["warnings"])
		want, _ := json.Marshal(c.warnings)
		if string(got) != string(want) {
			t.Errorf("%.80s: %v", c.body, out)
		}
	}
	// Test deliveries create nothing.
	for _, body := range []string{`{"test":true,"name":"Ann","phone":"9165550100","submission_id":"t1"}`, `{"event":"form.test","name":"Ann","phone":"9165550100","submission_id":"t1"}`} {
		if _, out := lead(m, "/api/intake/lead", body, site); out["test"] != true || out["duplicate"] != nil {
			t.Error(out)
		}
	}
	if _, out := lead(m, "/api/intake/lead", `{"name":"Ann","phone":"9165550100","submission_id":"t1"}`, site); out["duplicate"] != false {
		t.Error(out)
	}
	// Not a POST: the document's 404/405.
	if rec, _ := do(m, call{"GET", "/api/intake/lead", "", site}); rec.Code == 200 {
		t.Error(rec.Code)
	}
	if rec, _ := lead(m, "/api/intake/lead/a/b/c", good, site); rec.Code == 200 {
		t.Error(rec.Code)
	}
}

func sign(secret, body string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	return mac.Sum(nil)
}

func TestSignedWebhook(t *testing.T) {
	const body = `{"name":"Ann","phone":"9165550100"}`
	sum := sign("tbs_secret", body)
	m := newMock(t, Options{SigningSecret: "tbs_secret", SiteID: 7})
	for _, c := range []struct {
		path, sig string
		status    int
		code      string
	}{
		{"/api/intake/lead/7", hex.EncodeToString(sum), 200, ""},
		{"/api/intake/lead/7", "sha256=" + strings.ToUpper(hex.EncodeToString(sum)), 200, ""},
		{"/api/intake/lead/7", base64.StdEncoding.EncodeToString(sum), 200, ""},
		{"/api/intake/lead/7", "SHA256=" + base64.RawURLEncoding.EncodeToString(sum), 200, ""},
		{"/api/intake/lead/7", "", 401, "signature_required"},
		{"/api/intake/lead/7", "sha256=" + hex.EncodeToString(sign("other", body)), 401, "bad_signature"},
		{"/api/intake/lead/7", "!!", 401, "bad_signature"},
		{"/api/intake/lead/8", hex.EncodeToString(sum), 401, "invalid_site"},
		{"/api/intake/lead/0", hex.EncodeToString(sum), 401, "invalid_site"},
	} {
		rec, out := lead(m, c.path, body, map[string]string{"X-Webhook-Signature": c.sig})
		if rec.Code != c.status || (c.code != "" && out["error"] != c.code) {
			t.Errorf("%s %q: %d %v", c.path, c.sig, rec.Code, out)
		}
		if c.code == "bad_signature" {
			e := out["errors"].([]any)[0].(map[string]any)
			if e["field"] != "X-Webhook-Signature" || e["received"] == nil {
				t.Error(e)
			}
		}
	}
	rec, out := lead(m, "/api/intake/lead/abc", body, nil)
	if d := out["detail"]; rec.Code != 422 || d == nil {
		t.Errorf("%d %v", rec.Code, out)
	}
	if _, out := lead(newMock(t, Options{}), "/api/intake/lead/7", body, map[string]string{"X-Webhook-Signature": "00"}); out["error"] != "signature_not_configured" {
		t.Error(out)
	}
}

func TestWebhookLink(t *testing.T) {
	const body = `{"name":"Ann","phone":"9165550100"}`
	m := newMock(t, Options{LinkToken: "tbu_good"})
	for _, c := range []struct {
		token  string
		status int
	}{{"tbu_good", 200}, {"tbu_other", 401}, {"tbu_", 401}, {"nope", 401}} {
		if rec, out := lead(m, "/api/intake/lead/u/"+c.token, body, nil); rec.Code != c.status {
			t.Errorf("%s: %d %v", c.token, rec.Code, out)
		}
	}
}

func TestRateLimits(t *testing.T) {
	m := newMock(t, Options{RateLimits: true})
	for i := 0; i < 60; i++ {
		if rec, out := lead(m, "/api/intake/lead", `{"name":"Ann","phone":"9165550100"}`, site); rec.Code != 200 {
			t.Fatalf("%d %d %v", i, rec.Code, out)
		}
	}
	rec, out := lead(m, "/api/intake/lead", `{"name":"Ann","phone":"9165550100"}`, site)
	if rec.Code != 429 || out["error"] != "rate_limited" || rec.Header().Get("Retry-After") == "" {
		t.Errorf("%d %v %v", rec.Code, out, rec.Header())
	}
	for i := 0; i < 120; i++ {
		if rec, _ := do(m, call{"GET", "/api/public/v1/booking/options", "", site}); rec.Code != 200 {
			t.Fatal(i, rec.Code)
		}
	}
	if rec, out := do(m, call{"GET", "/api/public/v1/workers", "", site}); rec.Code != 429 || out["message"] == "" {
		t.Errorf("%d %v", rec.Code, out)
	}
	// Bookings have their own limit.
	if rec, _ := do(m, call{"POST", "/api/public/v1/bookings", `{}`, site}); rec.Code != 422 {
		t.Error(rec.Code)
	}
}

func TestMedia(t *testing.T) {
	m := newMock(t, Options{})
	for _, c := range []struct {
		q     string
		width int
	}{{"", 1600}, {"?size=full", 1600}, {"?size=thumb", 640}} {
		rec, _ := do(m, call{"GET", "/api/public/v1/photos/p20417-x8Kq2mVd0aLr7TsN.jpg" + c.q, "", nil})
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" || rec.Header().Get("Cache-Control") != "public, max-age=86400" {
			t.Fatalf("%s: %d %v", c.q, rec.Code, rec.Header())
		}
		cfg, err := jpeg.DecodeConfig(rec.Body)
		if err != nil || cfg.Width != c.width || cfg.Height != c.width*3/4 {
			t.Errorf("%s: %v %v", c.q, cfg, err)
		}
	}
	// The same token is the same photo; another one is another.
	a, _ := do(m, call{"GET", "/api/public/v1/photos/a.jpg?size=thumb", "", nil})
	a2, _ := do(m, call{"GET", "/api/public/v1/photos/a.jpg?size=thumb", "", nil})
	b, _ := do(m, call{"GET", "/api/public/v1/photos/b.jpg?size=thumb", "", nil})
	if !bytes.Equal(a.Body.Bytes(), a2.Body.Bytes()) || bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
		t.Error("photos")
	}
	if rec, out := do(m, call{"GET", "/api/public/v1/photos/a.jpg?size=huge", "", nil}); rec.Code != 422 || out["detail"] == nil {
		t.Errorf("%d %v", rec.Code, out)
	}
	if rec, _ := do(m, call{"HEAD", "/api/public/v1/photos/a.jpg", "", nil}); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Error(rec.Code)
	}
	if rec, _ := do(m, call{"DELETE", "/api/public/v1/photos/a.jpg", "", nil}); rec.Code == 200 {
		t.Error(rec.Code)
	}
	// Videos: whole, a range, a range outside the file.
	rec, _ := do(m, call{"GET", "/api/public/v1/videos/v284.mp4", "", nil})
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "video/mp4" || rec.Header().Get("Accept-Ranges") != "bytes" || !bytes.Equal(rec.Body.Bytes(), sampleVideo) || string(sampleVideo[4:8]) != "ftyp" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	rec, _ = do(m, call{"GET", "/api/public/v1/videos/v284.mp4", "", map[string]string{"Range": "bytes=0-99"}})
	if rec.Code != 206 || rec.Body.Len() != 100 {
		t.Errorf("%d %d", rec.Code, rec.Body.Len())
	}
	rec, _ = do(m, call{"GET", "/api/public/v1/videos/v284.mp4", "", map[string]string{"Range": "bytes=99999999-"}})
	if rec.Code != 416 {
		t.Error(rec.Code)
	}
	if rec, _ := do(m, call{"POST", "/api/public/v1/videos/v284.mp4", "", nil}); rec.Code == 200 {
		t.Error(rec.Code)
	}
	// The cache keeps a bounded number of photos.
	m.photoCount.Store(maxCachedPhotos)
	if rec, _ := do(m, call{"GET", "/api/public/v1/photos/new.jpg?size=thumb", "", nil}); rec.Code != 200 {
		t.Error(rec.Code)
	}
	if _, ok := m.photos.Load("new|thumb"); ok {
		t.Error("cached over the bound")
	}
}

func book(m http.Handler, body string) (*httptest.ResponseRecorder, map[string]any) {
	return do(m, call{"POST", "/api/public/v1/bookings", body, site})
}

func TestBooking(t *testing.T) {
	m := newMock(t, Options{})
	_, opts := do(m, call{"GET", "/api/public/v1/booking/options", "", read})
	if opts["bookable_from"] != "2026-12-27" || opts["bookable_until"] != "2027-01-25" || opts["timezone"] != "America/Los_Angeles" || len(opts["windows"].([]any)) != 2 {
		t.Fatal(opts)
	}
	const anna = "w116-Hq3mXv0aLr7TsNk2"
	body := `{"submission_id":"8813","name":"John Smith","phone":"+1 555 123 4567","zip":"95816","service":"house cleaning","date":"2026-12-28","window":"12:00","worker":"` + anna + `","backup":"w88-Pq1sTr0aLm7XvNk3"}`
	rec, out := book(m, body)
	if rec.Code != 200 || out["duplicate"] != false {
		t.Fatalf("%d %v", rec.Code, out)
	}
	b := out["booking"].(map[string]any)
	id := b["id"].(string)
	if b["status"] != "requested" || b["worker"].(map[string]any)["name"] != "Anna K." || b["backup"] == nil || b["window"].(map[string]any)["label"] != "12–2 PM" ||
		b["service"].(map[string]any)["name"] != "House Cleaning" || b["confirmed"] != nil || !strings.HasPrefix(id, "b1-") || len(id) != 19 {
		t.Fatal(b)
	}
	// A retry is the same booking.
	if _, out := book(m, body); out["duplicate"] != true || out["booking"].(map[string]any)["id"] != id {
		t.Error(out)
	}
	// Anna is taken in that window: the nearest open ones are offered.
	rec, out = book(m, strings.Replace(body, "8813", "8814", 1))
	if rec.Code != 409 || out["error"] != "slot_taken" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	alts := out["alternatives"].([]any)
	if len(alts) != 3 || alts[0].(map[string]any)["date"] != "2026-12-29" || alts[0].(map[string]any)["window"].(map[string]any)["start"] != "08:00" {
		t.Error(alts)
	}
	// Maria is busy as Anna's backup: booking her as a backup drops her with a warning.
	rec, out = book(m, `{"name":"Ann","phone":"9165550100","zip":"95816","date":"2026-12-28","window":"12:00","backup":"w88-Pq1sTr0aLm7XvNk3"}`)
	if rec.Code != 200 || out["booking"].(map[string]any)["backup"] != nil || out["warnings"].([]any)[0] != "backup_unavailable" {
		t.Errorf("%d %v", rec.Code, out)
	}
	// A test creates nothing.
	rec, out = book(m, `{"test":true,"name":"Ann","phone":"123","zip":"95816","date":"2026-12-30","window":"08:00"}`)
	if rec.Code != 200 || out["test"] != true || out["booking"].(map[string]any)["id"] != nil || out["warnings"].([]any)[0] != "phone_not_recognized" {
		t.Errorf("%d %v", rec.Code, out)
	}
	for _, c := range []struct {
		body   string
		status int
		code   string
	}{
		{`nope`, 422, "invalid_booking"},
		{`{"name":"Ann"}`, 422, "invalid_booking"},
		{`{"name":"Ann","phone":"1","zip":"958","date":"2026-12-28","window":"12:00"}`, 422, "invalid_booking"},
		{`{"name":"Ann","phone":"1","zip":"95816","date":"28.12.2026","window":"12:00"}`, 422, "invalid_booking"},
		{`{"name":"Ann","phone":"1","zip":"9581x","date":"2026-12-28","window":"12:00"}`, 422, "unknown_zip"},
		{`{"name":"Ann","phone":"1","zip":"00000","date":"2026-12-28","window":"12:00"}`, 422, "unknown_zip"},
		{`{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-28","window":"09:00"}`, 422, "unknown_window"},
		{`{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-26","window":"12:00"}`, 422, "date_not_bookable"},
		{`{"name":"Ann","phone":"1","zip":"95816","date":"2027-01-26","window":"12:00"}`, 422, "date_not_bookable"},
		{`{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-28","window":"12:00","worker":"w1-nope"}`, 404, "not_found"},
	} {
		rec, out := book(m, c.body)
		if rec.Code != c.status || out["error"] != c.code || out["message"] == "" {
			t.Errorf("%s: %d %v", c.body, rec.Code, out)
		}
		if c.code == "unknown_window" && len(out["windows"].([]any)) != 2 || c.code == "date_not_bookable" && out["bookable_from"] != "2026-12-27" {
			t.Error(out)
		}
	}
	// Status, cancel, confirm, decline.
	if rec, out := do(m, call{"GET", "/api/public/v1/bookings/" + id, "", read}); rec.Code != 200 || out["booking"].(map[string]any)["status"] != "requested" {
		t.Errorf("%d %v", rec.Code, out)
	}
	if rec, out := do(m, call{"GET", "/api/public/v1/bookings/b9-nope", "", site}); rec.Code != 404 || out["error"] != "not_found" {
		t.Errorf("%d %v", rec.Code, out)
	}
	if err := m.Confirm(id, "", "", "Anna K.", "Maria S."); err != nil {
		t.Fatal(err)
	}
	_, out = do(m, call{"GET", "/api/public/v1/bookings/" + id, "", site})
	if c := out["booking"].(map[string]any)["confirmed"].(map[string]any); c["arrival"] != "12:00" || c["date"] != "2026-12-28" || len(c["crew"].([]any)) != 2 {
		t.Error(c)
	}
	if rec, out := do(m, call{"POST", "/api/public/v1/bookings/" + id + "/cancel", "", site}); rec.Code != 409 || out["error"] != "already_confirmed" {
		t.Errorf("%d %v", rec.Code, out)
	}
	rec, out = book(m, `{"name":"Ann","phone":"1","zip":"95816","date":"2027-01-02","window":"08:00","worker":"`+anna+`"}`)
	id2 := out["booking"].(map[string]any)["id"].(string)
	if rec, out := do(m, call{"POST", "/api/public/v1/bookings/" + id2 + "/cancel", "", site}); rec.Code != 200 || out["booking"].(map[string]any)["status"] != "cancelled" {
		t.Errorf("%d %v", rec.Code, out)
	}
	// Cancelled frees the window; cancelling again changes nothing.
	if rec, _ := book(m, `{"name":"Ann","phone":"1","zip":"95816","date":"2027-01-02","window":"08:00","worker":"`+anna+`"}`); rec.Code != 200 {
		t.Error(rec.Code)
	}
	if _, out := do(m, call{"POST", "/api/public/v1/bookings/" + id2 + "/cancel", "", site}); out["booking"].(map[string]any)["status"] != "cancelled" {
		t.Error(out)
	}
	if rec, _ := do(m, call{"POST", "/api/public/v1/bookings/b9-nope/cancel", "", site}); rec.Code != 404 {
		t.Error(rec.Code)
	}
	if err := m.Decline(id); err != nil {
		t.Fatal(err)
	}
	if _, out := do(m, call{"GET", "/api/public/v1/bookings/" + id, "", site}); out["booking"].(map[string]any)["status"] != "declined" {
		t.Error(out)
	}
	if m.Confirm("nope", "", "") != ErrNoBooking || m.Decline("nope") != ErrNoBooking {
		t.Error("ErrNoBooking")
	}
	// Without a person, the crew is empty unless named.
	_, out = book(m, `{"name":"Ann","phone":"1","zip":"95816","date":"2027-01-03","window":"08:00"}`)
	id3 := out["booking"].(map[string]any)["id"].(string)
	_ = m.Confirm(id3, "2027-01-04", "08:30")
	if _, out := do(m, call{"GET", "/api/public/v1/bookings/" + id3, "", site}); out["booking"].(map[string]any)["confirmed"].(map[string]any)["date"] != "2027-01-04" {
		t.Error(out)
	}
	// Other paths under /bookings are the document's.
	if rec, _ := do(m, call{"GET", "/api/public/v1/bookings/" + id + "/x", "", site}); rec.Code == 200 {
		t.Error(rec.Code)
	}
}

func TestServices(t *testing.T) {
	m := newMock(t, Options{})
	if s := m.findService("nope"); s.Name == nil || *s.Name != "House Cleaning" {
		t.Error(s)
	}
	m.setup.Services = nil
	if s := m.findService("nope"); s.DurationMin != 240 {
		t.Error(s)
	}
	if bookingID(1) == bookingID(2) {
		t.Error("ids")
	}
	if _, err := loadBookingSetup([]byte(`{}`)); err == nil {
		t.Error("no example")
	}
	if _, err := loadBookingSetup([]byte(`x`)); err == nil {
		t.Error("not json")
	}
	if _, err := loadBookingSetup([]byte(`{"components":{"schemas":{"BookingOptions":{"examples":[{"timezone":"Nowhere/Nope"}]}}}}`)); err == nil {
		t.Error("timezone")
	}
	if _, err := loadBookingSetup([]byte(`{"components":{"schemas":{"BookingOptions":{"examples":[{"windows":1}]}}}}`)); err == nil {
		t.Error("example")
	}
}

func TestHandlers(t *testing.T) {
	m := newMock(t, Options{})
	srv := mock.NewServer(Handlers(m)...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	req, _ := http.NewRequest("POST", BaseURL+"/api/intake/lead", strings.NewReader(`{"name":"Ann","phone":"9165550100"}`))
	req.Header.Set("Authorization", "Bearer tbk_test")
	req.Header.Set("Content-Type", "application/json")
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"ok":true`) {
		t.Errorf("%d %s", resp.StatusCode, b)
	}
}

// Every answer of the mock's own is valid (FastAPI's 422 {"detail": [...]} aside: the
// guide says a malformed parameter gets it, the document declares ApiError there) against the document's schema, as Prism checks
// responses: no sl-violations for the response.
func TestAnswersMatchTheDocument(t *testing.T) {
	ops, _ := operations()
	m := newMock(t, Options{SigningSecret: "s"})
	_, out := book(m, `{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-28","window":"12:00","worker":"w116-Hq3mXv0aLr7TsNk2"}`)
	id := out["booking"].(map[string]any)["id"].(string)
	for _, c := range []call{
		{"GET", "/api/public/v1/booking/options", "", site},
		{"POST", "/api/public/v1/bookings", `{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-29","window":"12:00","worker":"w116-Hq3mXv0aLr7TsNk2","submission_id":"x"}`, site},
		{"POST", "/api/public/v1/bookings", `{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-28","window":"12:00","worker":"w116-Hq3mXv0aLr7TsNk2"}`, site},
		{"POST", "/api/public/v1/bookings", `{"name":"Ann"}`, site},
		{"POST", "/api/public/v1/bookings", `{"name":"Ann","phone":"1","zip":"95816","date":"2026-12-28","window":"09:00"}`, site},
		{"GET", "/api/public/v1/bookings/" + id, "", site},
		{"GET", "/api/public/v1/workers", "", nil},
		{"POST", "/api/intake/lead", `{"name":"Ann","phone":"1"}`, site},
		{"POST", "/api/intake/lead", `{"name":"Ann"}`, site},
		{"POST", "/api/intake/lead/1", `{"name":"Ann","phone":"1"}`, map[string]string{"X-Webhook-Signature": "00"}},
	} {
		rec, _ := do(m, c)
		if err := validateResponse(ops, c, rec); err != "" {
			t.Errorf("%s %s: %s", c.method, c.path, err)
		}
	}
}
