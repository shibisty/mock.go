package ratelimit

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mock"
)

var t0 = time.Date(2026, 12, 2, 3, 0, 0, 0, time.UTC)

func TestWindow(t *testing.T) {
	w := NewWindow(3, time.Hour)
	for i := 1; i <= 3; i++ {
		r := w.Take("a", 1, t0.Add(time.Duration(i)*time.Minute))
		if !r.Allowed || r.Remaining != 3-i || r.Used != i || !r.Reset.Equal(t0.Add(61*time.Minute)) {
			t.Errorf("%d: %+v", i, r)
		}
	}
	r := w.Take("a", 1, t0.Add(30*time.Minute))
	if r.Allowed || r.Remaining != 0 || r.RetryAfter != 31*time.Minute {
		t.Errorf("%+v", r)
	}
	if r := w.Take("b", 2, t0); !r.Allowed || r.Remaining != 1 {
		t.Errorf("other key %+v", r)
	}
	if r := w.Take("b", 2, t0); r.Allowed || r.Remaining != 1 || r.Cost != 2 {
		t.Errorf("cost %+v", r)
	}
	// A new window starts at the first request after the reset.
	if r := w.Take("a", 1, t0.Add(61*time.Minute)); !r.Allowed || r.Remaining != 2 || !r.Reset.Equal(t0.Add(121*time.Minute)) {
		t.Errorf("%+v", r)
	}
	w.Exhaust("a", t0.Add(62*time.Minute))
	if r := w.Take("a", 1, t0.Add(62*time.Minute)); r.Allowed {
		t.Error("exhausted")
	}
	w.Reset("a")
	if r := w.Take("a", 1, t0.Add(62*time.Minute)); !r.Allowed || r.Remaining != 2 {
		t.Error("reset")
	}
}

func TestBucket(t *testing.T) {
	b := NewBucket(60, time.Minute) // one a second
	r := b.Take("k", 1, t0)
	if !r.Allowed || r.Remaining != 59 || r.Used != 1 || !r.Reset.Equal(t0.Add(time.Second)) {
		t.Errorf("%+v", r)
	}
	r = b.Take("k", 59, t0)
	if !r.Allowed || r.Remaining != 0 || !r.Reset.Equal(t0.Add(time.Minute)) {
		t.Errorf("%+v", r)
	}
	r = b.Take("k", 1, t0.Add(500*time.Millisecond))
	if r.Allowed || r.RetryAfter != 500*time.Millisecond {
		t.Errorf("%+v", r)
	}
	r = b.Take("k", 1, t0.Add(1500*time.Millisecond))
	if !r.Allowed || r.Remaining != 0 {
		t.Errorf("refilled %+v", r)
	}
	if r := b.Take("k", 61, t0.Add(time.Hour)); r.Allowed || r.RetryAfter != 0 {
		t.Errorf("too big %+v", r)
	}
	b.Exhaust("x", t0)
	if r := b.Take("x", 1, t0); r.Allowed || r.RetryAfter != time.Second {
		t.Errorf("exhausted %+v", r)
	}
	b.Reset("x")
	if r := b.Take("x", 1, t0); !r.Allowed {
		t.Error("reset")
	}
	b.Exhaust("x", t0)
	b.Exhaust("x", t0)
}

