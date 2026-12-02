package tlscert

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerCertificates(t *testing.T) {
	root := t.TempDir()
	var log bytes.Buffer
	ca, err := Load(root, LoadOptions{Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	if log.String() != "Created a new local CA 💥\n" {
		t.Fatalf("%q", log.String())
	}
	if !strings.HasPrefix(ca.UniqueName(), "mkcert development CA ") || !bytes.HasPrefix(ca.CertPEM(), []byte("-----BEGIN CERTIFICATE-----")) {
		t.Fatal("CA")
	}
	// Loading again reads the same CA.
	again, err := Load(root, LoadOptions{})
	if err != nil || !again.Cert.Equal(ca.Cert) {
		t.Fatal("reload", err)
	}

	cfg, err := ca.ServerConfig(ServerHosts("0.0.0.0")...)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "secure")
	}))
	srv.TLS = cfg
	srv.StartTLS()
	defer srv.Close()
	// A client that trusts the CA reaches the server by name and by address.
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: ca.Pool()}}}
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	for _, host := range []string{"localhost", "127.0.0.1"} {
		res, err := client.Get("https://" + net.JoinHostPort(host, port))
		if err != nil {
			t.Fatal(host, err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != "secure" {
			t.Fatal(string(b))
		}
	}
	// One that does not, fails.
	if _, err := http.Get(srv.URL); err == nil {
		t.Fatal("an untrusting client connected")
	}
}

func TestServerHosts(t *testing.T) {
	if got := ServerHosts("192.168.1.5"); strings.Join(got, " ") != "localhost 127.0.0.1 ::1 192.168.1.5" {
		t.Fatal(got)
	}
	for _, h := range []string{"", "localhost", "::", "0.0.0.0", "::1", "127.0.0.1"} {
		if len(ServerHosts(h)) != 3 {
			t.Fatal(h)
		}
	}
}

func TestIssue(t *testing.T) {
	ca, err := Load(t.TempDir(), LoadOptions{ECDSA: true})
	if err != nil {
		t.Fatal(err)
	}
	c, err := ca.Issue([]string{"a.example", "10.0.0.1", "me@example.org", "https://u.example"}, Options{ECDSA: true, Client: true, PKCS12: true})
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(c.DER)
	if err != nil {
		t.Fatal(err)
	}
	if leaf.Subject.CommonName != "a.example" || len(leaf.ExtKeyUsage) != 3 || len(leaf.URIs) != 1 {
		t.Fatalf("%+v", leaf.ExtKeyUsage)
	}
	if _, err := c.PKCS12(); err != nil {
		t.Fatal(err)
	}
	if pair := c.TLS(); len(pair.Certificate) != 2 {
		t.Fatal("chain")
	}
	if _, err := ca.Issue(nil, Options{}); err == nil {
		t.Fatal("issued for no hosts")
	}
	keyless := &CA{Cert: ca.Cert}
	if _, err := keyless.Issue([]string{"x"}, Options{}); err == nil {
		t.Fatal("keyless issue")
	}
	if _, err := keyless.ServerConfig("x"); err == nil {
		t.Fatal("keyless server config")
	}
	if _, err := keyless.IssueCSR(nil, false); err == nil {
		t.Fatal("keyless CSR")
	}
	bad := &Certificate{DER: []byte("x"), ca: ca}
	if _, err := bad.PKCS12(); err == nil {
		t.Fatal("PKCS12 of junk")
	}
	if _, err := (&Certificate{Key: "not a key"}).KeyPEM(); err == nil {
		t.Fatal("KeyPEM of junk")
	}
}

func TestLoadErrors(t *testing.T) {
	if _, err := Load("", LoadOptions{}); err == nil {
		t.Fatal("no root")
	}
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(filepath.Join(file, "sub"), LoadOptions{}); err == nil {
		t.Fatal("root under a file")
	}
	// A CA certificate that is not one, and a key that is not one.
	root := t.TempDir()
	block := []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")
	if err := os.WriteFile(filepath.Join(root, RootName), block, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "failed to parse the CA certificate") {
		t.Fatal(err)
	}
	ca, _ := Load(t.TempDir(), LoadOptions{})
	if err := os.WriteFile(filepath.Join(root, RootName), ca.CertPEM(), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, RootKeyName), []byte("-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, LoadOptions{}); err == nil || !strings.Contains(err.Error(), "failed to parse the CA key") {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, RootKeyName), 0o000); err == nil && os.Getuid() != 0 {
		if _, err := Load(root, LoadOptions{}); err == nil {
			t.Fatal("unreadable key")
		}
	}
	// A CAROOT that cannot be written.
	if os.Getuid() != 0 {
		ro := t.TempDir()
		if err := os.Chmod(ro, 0o500); err == nil {
			if _, err := Load(ro, LoadOptions{}); err == nil {
				t.Fatal("wrote into a read-only CAROOT")
			}
			_ = os.Chmod(ro, 0o700)
		}
	}
}

func TestDefaultRoot(t *testing.T) {
	t.Setenv("CAROOT", "/x/y")
	if DefaultRoot() != "/x/y" {
		t.Fatal(DefaultRoot())
	}
	t.Setenv("CAROOT", "")
	t.Setenv("XDG_DATA_HOME", "/data")
	t.Setenv("HOME", "/home/u")
	t.Setenv("LocalAppData", `C:\Users\u\AppData\Local`)
	want := map[string]string{"windows": filepath.Join(`C:\Users\u\AppData\Local`, "mkcert"), "linux": "/data/mkcert", "darwin": "/data/mkcert"}
	if w, ok := want[goos()]; ok && goos() != "windows" && DefaultRoot() != w {
		t.Fatal(DefaultRoot())
	}
	t.Setenv("XDG_DATA_HOME", "")
	if goos() == "linux" && DefaultRoot() != "/home/u/.local/share/mkcert" {
		t.Fatal(DefaultRoot())
	}
	if goos() == "darwin" && DefaultRoot() != "/home/u/Library/Application Support/mkcert" {
		t.Fatal(DefaultRoot())
	}
	t.Setenv("HOME", "")
	if goos() != "windows" && DefaultRoot() != "" {
		t.Fatal(DefaultRoot())
	}
}

func TestNormalizeHostsAndNames(t *testing.T) {
	got, err := NormalizeHosts([]string{"Bücher.example", "1.2.3.4", "a@b.example", "https://x.example"})
	if err != nil || got[0] != "xn--Bcher-kva.example" {
		t.Fatal(got, err)
	}
	if _, err := NormalizeHosts([]string{"a b"}); err == nil {
		t.Fatal("space")
	}
	c, k, p := FileNames([]string{"*.example", "b"}, true)
	if c != "./_wildcard.example+1-client.pem" || k != "./_wildcard.example+1-client-key.pem" || p != "./_wildcard.example+1-client.p12" {
		t.Fatal(c, k, p)
	}
	msg := HostsMessage([]string{"*.example", "*.a.example"})
	if !strings.Contains(msg, "second-level wildcards") || !strings.Contains(msg, "a.b.example") {
		t.Fatal(msg)
	}
}

func TestTrustNotesAndStores(t *testing.T) {
	ca, err := Load(t.TempDir(), LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("TRUST_STORES", "system")
	notes, err := ca.TrustNotes("mock cert -install")
	if err != nil || len(notes) != 2 || ca.Trusted() {
		t.Fatal(notes, err)
	}
	t.Setenv("TRUST_STORES", "nope")
	if notes, _ := ca.TrustNotes("x"); len(notes) != 0 {
		t.Fatal(notes)
	}
	var log bytes.Buffer
	ca.Log = &log
	if err := ca.Install("x"); err != nil || log.String() != "\n" {
		t.Fatalf("%q %v", log.String(), err)
	}
	if err := ca.Uninstall("x"); err != nil {
		t.Fatal(err)
	}
	// A keytool that fails.
	t.Setenv("TRUST_STORES", "java")
	java := t.TempDir()
	t.Setenv("JAVA_HOME", java)
	if err := os.MkdirAll(filepath.Join(java, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if goos() != "windows" {
		if err := os.WriteFile(filepath.Join(java, "bin", "keytool"), []byte("#!/bin/sh\necho broken\nexit 3\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := ca.TrustNotes("x"); err == nil || !strings.Contains(err.Error(), `failed to execute "keytool -list"`) {
			t.Fatal(err)
		}
		if err := ca.Install("x"); err == nil {
			t.Fatal("install with a broken keytool")
		}
		if err := ca.Uninstall("x"); err == nil {
			t.Fatal("uninstall with a broken keytool")
		}
	}
	if !strings.Contains((&cmdError{cmd: "c", err: io.EOF, out: []byte("o")}).Error(), `"c": EOF`) || cmdErr(nil, "", nil) != nil {
		t.Fatal("cmdError")
	}
}
