package stripe

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"mock"
)

var (
	handlerOnce sync.Once
	handler     http.Handler
	handlerErr  error
)

func stub(t *testing.T) http.Handler {
	handlerOnce.Do(func() { handler, handlerErr = New(Options{}) })
	if handlerErr != nil {
		t.Fatal(handlerErr)
	}
	return handler
}

func TestHandlers(t *testing.T) {
	srv := mock.NewServer(Handlers(stub(t))...)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	client := srv.Client()
	do := func(method, path string, form url.Values) (int, map[string]any, http.Header) {
		t.Helper()
		req, _ := http.NewRequest(method, "https://api.stripe.com"+path, strings.NewReader(form.Encode()))
		req.Header.Set("Authorization", "Bearer sk_test_123")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body, resp.Header
	}
	status, body, header := do("POST", "/v1/customers", url.Values{"email": {"jane@example.com"}, "metadata[plan]": {"pro"}})
	if status != 200 || body["object"] != "customer" || body["email"] != "jane@example.com" || header.Get("Stripe-Mock-Version") != Version {
		t.Errorf("%d %v %v", status, body, header)
	}
	status, body, _ = do("GET", "/v1/customers/cus_123?expand[]=default_source", nil)
	if status != 200 || body["id"] != "cus_123" {
		t.Errorf("%d %v", status, body)
	}
	status, body, _ = do("POST", "/v1/charges", url.Values{"amount": {"not-a-number"}})
	if e, _ := body["error"].(map[string]any); status != 400 || e["type"] != "invalid_request_error" {
		t.Errorf("%d %v", status, body)
	}
	status, body, _ = do("GET", "/v1/nope", nil)
	if status != 404 {
		t.Errorf("%d %v", status, body)
	}
	req, _ := http.NewRequest("GET", "https://api.stripe.com/v1/customers", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 401 || !bytes.Contains(b, []byte("Please authenticate")) {
		t.Errorf("no key: %d %s", resp.StatusCode, b)
	}
}

func TestNewOptions(t *testing.T) {
	if _, err := New(Options{SpecPath: "/nonexistent.json"}); err == nil {
		t.Error("spec path")
	}
	if _, err := New(Options{FixturesPath: "/nonexistent.json"}); err == nil {
		t.Error("fixtures path")
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func TestCLI(t *testing.T) {
	var out syncBuf
	if err := CLI(context.Background(), []string{"-version"}, &out, io.Discard); err != nil || out.String() != "stripe-mock "+Version+"\n" {
		t.Errorf("%v %q", err, out.String())
	}
	if err := CLI(context.Background(), []string{"-port", "1", "-unix", "x"}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "Please specify only one of -port or -unix") {
		t.Error(err)
	}
	if err := CLI(context.Background(), []string{"-nope"}, io.Discard, io.Discard); err == nil {
		t.Error("unknown flag")
	}
	if err := CLI(context.Background(), []string{"-h"}, io.Discard, io.Discard); err != nil {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out = syncBuf{}
	done := make(chan error, 1)
	go func() { done <- CLI(ctx, []string{"-http-addr", "127.0.0.1:0"}, &out, io.Discard) }()
	var addr string
	// up to 60s: loading the spec is slow under -race on Go 1.22
	for i := 0; i < 3000 && addr == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "Listening for HTTP at address: "); ok {
			addr, _, _ = strings.Cut(rest, "\n")
		}
	}
	if addr == "" {
		t.Fatal(out.String())
	}
	req, _ := http.NewRequest("GET", "http://"+addr+"//v1/charges/ch_1", nil)
	req.SetBasicAuth("sk_test_123", "")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(out.String(), "Request: GET /v1/charges/ch_1") {
		t.Errorf("%d %s", resp.StatusCode, out.String())
	}
	cancel()
	if err := <-done; err != nil && err != http.ErrServerClosed {
		t.Error(err)
	}
}
