package clickguard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// leadRejected is LeadRejected: a lead that was not saved.
type leadRejected struct {
	OK     bool         `json:"ok"`
	Error  string       `json:"error"`
	Errors []fieldError `json:"errors,omitempty"`
}

// fieldError is FieldError.
type fieldError struct {
	Field    string         `json:"field"`
	Message  string         `json:"message"`
	Received map[string]any `json:"received,omitempty"`
}

// leadAccepted is LeadAccepted.
type leadAccepted struct {
	OK        bool     `json:"ok"`
	Duplicate *bool    `json:"duplicate,omitempty"`
	Test      *bool    `json:"test,omitempty"`
	Warnings  []string `json:"warnings"`
}

const maxLeadBody = 64 << 10

func reject(w http.ResponseWriter, status int, code string, errs ...fieldError) {
	writeJSON(w, status, leadRejected{Error: code, Errors: errs})
}

// lead answers the three ways to send a lead: rest is "" (site key), "/{site_id}" (signed
// webhook) or "/u/{token}" (webhook link).
func (m *Mock) lead(w http.ResponseWriter, r *http.Request, rest string) {
	var signed bool
	switch {
	case rest == "":
		if m.keyKind(r) != "site" {
			reject(w, http.StatusUnauthorized, "invalid_key")
			return
		}
	case strings.HasPrefix(rest, "/u/") && strings.Count(rest, "/") == 2:
		token := strings.TrimPrefix(rest, "/u/")
		if !strings.HasPrefix(token, "tbu_") || len(token) == 4 || (m.opts.LinkToken != "" && token != m.opts.LinkToken) {
			reject(w, http.StatusUnauthorized, "invalid_key")
			return
		}
	case strings.Count(rest, "/") == 1:
		id := strings.TrimPrefix(rest, "/")
		n, err := strconv.Atoi(id)
		if err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": []fieldDetail{{
				Type: "int_parsing", Loc: []any{"path", "site_id"}, Msg: "Input should be a valid integer, unable to parse string as an integer", Input: id,
			}}})
			return
		}
		if n <= 0 || (m.opts.SiteID != 0 && n != m.opts.SiteID) {
			reject(w, http.StatusUnauthorized, "invalid_site")
			return
		}
		signed = true
	default:
		m.prism.ServeHTTP(w, r)
		return
	}
	if m.limited(w, m.leadLimit, func() { reject(w, http.StatusTooManyRequests, "rate_limited") }) {
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		reject(w, http.StatusUnsupportedMediaType, "json_required", fieldError{Field: "Content-Type", Message: "Send Content-Type: application/json."})
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, maxLeadBody+1))
	if len(body) > maxLeadBody {
		reject(w, http.StatusRequestEntityTooLarge, "body_too_large", fieldError{Field: "body", Message: "The body is over 64 KB."})
		return
	}
	if signed {
		if code, e := m.checkSignature(r.Header.Get("X-Webhook-Signature"), body); code != "" {
			if e != nil {
				reject(w, http.StatusUnauthorized, code, *e)
			} else {
				reject(w, http.StatusUnauthorized, code)
			}
			return
		}
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil || dec.More() {
		reject(w, http.StatusUnprocessableEntity, "invalid_json", fieldError{Field: "body", Message: "The body is not valid JSON."})
		return
	}
	obj, ok := v.(map[string]any)
	if !ok {
		reject(w, http.StatusUnprocessableEntity, "invalid_lead", fieldError{Field: "body", Message: "Input should be a valid dictionary"})
		return
	}
	test := isTest(obj)
	lead := normalizeLead(obj)
	if errs := validateLead(lead, leadFields); len(errs) > 0 {
		reject(w, http.StatusUnprocessableEntity, "invalid_lead", errs...)
		return
	}
	res := leadAccepted{OK: true, Warnings: leadWarnings(lead)}
	if test {
		res.Test = ptr(true)
		writeJSON(w, http.StatusOK, res)
		return
	}
	dup := false
	if id, _ := lead["submission_id"].(string); id != "" {
		m.mu.Lock()
		dup = m.leads[id]
		m.leads[id] = true
		m.mu.Unlock()
	}
	res.Duplicate = ptr(dup)
	writeJSON(w, http.StatusOK, res)
}

func ptr[T any](v T) *T { return &v }

// checkSignature checks X-Webhook-Signature: HMAC-SHA256 of the raw body with the
// signing secret, hex or base64, with or without "sha256=". It returns the error code
// ("" when the signature is good) and, for a bad one, the shape of what was received.
func (m *Mock) checkSignature(header string, body []byte) (string, *fieldError) {
	if m.opts.SigningSecret == "" {
		return "signature_not_configured", nil
	}
	if header == "" {
		return "signature_required", &fieldError{Field: "X-Webhook-Signature", Message: "Send HMAC-SHA256 of the raw body with the signing secret."}
	}
	sig := strings.TrimSpace(header)
	prefix := any(nil)
	if len(sig) >= 7 && strings.EqualFold(sig[:7], "sha256=") {
		prefix = sig[:7]
		sig = sig[7:]
	}
	mac := hmac.New(sha256.New, []byte(m.opts.SigningSecret))
	mac.Write(body)
	want := mac.Sum(nil)
	isHex := false
	var got []byte
	if b, err := hex.DecodeString(sig); err == nil {
		got, isHex = b, true
	} else if b, err := base64.StdEncoding.DecodeString(sig); err == nil {
		got = b
	} else if b, err := base64.RawStdEncoding.DecodeString(sig); err == nil {
		got = b
	} else if b, err := base64.URLEncoding.DecodeString(sig); err == nil {
		got = b
	} else if b, err := base64.RawURLEncoding.DecodeString(sig); err == nil {
		got = b
	}
	if got != nil && hmac.Equal(got, want) {
		return "", nil
	}
	return "bad_signature", &fieldError{
		Field:    "X-Webhook-Signature",
		Message:  "The signature does not match the body: sign the raw body with the website's tbs_… secret.",
		Received: map[string]any{"length": len(sig), "prefix": prefix, "hex": isHex},
	}
}

