// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

// Package tlscert makes locally-trusted development certificates for HTTPS mocks: a port of
// mkcert v1.4.4 (https://github.com/FiloSottile/mkcert).
//
// A local certificate authority lives in a directory (CAROOT: rootCA.pem and
// rootCA-key.pem); Load creates it on first use. The CA issues certificates for host names,
// IP addresses, e-mail addresses and URIs, and Install adds it to the system trust store, to
// Firefox/Chrome's NSS databases and to Java's cacerts, so the certificates it issues are
// trusted on this machine. The layout and the certificates are mkcert's: a CA made by
// mkcert works here and the other way round, and DefaultRoot is mkcert's default location.
package tlscert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/mail"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/idna"
	pkcs12 "software.sslmate.com/src/go-pkcs12"
)

// The CA's file names in CAROOT.
const (
	RootName    = "rootCA.pem"
	RootKeyName = "rootCA-key.pem"
)

var userAndHostname = func() string {
	var s string
	u, err := user.Current()
	if err == nil {
		s = u.Username + "@"
	}
	if h, err := os.Hostname(); err == nil {
		s += h
	}
	if err == nil && u.Name != "" && u.Name != u.Username {
		s += " (" + u.Name + ")"
	}
	return s
}()

// DefaultRoot is mkcert's CA location: $CAROOT, or "mkcert" in the user's data directory
// (%LocalAppData% on Windows, ~/Library/Application Support on macOS, $XDG_DATA_HOME or
// ~/.local/share elsewhere). It is "" when there is no such directory.
func DefaultRoot() string {
	if env := os.Getenv("CAROOT"); env != "" {
		return env
	}

	var dir string
	switch {
	case runtime.GOOS == "windows":
		dir = os.Getenv("LocalAppData")
	case os.Getenv("XDG_DATA_HOME") != "":
		dir = os.Getenv("XDG_DATA_HOME")
	case runtime.GOOS == "darwin":
		dir = os.Getenv("HOME")
		if dir == "" {
			return ""
		}
		dir = filepath.Join(dir, "Library", "Application Support")
	default: // Unix
		dir = os.Getenv("HOME")
		if dir == "" {
			return ""
		}
		dir = filepath.Join(dir, ".local", "share")
	}
	return filepath.Join(dir, "mkcert")
}

// CA is a local certificate authority.
type CA struct {
	// Root is the CA's directory (CAROOT).
	Root string
	// Cert is the CA certificate.
	Cert *x509.Certificate
	// Key is the CA key; nil in keyless mode (rootCA-key.pem missing), where the CA can only
	// be installed.
	Key crypto.PrivateKey
	// Log receives mkcert's messages (nil: none).
	Log io.Writer

	// The system cert pool is only loaded once. After installing the root, checks
	// will keep failing until the next execution.
	ignoreCheckFailure bool
}

func (ca *CA) logf(format string, args ...any) {
	if ca.Log == nil {
		return
	}
	msg := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(msg, "\n") {
		msg += "\n"
	}
	_, _ = io.WriteString(ca.Log, msg)
}

