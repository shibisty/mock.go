package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mock/postman"
)

func startCommand(t *testing.T, args ...string) (string, *syncBuffer) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() { done <- run(ctx, args, out, io.Discard) }()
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

func TestConvertAndPostmanCommands(t *testing.T) {
	dir := t.TempDir()
	doc := filepath.Join(dir, "pets.yaml")
	if err := os.WriteFile(doc, []byte(petstore), 0o644); err != nil {
		t.Fatal(err)
	}
	coll := filepath.Join(dir, "pets.postman_collection.json")
	var stderr bytes.Buffer
	if err := run(context.Background(), []string{"convert", doc, "--seed", "x", "-o", coll, "--parameters-resolution", "Example",
		"--optional-parameters=false", "--include-deprecated=false", "--auth-in-examples=false"}, io.Discard, &stderr); err != nil {
		t.Fatal(err, stderr.String())
	}
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"convert", "--seed", "x", "--parameters-resolution", "Example",
		"--optional-parameters=false", "--include-deprecated=false", "--auth-in-examples=false", doc}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	written, _ := os.ReadFile(coll)
	if !bytes.Equal(written, stdout.Bytes()) {
		t.Fatal("-o and standard output differ")
	}
	c, err := postman.Parse(written)
	if err != nil || c.Name() != "pets" {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "env.json")
	if err := os.WriteFile(env, []byte(`{"values":[{"key":"baseUrl","value":"http://localhost","enabled":true}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	base, out := startCommand(t, "postman", "-p", "0", coll, "-e", env, "--seed", "s", "--match-headers", "X-A, ,X-B", "--delay", "1ms")
	status, h, body := fetch(t, base+"/pets/7")
	if status != 200 || body != "{\n  \"id\": 9935,\n  \"name\": \"Rex\"\n}" || h.Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("%d %v %q", status, h, body)
	}
	if status, _, body = fetch(t, base+"/nothing/here/at/all"); status != 404 || !strings.Contains(body, "mockRequestNotFoundError") {
		t.Errorf("%d %s", status, body)
	}
	if !strings.Contains(out.String(), "GET /pets/7435 → 200 ok") || !strings.Contains(out.String(), "[HTTP SERVER] get /pets/7 200") {
		t.Errorf("log %q", out.String())
	}
}

func TestConvertPresets(t *testing.T) {
	for _, src := range []string{"google:oauth2:v2"} {
		var out bytes.Buffer
		if err := run(context.Background(), []string{"convert", src}, &out, io.Discard); err != nil {
			t.Fatal(src, err)
		}
		if c, err := postman.Parse(out.Bytes()); err != nil || c.Name() == "" {
			t.Fatal(src, err)
		}
	}
	for _, src := range []string{"openai", "clickguard", "stripe", "stripe:beta"} {
		if doc, err := presetDocument(context.Background(), src); err != nil || len(doc) < 1000 {
			t.Fatal(src, err)
		}
	}
}

func TestPostmanCommandErrors(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{}`), 0o644)
	good := filepath.Join(dir, "good.json")
	_ = os.WriteFile(good, []byte(`{"info":{"name":"g"},"item":[]}`), 0o644)
	ctx := context.Background()
	for _, args := range [][]string{
		{"postman"}, {"postman", "a", "b"}, {"postman", "--bogus"}, {"postman", "/does/not/exist.json"}, {"postman", bad},
		{"postman", good, "-e", "/does/not/exist.json"}, {"postman", good, "-e", bad}, {"postman", good, "-p", "-1"},
		{"convert"}, {"convert", "--bogus"}, {"convert", "a", "b"}, {"convert", "/does/not/exist.yaml"}, {"convert", bad},
		{"convert", "--folder-strategy", "x", good}, {"convert", "google:nope:v0"},
		{"convert", "-o", filepath.Join(dir, "missing", "x.json"), "google:oauth2:v2"},
	} {
		if err := run(ctx, args, io.Discard, io.Discard); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}
