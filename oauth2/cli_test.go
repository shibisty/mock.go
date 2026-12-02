package oauth2

// Port of test/cli.test.ts.

import (
	"bytes"
	"regexp"
	"testing"
)

func execCLI(t *testing.T, args ...string) (*Server, string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	srv, err := CLI(args, &out, &errOut)
	if srv != nil {
		t.Cleanup(func() { _ = srv.Stop() })
	}
	return srv, out.String(), errOut.String(), err
}

func TestCLI(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		srv, out, _, err := execCLI(t, arg)
		if srv != nil || err != nil || !regexp.MustCompile(`^Usage: oauth2-mock-server \[options\]`).MatchString(out) {
			t.Errorf("%s: %q %v", arg, out, err)
		}
	}
	for _, arg := range []string{"-unknown", "--unknown", "123", " "} {
		srv, out, errOut, err := execCLI(t, arg)
		if srv != nil || err == nil || out != "" || errOut != "Unrecognized option '"+arg+"'.\n" {
			t.Errorf("%q: %q %q", arg, out, errOut)
		}
	}
	for _, addr := range []string{"0.0.0.0", "localhost", "127.0.0.1"} {
		srv, out, errOut, err := execCLI(t, "-a", addr, "-p", "0")
		if srv == nil || err != nil || errOut != "" ||
			!regexp.MustCompile(`(?m)^OAuth 2 server listening on http://.+?:\d+$`).MatchString(out) ||
			!regexp.MustCompile(`(?m)^OAuth 2 issuer is http://localhost:\d+$`).MatchString(out) {
			t.Errorf("%s: %q %q %v", addr, out, errOut, err)
		}
	}
	for _, port := range []string{"not-a-number", "-1", "65536"} {
		_, out, errOut, err := execCLI(t, "-p", port)
		if err == nil || out != "" || errOut != "Invalid port number.\n" {
			t.Errorf("%s: %q", port, errOut)
		}
	}
	srv, out, _, err := execCLI(t, "--jwk", "../testdata/oauth2/keys/test-rs256-key.json", "--jwk", "../testdata/oauth2/keys/test-es256-key.json",
		"--jwk", "../testdata/oauth2/keys/test-eddsa-key.json", "-p", "0")
	if err != nil {
		t.Fatal(err)
	}
	for _, kid := range []string{"test-rs256-key", "test-es256-key", "test-eddsa-key"} {
		if !regexp.MustCompile(`(?m)^Added key with kid "` + kid + `"$`).MatchString(out) {
			t.Errorf("%q", out)
		}
		if _, ok := srv.Issuer().Keys().Get(kid); !ok {
			t.Error(kid)
		}
	}

	var saved string
	writeFile = func(name string, _ []byte) error { saved = name; return nil }
	defer func() { writeFile = defaultWriteFile }()
	srv, out, _, err = execCLI(t, "--save-jwk", "-p", "0")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := srv.Issuer().Keys().Get("")
	if saved != key.Kid()+".json" || !regexp.MustCompile(`(?m)^Generated new RSA key with kid "[\w-]+"$`).MatchString(out) ||
		!regexp.MustCompile(`(?m)^JSON web key written to file "[\w-]+\.json"\.$`).MatchString(out) {
		t.Errorf("%q %q", saved, out)
	}
	_, out, _, err = execCLI(t, "--issuer-url-trailing-slash", "-p", "0")
	if err != nil || !regexp.MustCompile(`(?m)^OAuth 2 issuer is http://localhost:\d+/$`).MatchString(out) {
		t.Errorf("%q %v", out, err)
	}
	for _, args := range [][]string{{"-a"}, {"--jwk", "missing.json"}, {"-k", "k"}} {
		if _, _, _, err := execCLI(t, args...); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
	if _, err := shift(&[]string{}); err == nil {
		t.Error("shift")
	}
}

var defaultWriteFile = writeFile