// wrap is mkcert's fatalIfErr as an error: "msg: err".
func wrap(err error, msg string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", msg, err)
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// LoadOptions configure Load.
type LoadOptions struct {
	// Log receives mkcert's messages ("Created a new local CA 💥"); nil: none.
	Log io.Writer
	// ECDSA makes a new CA with a P-256 key instead of RSA 3072 (mkcert -ecdsa).
	ECDSA bool
}

// Load loads the CA in root, creating root and a new CA when there is none.
func Load(root string, opts LoadOptions) (*CA, error) {
	if root == "" {
		return nil, errors.New("failed to find the default CA location, set one as the CAROOT env var")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return nil, wrap(err, "failed to create the CAROOT")
	}
	ca := &CA{Root: root, Log: opts.Log}
	return ca, ca.load(opts.ECDSA)
}

// load will load or create the CA at CAROOT.
func (ca *CA) load(ecdsaKey bool) error {
	if !pathExists(filepath.Join(ca.Root, RootName)) {
		if err := ca.newCA(ecdsaKey); err != nil {
			return err
		}
	}

	certPEMBlock, err := os.ReadFile(filepath.Join(ca.Root, RootName))
	if err != nil {
		return wrap(err, "failed to read the CA certificate")
	}
	certDERBlock, _ := pem.Decode(certPEMBlock)
	if certDERBlock == nil || certDERBlock.Type != "CERTIFICATE" {
		return errors.New("failed to read the CA certificate: unexpected content")
	}
	ca.Cert, err = x509.ParseCertificate(certDERBlock.Bytes)
	if err != nil {
		return wrap(err, "failed to parse the CA certificate")
	}

	if !pathExists(filepath.Join(ca.Root, RootKeyName)) {
		return nil // keyless mode, where only -install works
	}

	keyPEMBlock, err := os.ReadFile(filepath.Join(ca.Root, RootKeyName))
	if err != nil {
		return wrap(err, "failed to read the CA key")
	}
	keyDERBlock, _ := pem.Decode(keyPEMBlock)
	if keyDERBlock == nil || keyDERBlock.Type != "PRIVATE KEY" {
		return errors.New("failed to read the CA key: unexpected content")
	}
	ca.Key, err = x509.ParsePKCS8PrivateKey(keyDERBlock.Bytes)
	return wrap(err, "failed to parse the CA key")
}

func generateKey(ecdsaKey, rootCA bool) (crypto.PrivateKey, error) {
	if ecdsaKey {
		return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	}
	if rootCA {
		return rsa.GenerateKey(rand.Reader, 3072)
	}
	return rsa.GenerateKey(rand.Reader, 2048)
}

func randomSerialNumber() (*big.Int, error) {
	serialNumberLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serialNumber, err := rand.Int(rand.Reader, serialNumberLimit)
	return serialNumber, wrap(err, "failed to generate serial number")
}

func (ca *CA) newCA(ecdsaKey bool) error {
	priv, err := generateKey(ecdsaKey, true)
	if err != nil {
		return wrap(err, "failed to generate the CA key")
	}
	pub := priv.(crypto.Signer).Public()

	spkiASN1, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return wrap(err, "failed to encode public key")
	}

	var spki struct {
		Algorithm        pkix.AlgorithmIdentifier
		SubjectPublicKey asn1.BitString
	}
	_, err = asn1.Unmarshal(spkiASN1, &spki)
	if err != nil {
		return wrap(err, "failed to decode public key")
	}

	skid := sha1.Sum(spki.SubjectPublicKey.Bytes)

	serial, err := randomSerialNumber()
	if err != nil {
		return err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization:       []string{"mkcert development CA"},
			OrganizationalUnit: []string{userAndHostname},

			// The CommonName is required by iOS to show the certificate in the
			// "Certificate Trust Settings" menu.
			// https://github.com/FiloSottile/mkcert/issues/47
			CommonName: "mkcert " + userAndHostname,
		},
		SubjectKeyId: skid[:],

		NotAfter:  time.Now().AddDate(10, 0, 0),
		NotBefore: time.Now(),

		KeyUsage: x509.KeyUsageCertSign,

		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}

	cert, err := x509.CreateCertificate(rand.Reader, tpl, tpl, pub, priv)
	if err != nil {
		return wrap(err, "failed to generate CA certificate")
	}

	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return wrap(err, "failed to encode CA key")
	}
	err = os.WriteFile(filepath.Join(ca.Root, RootKeyName), pem.EncodeToMemory(
		&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}), 0o400)
	if err != nil {
		return wrap(err, "failed to save CA key")
	}

	err = os.WriteFile(filepath.Join(ca.Root, RootName), pem.EncodeToMemory(
		&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o644)
	if err != nil {
		return wrap(err, "failed to save CA certificate")
	}

	ca.logf("Created a new local CA 💥\n")
	return nil
}

