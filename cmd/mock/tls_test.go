package main

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mock/tlscert"
)

func tlsGet(t *testing.T, ca *tlscert.CA, url string) (int, string) {
	t.Helper()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.Pool()}}}
	res, err := client.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func TestHTTPS(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CAROOT", root)
	t.Setenv("TRUST_STORES", "system")
	dir := t.TempDir()
	doc := filepath.Join(dir, "pets.yaml")
	if err := os.WriteFile(doc, []byte(petstore), 0o644); err != nil {
		t.Fatal(err)
	}
	// serve --https: a certificate from the local CA (created on first use).
	base, out := startCommand(t, "serve", "-p", "0", "--https", doc)
	if !strings.HasPrefix(base, "https://127.0.0.1:") {
		t.Fatal(base)
	}
	if !strings.Contains(out.String(), "the local CA is not trusted on this machine") {
		t.Errorf("no note about trust: %s", out.String())
	}
	ca, err := tlscert.Load(root, tlscert.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if code, body := tlsGet(t, ca, base+"/pets/1"); code != 200 || !strings.Contains(body, "Rex") {
		t.Fatalf("%d %s", code, body)
	}
	// By name too: the certificate is for localhost, 127.0.0.1 and ::1.
	if code, _ := tlsGet(t, ca, strings.Replace(base, "127.0.0.1", "localhost", 1)+"/pets/1"); code != 200 {
		t.Fatal(code)
	}

	// postman --cert/--key: a certificate of one's own.
	c, err := ca.Issue([]string{"localhost", "127.0.0.1"}, tlscert.Options{})
	if err != nil {
		t.Fatal(err)
	}
	keyPEM, _ := c.KeyPEM()
	certFile, keyFile := filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	_ = os.WriteFile(certFile, c.CertPEM(), 0o644)
	_ = os.WriteFile(keyFile, keyPEM, 0o600)
	coll := filepath.Join(dir, "c.json")
	_ = os.WriteFile(coll, []byte(`{"info":{"name":"c"},"item":[{"name":"x","request":{"url":"http://h/x"},"response":[{"name":"ok","code":200,"body":"tls"}]}]}`), 0o644)
	base, _ = startCommand(t, "postman", "-p", "0", "--cert", certFile, "--key", keyFile, coll)
	if code, body := tlsGet(t, ca, base+"/x"); code != 200 || body != "tls" {
		t.Fatalf("%d %s", code, body)
	}

	// Errors.
	for _, args := range [][]string{
		{"serve", "-p", "0", "--cert", certFile, doc},
		{"serve", "-p", "0", "--cert", "/nope.pem", "--key", "/nope.pem", doc},
		{"openai", "-p", "0", "--cert", certFile},
	} {
		if err := run(context.Background(), args, io.Discard, io.Discard); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	t.Setenv("CAROOT", filepath.Join(certFile, "under-a-file"))
	if err := run(context.Background(), []string{"serve", "-p", "0", "--https", doc}, io.Discard, io.Discard); err == nil {
		t.Error("a CAROOT under a file")
	}
}

func TestCertCommandMisc(t *testing.T) {
	if (&certFatal{msg: "x"}).Error() != "x" {
		t.Fatal("Error")
	}
	t.Setenv("CAROOT", t.TempDir())
	if code, out, _ := runCertStep([]string{"-version"}); code != 0 || strings.TrimSpace(out) != version {
		t.Fatal(out)
	}
}