// isTest reports a test delivery: "test": true, or an event ending in ".test".
func isTest(obj map[string]any) bool {
	if t, ok := obj["test"].(bool); ok && t {
		return true
	}
	ev, _ := obj["event"].(string)
	return strings.HasSuffix(ev, ".test")
}

// wrappers are the keys builders wrap a form in.
var wrappers = []string{"lead", "data", "form", "fields", "submission", "payload"}

// normalizeLead unwraps a wrapped body and maps the other field names builders use
// (first_name + last_name, tel, details, utm_*) to the contract's.
func normalizeLead(obj map[string]any) map[string]any {
	if _, ok := obj["name"]; !ok {
		if _, ok := obj["phone"]; !ok {
			for _, k := range wrappers {
				if inner, ok := obj[k].(map[string]any); ok {
					obj = inner
					break
				}
			}
		}
	}
	lead := make(map[string]any, len(obj))
	for k, v := range obj {
		lead[k] = v
	}
	if _, ok := lead["name"]; !ok {
		first, _ := lead["first_name"].(string)
		last, _ := lead["last_name"].(string)
		if n := strings.TrimSpace(first + " " + last); n != "" {
			lead["name"] = n
		}
	}
	alias := func(to string, from ...string) {
		if _, ok := lead[to]; ok {
			return
		}
		for _, f := range from {
			if v, ok := lead[f]; ok {
				lead[to] = v
				return
			}
		}
	}
	alias("phone", "tel", "telephone", "phone_number")
	alias("comment", "details", "message")
	alias("email", "e_mail", "email_address")
	if _, ok := lead["utm"]; !ok {
		utm := map[string]any{}
		for k, v := range lead {
			if strings.HasPrefix(k, "utm_") {
				utm[strings.TrimPrefix(k, "utm_")] = v
			}
		}
		if len(utm) > 0 {
			lead["utm"] = utm
		}
	}
	return lead
}

// field is a string field of the contract: required or not, its length limits.
type field struct {
	name     string
	required bool
	min, max int
}

// leadFields are IntakeLead's string fields (utm and extra are checked apart).
var leadFields = []field{
	{"name", true, 1, 200}, {"phone", true, 1, 40}, {"submission_id", false, 0, 100}, {"email", false, 0, 254},
	{"service", false, 0, 200}, {"comment", false, 0, 5000}, {"zip", false, 0, 10}, {"page_url", false, 0, 2000},
}

// validateLead checks the contract and says what is wrong, field by field, in pydantic's
// words.
func validateLead(lead map[string]any, fields []field) []fieldError {
	var errs []fieldError
	for _, f := range fields {
		v, present := lead[f.name]
		if !present || v == nil {
			if f.required {
				errs = append(errs, fieldError{Field: f.name, Message: "Field required"})
			}
			continue
		}
		s, ok := v.(string)
		if !ok {
			errs = append(errs, fieldError{Field: f.name, Message: "Input should be a valid string"})
			continue
		}
		n := utf8.RuneCountInString(s)
		switch {
		case n < f.min:
			errs = append(errs, fieldError{Field: f.name, Message: fmt.Sprintf("String should have at least %d character%s", f.min, plural(f.min))})
		case f.max > 0 && n > f.max:
			errs = append(errs, fieldError{Field: f.name, Message: fmt.Sprintf("String should have at most %d characters", f.max)})
		}
	}
	for _, d := range []struct {
		name string
		max  int
	}{{"utm", 10}, {"extra", 30}} {
		v, present := lead[d.name]
		if !present || v == nil {
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			errs = append(errs, fieldError{Field: d.name, Message: "Input should be a valid dictionary"})
			continue
		}
		for k, val := range obj {
			if _, ok := val.(string); !ok {
				errs = append(errs, fieldError{Field: d.name + "." + k, Message: "Input should be a valid string"})
			}
		}
		if len(obj) > d.max {
			errs = append(errs, fieldError{Field: d.name, Message: fmt.Sprintf("Dictionary should have at most %d items after validation, not %d", d.max, len(obj))})
		}
	}
	return errs
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s.]{2,}$`)

// leadWarnings are the warnings of a saved lead: a phone that is not a 10-digit US
// number, an email address that can't receive mail (here: one that is not an address).
func leadWarnings(lead map[string]any) []string {
	warnings := []string{}
	phone, _ := lead["phone"].(string)
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	if len(digits) == 11 && digits[0] == '1' {
		digits = digits[1:]
	}
	if len(digits) != 10 || digits[0] < '2' {
		warnings = append(warnings, "phone_not_recognized")
	}
	if email, _ := lead["email"].(string); email != "" && !emailRe.MatchString(email) {
		warnings = append(warnings, "email_not_valid")
	}
	return warnings
}
