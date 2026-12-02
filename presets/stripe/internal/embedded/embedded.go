// Package embedded holds stripe-mock's bundled OpenAPI specifications, fixtures and TLS
// certificate. The specifications are stored gzipped and inflated on first use.
package embedded

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"sync"
)

//go:embed cert/key.pem
var CertKey []byte

//go:embed cert/cert.pem
var CertCert []byte

//go:embed openapi/fixtures3.json
var OpenAPIFixtures []byte

//go:embed openapi/spec3.json.gz
var openAPISpecGz []byte

//go:embed openapi/fixtures3.beta.json
var BetaOpenAPIFixtures []byte

//go:embed openapi/spec3.beta.sdk.json.gz
var betaOpenAPISpecGz []byte

func gunzip(b []byte) func() []byte {
	return sync.OnceValue(func() []byte {
		r, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			panic(err)
		}
		out, err := io.ReadAll(r)
		if err != nil {
			panic(err)
		}
		return out
	})
}

// OpenAPISpec is the bundled spec3.json.
var OpenAPISpec = gunzip(openAPISpecGz)

// BetaOpenAPISpec is the bundled spec3.beta.sdk.json.
var BetaOpenAPISpec = gunzip(betaOpenAPISpecGz)
