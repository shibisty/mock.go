package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

const petstore = `openapi: 3.0.0
info: {title: pets, version: '1'}
paths:
  /pets/{id}:
    get:
      parameters:
        - {name: id, in: path, required: true, schema: {type: integer}}
      responses:
        '200':
          description: ok
          content:
            application/json:
              schema:
                type: object
                required: [id, name]
                properties:
                  id: {type: integer}
                  name: {type: string, example: Rex}
`

// syncBuffer is a bytes.Buffer safe for the server goroutine and the test.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

var listening = regexp.MustCompile(`listening on (http://\S+)`)

func startServe(t *testing.T, args ...string) (string, *syncBuffer) {
	t.Helper()
	dir := t.TempDir()
	doc := filepath.Join(dir, "pets.yaml")
	if err := os.WriteFile(doc, []byte(petstore), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, append(append([]string{"serve", "-p", "0"}, args...), doc), out, io.Discard) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m := listening.FindStringSubmatch(out.String()); m != nil {
			return m[1], out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no listening line in %q", out.String())
	return "", nil
}

func fetch(t *testing.T, url string, header ...string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func TestServe(t *testing.T) {
	base, out := startServe(t)
	status, h, body := fetch(t, base+"/pets/7")
	if status != 200 || body != `{"id":0,"name":"Rex"}` || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("%d %v %s", status, h, body)
	}
	if status, _, body = fetch(t, base+"/pets/x"); status != 422 || !strings.Contains(body, "UNPROCESSABLE_ENTITY") {
		t.Errorf("invalid: %d %s", status, body)
	}
	if !strings.Contains(out.String(), "GET        "+base+"/pets/{id}") || !strings.Contains(out.String(), "[HTTP SERVER] get /pets/7 200") {
		t.Errorf("log %q", out.String())
	}
}

func TestServeDynamicSeed(t *testing.T) {
	base, _ := startServe(t, "-d", "--seed", "abc", "--cors=false", "--json-schema-faker-fillProperties=false", "-m")
	_, h, a := fetch(t, base+"/pets/7")
	_, _, b := fetch(t, base+"/pets/7")
	if a != b || a == `{"id":0,"name":"Rex"}` || h.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("%s / %s %v", a, b, h)
	}
}

func TestRunErrors(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	for _, args := range [][]string{nil, {"nope"}, {"serve"}, {"serve", "a", "b"}, {"serve", "--json-schema-faker-fillProperties=maybe", "x"},
		{"serve", "/does/not/exist.yaml"}, {"serve", "--bogus", "x"}} {
		if err := run(ctx, args, &out, &out); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	out.Reset()
	if err := run(ctx, []string{"version"}, &out, &out); err != nil || strings.TrimSpace(out.String()) != version {
		t.Errorf("version: %v %q", err, out.String())
	}
	if err := run(ctx, []string{"help"}, &out, &out); err != nil {
		t.Error(err)
	}
}

func TestOAuth2Command(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"oauth2", "-a", "127.0.0.1", "-p", "0"}, &out, io.Discard) }()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(out.String(), "OAuth 2 issuer is http://localhost:") {
		if time.Now().After(deadline) {
			t.Fatalf("output %q", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(out.String(), "Generated new RSA key with kid") {
		t.Error(out.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	var help bytes.Buffer
	if err := run(context.Background(), []string{"oauth2", "--help"}, &help, io.Discard); err != nil || !strings.HasPrefix(help.String(), "Usage: oauth2-mock-server") {
		t.Error(err, help.String())
	}
	if err := run(context.Background(), []string{"oauth2", "-p", "x"}, &help, io.Discard); err == nil || err.Error() != "Invalid port number." {
		t.Error(err)
	}
}

func TestToxiproxyCommand(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	config := filepath.Join(t.TempDir(), "proxies.json")
	if err := os.WriteFile(config, []byte(`[{"name":"web","listen":"127.0.0.1:0","upstream":"127.0.0.1:1"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOG_LEVEL", "info")
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"toxiproxy", "-host", "127.0.0.1", "-port", port, "-config", config}, &out, io.Discard)
	}()
	var body string
	for i := 0; i < 200; i++ {
		resp, err := http.Get("http://127.0.0.1:" + port + "/proxies")
		if err == nil {
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			body = string(b)
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(body, `"name":"web"`) || !strings.Contains(out.String(), `"message":"Starting Toxiproxy"`) {
		t.Errorf("%s\n%s", body, out.String())
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
	var v bytes.Buffer
	if err := run(context.Background(), []string{"toxiproxy", "-version"}, &v, io.Discard); err != nil || v.String() != "toxiproxy-server version 2.13.0\n" {
		t.Error(err, v.String())
	}
	if err := run(context.Background(), []string{"toxiproxy", "-nope"}, &v, io.Discard); err == nil {
		t.Error("unknown flag")
	}
	t.Setenv("LOG_LEVEL", "loud")
	ctx, cancel = context.WithCancel(context.Background())
	out = syncBuffer{}
	go func() { done <- run(ctx, []string{"toxiproxy", "-host", "127.0.0.1", "-port", "0"}, &out, io.Discard) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(out.String(), `unknown LOG_LEVEL value: \"loud\"`) {
		t.Error(out.String())
	}
}

func TestOpenAICommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"openai", "-p", "0"}, &out, io.Discard) }()
	var base string
	for deadline := time.Now().Add(2 * time.Minute); base == "" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "mock is listening on "); ok {
			base, _, _ = strings.Cut(rest, "\n")
		}
	}
	if base == "" {
		t.Fatal(out.String())
	}
	req, _ := http.NewRequest("GET", base+"/models", nil)
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Error(resp.StatusCode)
	}
	cancel()
	<-done
	if err := run(context.Background(), []string{"openai", "doc.yaml"}, io.Discard, io.Discard); err == nil {
		t.Error("document")
	}
	if err := run(context.Background(), []string{"openai", "--nope"}, io.Discard, io.Discard); err == nil {
		t.Error("flag")
	}
}

func TestClickGuardCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"clickguard", "-p", "0", "--signing-secret", "tbs_x", "--site-key", "tbk_mine", "--rate-limits"}, &out, io.Discard)
	}()
	var base string
	for deadline := time.Now().Add(2 * time.Minute); base == "" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "mock is listening on "); ok {
			base, _, _ = strings.Cut(rest, "\n")
		}
	}
	if base == "" {
		t.Fatal(out.String())
	}
	if !strings.Contains(out.String(), "/api/public/v1/bookings/{booking_id}/cancel") {
		t.Error(out.String())
	}
	for key, want := range map[string]int{"tbk_mine": 200, "tbk_other": 401} {
		req, _ := http.NewRequest("GET", base+"/api/public/v1/booking/options", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Error(key, resp.StatusCode)
		}
	}
	cancel()
	<-done
	if err := run(context.Background(), []string{"clickguard", "doc.yaml"}, io.Discard, io.Discard); err == nil {
		t.Error("document")
	}
	if err := run(context.Background(), []string{"clickguard", "--nope"}, io.Discard, io.Discard); err == nil {
		t.Error("flag")
	}
}

func TestGitHubCommand(t *testing.T) {
	if err := run(context.Background(), []string{"github", "--nope"}, io.Discard, io.Discard); err == nil {
		t.Error("flag")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"github", "--port", "0"}, &out, io.Discard) }()
	for i := 0; i < 500 && !strings.Contains(out.String(), "http://localhost:"); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil || !strings.Contains(out.String(), "http://localhost:") {
		t.Error(err, out.String())
	}
}

func TestGoogleCommand(t *testing.T) {
	if err := run(context.Background(), []string{"google"}, io.Discard, io.Discard); err == nil {
		t.Error("no API")
	}
	if err := run(context.Background(), []string{"google", "nope:v1"}, io.Discard, io.Discard); err == nil {
		t.Error("unknown API")
	}
	if err := run(context.Background(), []string{"google", "--nope"}, io.Discard, io.Discard); err == nil {
		t.Error("flag")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"google", "-p", "0", "--prism-errors", "drive:v3"}, &out, io.Discard)
	}()
	var base string
	for deadline := time.Now().Add(2 * time.Minute); base == "" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "mock is listening on "); ok {
			base, _, _ = strings.Cut(rest, "\n")
		}
	}
	if base == "" {
		t.Fatal(out.String())
	}
	if !strings.Contains(out.String(), "/drive/v3/files") {
		t.Error("operations are not listed with the service path")
	}
	resp, err := http.Get(base + "/drive/v3/about")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 401 || !strings.Contains(string(body), "prism/errors") {
		t.Error(resp.StatusCode, string(body))
	}
	cancel()
	<-done
}

func TestGoogleSignInCommand(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var out syncBuffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"google", "-p", "0", "signin"}, &out, io.Discard) }()
	var base string
	for deadline := time.Now().Add(2 * time.Minute); base == "" && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		if _, rest, ok := strings.Cut(out.String(), "mock is listening on "); ok {
			base, _, _ = strings.Cut(rest, "\n")
		}
	}
	if base == "" {
		t.Fatal(out.String())
	}
	resp, err := http.Get(base + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"token_endpoint": "`+base+`/token"`) {
		t.Error(resp.StatusCode, string(body))
	}
	cancel()
	<-done
	if err := run(context.Background(), []string{"google", "-p", "-1", "signin"}, io.Discard, io.Discard); err == nil {
		t.Error("bad port")
	}
}
