package tlscert

import (
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"strings"
	"testing"
)

// TestWithTrustSettings edits trust settings shaped like `security trust-settings-export`.
func TestWithTrustSettings(t *testing.T) {
	subject := pkix.Name{CommonName: "mkcert test"}.ToRDNSequence()
	der, _ := asn1.Marshal(subject)
	data := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>trustList</key>
	<dict>
		<key>ABCDEF</key>
		<dict>
			<key>issuerName</key>
			<data>` + b64(der) + `</data>
			<key>trustSettings</key>
			<array/>
		</dict>
		<key>OTHER</key>
		<dict>
			<key>modDate</key>
			<date>2020-01-01T00:00:00Z</date>
		</dict>
	</dict>
	<key>trustVersion</key>
	<integer>1</integer>
</dict>
</plist>`)
	out, err := withTrustSettings(data, subject)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "sslServer") || !strings.Contains(string(out), "basicX509") {
		t.Fatal(string(out))
	}
	if _, err := withTrustSettings([]byte("junk"), subject); err == nil {
		t.Fatal("junk")
	}
	v2 := strings.Replace(string(data), "<integer>1</integer>", "<integer>2</integer>", 1)
	if _, err := withTrustSettings([]byte(v2), subject); err == nil {
		t.Fatal("version 2")
	}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
