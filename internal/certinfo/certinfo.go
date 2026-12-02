// Package certinfo summarizes certificates and keys the way the mkcert recordings compare
// them: everything but the random parts (keys, serial numbers, signatures) and the clock.
package certinfo

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"sort"
	"strings"
	"time"

	pkcs12 "software.sslmate.com/src/go-pkcs12"
)

// Summary describes the contents of a PEM or PKCS #12 file.
type Summary struct {
	Blocks []Block `json:"blocks,omitempty"`
	Error  string  `json:"error,omitempty"`
}

// Block is one certificate or key.
type Block struct {
	Type string `json:"type"`
	// Certificates.
	Subject       string   `json:"subject,omitempty"`
	Issuer        string   `json:"issuer,omitempty"`
	ValidityDays  int      `json:"validityDays,omitempty"`
	KeyUsage      int      `json:"keyUsage,omitempty"`
	ExtKeyUsage   []int    `json:"extKeyUsage,omitempty"`
	IsCA          bool     `json:"isCA,omitempty"`
	BasicValid    bool     `json:"basicConstraintsValid,omitempty"`
	MaxPathLen    int      `json:"maxPathLen,omitempty"`
	MaxPathLen0   bool     `json:"maxPathLenZero,omitempty"`
	SubjectKeyID  bool     `json:"subjectKeyId,omitempty"`
	AuthorityKey  bool     `json:"authorityKeyId,omitempty"`
	SignatureAlg  string   `json:"signatureAlgorithm,omitempty"`
	SerialBits    int      `json:"serialBits,omitempty"`
	DNSNames      []string `json:"dnsNames,omitempty"`
	IPs           []string `json:"ips,omitempty"`
	Emails        []string `json:"emails,omitempty"`
	URIs          []string `json:"uris,omitempty"`
	Extensions    []string `json:"extensions,omitempty"`
	PublicKey     string   `json:"publicKey,omitempty"`
	PrivateKey    string   `json:"privateKey,omitempty"`
	SignedByCA    *bool    `json:"signedByCA,omitempty"`
	SKIDMatchesCA *bool    `json:"skidIsSha1OfKey,omitempty"`
}

// name writes a distinguished name with the user-and-host part of mkcert's names replaced by
// <user>, so recordings from other machines compare.
func name(n interface{ String() string }) string {
	s := n.String()
	// "OU=user@host (Full Name),O=mkcert development CA,CN=mkcert user@host"
	var parts []string
	for _, p := range splitRDN(s) {
		switch {
		case strings.HasPrefix(p, "OU=") && strings.Contains(p, "@"):
			p = "OU=<user>"
		case strings.HasPrefix(p, "CN=mkcert ") && strings.Contains(p, "@"):
			p = "CN=mkcert <user>"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ",")
}

// splitRDN splits a pkix.Name string at unescaped commas.
func splitRDN(s string) []string {
	var out []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			cur.WriteByte(s[i])
			cur.WriteByte(s[i+1])
			i++
			continue
		}
		if s[i] == ',' {
			out = append(out, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(s[i])
	}
	return append(out, cur.String())
}

func keyString(k any) string {
	switch k := k.(type) {
	case *rsa.PublicKey:
		return fmt.Sprintf("RSA-%d", k.N.BitLen())
	case *rsa.PrivateKey:
		return fmt.Sprintf("RSA-%d", k.N.BitLen())
	case *ecdsa.PublicKey:
		return "ECDSA-" + k.Curve.Params().Name
	case *ecdsa.PrivateKey:
		return "ECDSA-" + k.Curve.Params().Name
	case ed25519.PublicKey, ed25519.PrivateKey:
		return "Ed25519"
	}
	return fmt.Sprintf("%T", k)
}

func cert(c *x509.Certificate, ca *x509.Certificate) Block {
	b := Block{
		Type:         "CERTIFICATE",
		Subject:      name(c.Subject),
		Issuer:       name(c.Issuer),
		ValidityDays: int(c.NotAfter.Sub(c.NotBefore).Round(24*time.Hour) / (24 * time.Hour)),
		KeyUsage:     int(c.KeyUsage),
		IsCA:         c.IsCA,
		BasicValid:   c.BasicConstraintsValid,
		MaxPathLen:   c.MaxPathLen,
		MaxPathLen0:  c.MaxPathLenZero,
		SubjectKeyID: len(c.SubjectKeyId) > 0,
		AuthorityKey: len(c.AuthorityKeyId) > 0,
		SignatureAlg: c.SignatureAlgorithm.String(),
		SerialBits:   (c.SerialNumber.BitLen() + 7) / 8 * 8,
		DNSNames:     c.DNSNames,
		Emails:       c.EmailAddresses,
		PublicKey:    keyString(c.PublicKey),
	}
	// Serial numbers are random below 2^128: compare the size class only.
	if b.SerialBits > 0 {
		b.SerialBits = 128
	}
	for _, u := range c.ExtKeyUsage {
		b.ExtKeyUsage = append(b.ExtKeyUsage, int(u))
	}
	for _, ip := range c.IPAddresses {
		b.IPs = append(b.IPs, ip.String())
	}
	for _, u := range c.URIs {
		b.URIs = append(b.URIs, u.String())
	}
	for _, e := range c.Extensions {
		b.Extensions = append(b.Extensions, e.Id.String()+critical(e.Critical))
	}
	sort.Strings(b.Extensions)
	if ca != nil {
		ok := c.CheckSignatureFrom(ca) == nil
		b.SignedByCA = &ok
	}
	if c.IsCA {
		spki, err := x509.MarshalPKIXPublicKey(c.PublicKey)
		if err == nil {
			ok := skidOf(spki) == hex.EncodeToString(c.SubjectKeyId)
			b.SKIDMatchesCA = &ok
		}
	}
	return b
}

func critical(c bool) string {
	if c {
		return "!"
	}
	return ""
}

// Describe summarizes a file: PEM blocks, or a PKCS #12 bundle with the password changeit.
// ca, when not nil, is the CA certificates are checked against.
func Describe(data []byte, ca *x509.Certificate) Summary {
	var s Summary
	rest := data
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		switch block.Type {
		case "CERTIFICATE":
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				s.Blocks = append(s.Blocks, Block{Type: block.Type + " (unparsable)"})
				continue
			}
			s.Blocks = append(s.Blocks, cert(c, ca))
		case "PRIVATE KEY":
			k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
			if err != nil {
				s.Blocks = append(s.Blocks, Block{Type: block.Type + " (unparsable)"})
				continue
			}
			s.Blocks = append(s.Blocks, Block{Type: block.Type, PrivateKey: keyString(k)})
		default:
			s.Blocks = append(s.Blocks, Block{Type: block.Type})
		}
	}
	if len(s.Blocks) > 0 {
		return s
	}
	key, leaf, cas, err := pkcs12.DecodeChain(data, "changeit")
	if err != nil {
		s.Error = "not PEM or PKCS #12"
		return s
	}
	s.Blocks = append(s.Blocks, Block{Type: "PKCS12 KEY", PrivateKey: keyString(key)}, cert(leaf, ca))
	for _, c := range cas {
		b := cert(c, nil)
		b.Type = "PKCS12 CA CERTIFICATE"
		s.Blocks = append(s.Blocks, b)
	}
	return s
}