// UniqueName is the CA's name in trust stores: "mkcert development CA <serial>".
func (ca *CA) UniqueName() string {
	return "mkcert development CA " + ca.Cert.SerialNumber.String()
}

// CertPEM is the CA certificate in PEM, for clients that should trust it.
func (ca *CA) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Cert.Raw})
}

// Pool is a certificate pool with the CA certificate, for HTTP clients.
func (ca *CA) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(ca.Cert)
	return pool
}

// Options are mkcert's certificate options.
type Options struct {
	// ECDSA generates a P-256 key instead of RSA 2048.
	ECDSA bool
	// Client makes a certificate for client authentication.
	Client bool
	// PKCS12 sets the Common Name to the first host (IIS shows only that).
	PKCS12 bool
}

// Certificate is an issued certificate.
type Certificate struct {
	// DER is the certificate.
	DER []byte
	// Key is its private key.
	Key crypto.PrivateKey
	// Hosts are the names it is valid for.
	Hosts []string
	// NotAfter is when it expires.
	NotAfter time.Time

	ca *CA
}

var errNoKey = errors.New("can't create new certificates because the CA key (rootCA-key.pem) is missing")

// Issue makes a certificate for hosts: host names (wildcards allowed), IP addresses, e-mail
// addresses and URIs. It lasts 2 years and 3 months, less than the 825 days macOS and iOS
// accept.
func (ca *CA) Issue(hosts []string, opts Options) (*Certificate, error) {
	if ca.Key == nil {
		return nil, errNoKey
	}
	if len(hosts) == 0 {
		return nil, errors.New("no hosts")
	}

	priv, err := generateKey(opts.ECDSA, false)
	if err != nil {
		return nil, wrap(err, "failed to generate certificate key")
	}
	pub := priv.(crypto.Signer).Public()

	// Certificates last for 2 years and 3 months, which is always less than
	// 825 days, the limit that macOS/iOS apply to all certificates,
	// including custom roots. See https://support.apple.com/en-us/HT210176.
	expiration := time.Now().AddDate(2, 3, 0)

	serial, err := randomSerialNumber()
	if err != nil {
		return nil, err
	}
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			Organization:       []string{"mkcert development certificate"},
			OrganizationalUnit: []string{userAndHostname},
		},

		NotBefore: time.Now(), NotAfter: expiration,

		KeyUsage: x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
	}

	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else if email, err := mail.ParseAddress(h); err == nil && email.Address == h {
			tpl.EmailAddresses = append(tpl.EmailAddresses, h)
		} else if uriName, err := url.Parse(h); err == nil && uriName.Scheme != "" && uriName.Host != "" {
			tpl.URIs = append(tpl.URIs, uriName)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}

	if opts.Client {
		tpl.ExtKeyUsage = append(tpl.ExtKeyUsage, x509.ExtKeyUsageClientAuth)
	}
	if len(tpl.IPAddresses) > 0 || len(tpl.DNSNames) > 0 || len(tpl.URIs) > 0 {
		tpl.ExtKeyUsage = append(tpl.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
	}
	if len(tpl.EmailAddresses) > 0 {
		tpl.ExtKeyUsage = append(tpl.ExtKeyUsage, x509.ExtKeyUsageEmailProtection)
	}

	// IIS (the main target of PKCS #12 files), only shows the deprecated
	// Common Name in the UI. See issue #115.
	if opts.PKCS12 {
		tpl.Subject.CommonName = hosts[0]
	}

	cert, err := x509.CreateCertificate(rand.Reader, tpl, ca.Cert, pub, ca.Key)
	if err != nil {
		return nil, wrap(err, "failed to generate certificate")
	}
	return &Certificate{DER: cert, Key: priv, Hosts: append([]string(nil), hosts...), NotAfter: expiration, ca: ca}, nil
}

// CertPEM is the certificate in PEM.
func (c *Certificate) CertPEM() []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.DER})
}

