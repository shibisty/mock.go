// Command certinfo prints the internal/certinfo summary of files as JSON, for the mkcert
// recordings: certinfo <CA certificate> <file>...
package main

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"

	"mock/internal/certinfo"
)

func main() {
	var ca *x509.Certificate
	if data, err := os.ReadFile(os.Args[1]); err == nil {
		if b, _ := pem.Decode(data); b != nil {
			ca, _ = x509.ParseCertificate(b.Bytes)
		}
	}
	out := map[string]certinfo.Summary{}
	for _, f := range os.Args[2:] {
		data, err := os.ReadFile(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		out[f] = certinfo.Describe(data, ca)
	}
	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		os.Exit(1)
	}
}