func TestHeaders(t *testing.T) {
	res := Result{Allowed: false, Limit: 5000, Remaining: 1499, Used: 3501, Reset: t0.Add(6 * time.Minute), Window: time.Hour, RetryAfter: 1500 * time.Millisecond, Now: t0}
	h := http.Header{}
	for _, f := range []HeaderFunc{RetryAfter, IETF("hourly"), GitHub("core"), OpenAI("tokens"), Anthropic("tokens"), Anthropic("requests")} {
		f(h, res)
	}
	want := map[string]string{
		"Retry-After": "2", "RateLimit-Policy": `"hourly";q=5000;w=3600`, "RateLimit": `"hourly";a=1499;w=360`,
		"x-ratelimit-limit": "5000", "x-ratelimit-remaining": "1499", "x-ratelimit-used": "3501", "x-ratelimit-reset": "1796180760", "x-ratelimit-resource": "core",
		"x-ratelimit-limit-tokens": "5000", "x-ratelimit-remaining-tokens": "1499", "x-ratelimit-reset-tokens": "6m0s",
		"anthropic-ratelimit-tokens-limit": "5000", "anthropic-ratelimit-tokens-remaining": "1000", "anthropic-ratelimit-tokens-reset": "2026-12-02T03:06:00Z",
		"anthropic-ratelimit-requests-remaining": "1499",
	}
	for k, v := range want {
		if got := h.Get(k); got != v {
			t.Errorf("%s: %q, want %q", k, got, v)
		}
	}
	h = http.Header{}
	RetryAfter(h, Result{Allowed: true})
	if h.Get("Retry-After") != "" {
		t.Error("allowed")
	}
	h = http.Header{}
	OpenAI("requests")(h, Result{Reset: t0.Add(20 * time.Millisecond), Now: t0})
	RetryAfter(h, Result{RetryAfter: -time.Second})
	if h.Get("x-ratelimit-reset-requests") != "20ms" || h.Get("Retry-After") != "0" {
		t.Error(h)
	}
}

func TestWrap(t *testing.T) {
	now := t0
	policy := NewWindow(2, time.Minute)
	var seen []Result
	handler := Wrap(policy, func(c *mock.Context) *mock.Response {
		r, _ := FromContext(c)
		seen = append(seen, r)
		if c.Request.URL.Query().Get("fall") != "" {
			return nil
		}
		return mock.Text("ok")
	}, Options{Now: func() time.Time { return now }})
	srv := httptest.NewServer(mock.NewHTTPServer(mock.Get("/x", handler)))
	defer srv.Close()
	get := func(q string, auth string) (*http.Response, string) {
		req, _ := http.NewRequest("GET", srv.URL+"/x"+q, nil)
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp, string(b)
	}
	resp, body := get("", "")
	if body != "ok" || resp.Header.Get("RateLimit") != `"default";a=1;w=60` {
		t.Errorf("%s %v", body, resp.Header)
	}
	get("", "")
	resp, body = get("", "")
	if resp.StatusCode != 429 || body != "Too Many Requests" || resp.Header.Get("RateLimit") != `"default";a=0;w=60` {
		t.Errorf("%d %s %v", resp.StatusCode, body, resp.Header)
	}
	if resp, _ := get("", "Bearer x"); resp.StatusCode != 200 {
		t.Error("another key")
	}
	if resp, _ := get("?fall=1", "Bearer y"); resp.StatusCode != 404 || resp.Header.Get("RateLimit") != "" {
		t.Error("fall through", resp.StatusCode)
	}
	if len(seen) != 4 || !seen[0].Allowed {
		t.Error(len(seen))
	}
	now = now.Add(time.Minute)
	limited := Wrap(NewBucket(1, time.Second), func(*mock.Context) *mock.Response { return mock.NewResponse(nil) }, Options{
		Key:     func(*http.Request) string { return "all" },
		Cost:    func(r *http.Request) int { return len(r.URL.Query().Get("c")) },
		Headers: []HeaderFunc{GitHub("search"), RetryAfter},
		Exceeded: func(c *mock.Context) *mock.Response {
			return mock.JSON(map[string]string{"message": "API rate limit exceeded"}, mock.Init{Status: 403})
		},
	})
	srv2 := httptest.NewServer(mock.NewHTTPServer(mock.Get("/s", limited)))
	defer srv2.Close()
	r1, _ := http.Get(srv2.URL + "/s?c=x")
	r2, _ := http.Get(srv2.URL + "/s?c=x")
	b2, _ := io.ReadAll(r2.Body)
	if r1.StatusCode != 200 || r2.StatusCode != 403 || r2.Header.Get("Retry-After") != "1" || r2.Header.Get("X-Ratelimit-Resource") != "search" || !strings.Contains(string(b2), "exceeded") {
		t.Errorf("%d %d %v", r1.StatusCode, r2.StatusCode, r2.Header)
	}
	if DefaultKey(httptest.NewRequest("GET", "/", nil)) != "192.0.2.1" {
		t.Error("ip")
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "pipe"
	if DefaultKey(req) != "pipe" {
		t.Error("addr")
	}
}