// KeyPEM is the private key in PEM (PKCS #8).
func (c *Certificate) KeyPEM() ([]byte, error) {
	privDER, err := x509.MarshalPKCS8PrivateKey(c.Key)
	if err != nil {
		return nil, wrap(err, "failed to encode certificate key")
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}), nil
}

// PKCS12 is the certificate, its key and the CA certificate as a PKCS #12 (.p12, .pfx) file
// with the legacy encryption mkcert uses and its password "changeit".
func (c *Certificate) PKCS12() ([]byte, error) {
	domainCert, err := x509.ParseCertificate(c.DER)
	if err != nil {
		return nil, wrap(err, "failed to generate PKCS#12")
	}
	pfxData, err := pkcs12.LegacyRC2.WithRand(rand.Reader).Encode(c.Key, domainCert, []*x509.Certificate{c.ca.Cert}, "changeit")
	return pfxData, wrap(err, "failed to generate PKCS#12")
}

// TLS is the certificate for a tls.Config, with the CA certificate in its chain.
func (c *Certificate) TLS() tls.Certificate {
	return tls.Certificate{Certificate: [][]byte{c.DER, c.ca.Cert.Raw}, PrivateKey: c.Key}
}

// ServerConfig is a TLS configuration for a server answering as hosts, with a certificate
// issued by the CA.
func (ca *CA) ServerConfig(hosts ...string) (*tls.Config, error) {
	c, err := ca.Issue(hosts, Options{})
	if err != nil {
		return nil, err
	}
	return &tls.Config{Certificates: []tls.Certificate{c.TLS()}, MinVersion: tls.VersionTLS12}, nil
}

// ServerHosts are the names a local server's certificate is issued for: localhost,
// 127.0.0.1, ::1, and host when it is another name or address (not a wildcard address).
func ServerHosts(host string) []string {
	hosts := []string{"localhost", "127.0.0.1", "::1"}
	switch host {
	case "", "localhost", "127.0.0.1", "::1", "0.0.0.0", "::":
		return hosts
	}
	return append(hosts, host)
}

// FileNames are mkcert's default file names for a certificate: "<first host>[+N]" with
// ".pem", "-key.pem" and ".p12", "*" written "_wildcard" and ":" "_".
func FileNames(hosts []string, client bool) (certFile, keyFile, p12File string) {
	defaultName := strings.ReplaceAll(hosts[0], ":", "_")
	defaultName = strings.ReplaceAll(defaultName, "*", "_wildcard")
	if len(hosts) > 1 {
		defaultName += "+" + strconv.Itoa(len(hosts)-1)
	}
	if client {
		defaultName += "-client"
	}
	return "./" + defaultName + ".pem", "./" + defaultName + "-key.pem", "./" + defaultName + ".p12"
}

var hostnameRegexp = regexp.MustCompile(`(?i)^(\*\.)?[0-9a-z_-]([0-9a-z._-]*[0-9a-z_-])?$`)

// NormalizeHosts checks the names mkcert accepts and writes internationalized host names
// in Punycode.
func NormalizeHosts(args []string) ([]string, error) {
	out := append([]string(nil), args...)
	for i, name := range out {
		if ip := net.ParseIP(name); ip != nil {
			continue
		}
		if email, err := mail.ParseAddress(name); err == nil && email.Address == name {
			continue
		}
		if uriName, err := url.Parse(name); err == nil && uriName.Scheme != "" && uriName.Host != "" {
			continue
		}
		punycode, err := idna.ToASCII(name)
		if err != nil {
			return nil, fmt.Errorf("%q is not a valid hostname, IP, URL or email: %s", name, err)
		}
		out[i] = punycode
		if !hostnameRegexp.MatchString(punycode) {
			return nil, fmt.Errorf("%q is not a valid hostname, IP, URL or email", name)
		}
	}
	return out, nil
}

// CSRCertificate is a certificate issued for a certificate signing request.
type CSRCertificate struct {
	DER      []byte
	Hosts    []string
	NotAfter time.Time
}

// IssueCSR makes a certificate for a PEM certificate signing request, with the names, key
// usages and extensions it requests (serverAuth and its Common Name as a DNS name when it
// requests none).
func (ca *CA) IssueCSR(csrPEMBytes []byte, client bool) (*CSRCertificate, error) {
	if ca.Key == nil {
		return nil, errNoKey
	}
	csrPEM, _ := pem.Decode(csrPEMBytes)
	if csrPEM == nil {
		return nil, errors.New("failed to read the CSR: unexpected content")
	}
	if csrPEM.Type != "CERTIFICATE REQUEST" &&
		csrPEM.Type != "NEW CERTIFICATE REQUEST" {
		return nil, errors.New("failed to read the CSR: expected CERTIFICATE REQUEST, got " + csrPEM.Type)
	}
	csr, err := x509.ParseCertificateRequest(csrPEM.Bytes)
	if err != nil {
		return nil, wrap(err, "failed to parse the CSR")
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, wrap(err, "invalid CSR signature")
	}

	serial, err := randomSerialNumber()
	if err != nil {
		return nil, err
	}
	expiration := time.Now().AddDate(2, 3, 0)
	tpl := &x509.Certificate{
		SerialNumber:    serial,
		Subject:         csr.Subject,
		ExtraExtensions: csr.Extensions, // includes requested SANs, KUs and EKUs

		NotBefore: time.Now(), NotAfter: expiration,

		// If the CSR does not request a SAN extension, fix it up for them as
		// the Common Name field does not work in modern browsers. Otherwise,
		// this will get overridden.
		DNSNames: []string{csr.Subject.CommonName},

		// Likewise, if the CSR does not set KUs and EKUs, fix it up as Apple
		// platforms require serverAuth for TLS.
		KeyUsage:    x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}

	if client {
		tpl.ExtKeyUsage = append(tpl.ExtKeyUsage, x509.ExtKeyUsageClientAuth)
	}
	if len(csr.EmailAddresses) > 0 {
		tpl.ExtKeyUsage = append(tpl.ExtKeyUsage, x509.ExtKeyUsageEmailProtection)
	}

	cert, err := x509.CreateCertificate(rand.Reader, tpl, ca.Cert, csr.PublicKey, ca.Key)
	if err != nil {
		return nil, wrap(err, "failed to generate certificate")
	}
	c, err := x509.ParseCertificate(cert)
	if err != nil {
		return nil, wrap(err, "failed to parse generated certificate")
	}

	var hosts []string
	hosts = append(hosts, c.DNSNames...)
	hosts = append(hosts, c.EmailAddresses...)
	for _, ip := range c.IPAddresses {
		hosts = append(hosts, ip.String())
	}
	for _, uri := range c.URIs {
		hosts = append(hosts, uri.String())
	}
	return &CSRCertificate{DER: cert, Hosts: hosts, NotAfter: expiration}, nil
}

var secondLvlWildcardRegexp = regexp.MustCompile(`(?i)^\*\.[0-9a-z_-]+$`)

// HostsMessage is mkcert's list of the names a new certificate is valid for, with its
// warnings about wildcards.
func HostsMessage(hosts []string) string {
	var b strings.Builder
	b.WriteString("\nCreated a new certificate valid for the following names 📜\n")
	for _, h := range hosts {
		fmt.Fprintf(&b, " - %q\n", h)
		if secondLvlWildcardRegexp.MatchString(h) {
			fmt.Fprintf(&b, "   Warning: many browsers don't support second-level wildcards like %q ⚠️\n", h)
		}
	}

	for _, h := range hosts {
		if strings.HasPrefix(h, "*.") {
			fmt.Fprintf(&b, "\nReminder: X.509 wildcards only go one level deep, so this won't match a.b.%s ℹ️\n", h[2:])
			break
		}
	}
	return b.String()
}
