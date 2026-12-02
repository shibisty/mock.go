package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"mock/tlscert"
)

// certCommand is `mock cert`: mkcert v1.4.4's command line, on mock/tlscert.

const certShortUsage = `Usage of mock cert:

	$ mock cert -install
	Install the local CA in the system trust store.

	$ mock cert example.org
	Generate "example.org.pem" and "example.org-key.pem".

	$ mock cert example.com myapp.dev localhost 127.0.0.1 ::1
	Generate "example.com+4.pem" and "example.com+4-key.pem".

	$ mock cert "*.example.it"
	Generate "_wildcard.example.it.pem" and "_wildcard.example.it-key.pem".

	$ mock cert -uninstall
	Uninstall the local CA (but do not delete it).

`

const certAdvancedUsage = `Advanced options:

	-cert-file FILE, -key-file FILE, -p12-file FILE
	    Customize the output paths.

	-client
	    Generate a certificate for client authentication.

	-ecdsa
	    Generate a certificate with an ECDSA key.

	-pkcs12
	    Generate a ".p12" PKCS #12 file, also know as a ".pfx" file,
	    containing certificate and key for legacy applications.

	-csr CSR
	    Generate a certificate based on the supplied CSR. Conflicts with
	    all other flags and arguments except -install and -cert-file.

	-CAROOT
	    Print the CA certificate and key storage location.

	$CAROOT (environment variable)
	    Set the CA certificate and key storage location. (This allows
	    maintaining multiple local CAs in parallel.)

	$TRUST_STORES (environment variable)
	    A comma-separated list of trust stores to install the local
	    root CA into. Options are: "system", "java" and "nss" (includes
	    Firefox). Autodetected by default.

`

// certFatal is mkcert's log.Fatal: the message on standard error, exit status 1 (2 for a bad
// flag, as the flag package exits).
type certFatal struct {
	msg  string
	code int
}

func (e *certFatal) Error() string { return e.msg }

func (e *certFatal) exitCode() int {
	if e.code != 0 {
		return e.code
	}
	return 1
}

func fatalf(format string, args ...any) error {
	return &certFatal{msg: fmt.Sprintf(format, args...)}
}

func certCommand(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stdout, certShortUsage)
		return nil
	}
	fs := flag.NewFlagSet("mock cert", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		installFlag   = fs.Bool("install", false, "")
		uninstallFlag = fs.Bool("uninstall", false, "")
		pkcs12Flag    = fs.Bool("pkcs12", false, "")
		ecdsaFlag     = fs.Bool("ecdsa", false, "")
		clientFlag    = fs.Bool("client", false, "")
		helpFlag      = fs.Bool("help", false, "")
		carootFlag    = fs.Bool("CAROOT", false, "")
		csrFlag       = fs.String("csr", "", "")
		certFileFlag  = fs.String("cert-file", "", "")
		keyFileFlag   = fs.String("key-file", "", "")
		p12FileFlag   = fs.String("p12-file", "", "")
		versionFlag   = fs.Bool("version", false, "")
	)
	fs.Usage = func() {
		_, _ = fmt.Fprint(fs.Output(), certShortUsage)
		_, _ = fmt.Fprintln(fs.Output(), `For more options, run "mock cert -help".`)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return &certFatal{code: 2} // the flag package printed the error and the usage
	}
	if *helpFlag {
		_, _ = fmt.Fprint(stdout, certShortUsage)
		_, _ = fmt.Fprint(stdout, certAdvancedUsage)
		return nil
	}
	if *versionFlag {
		_, _ = fmt.Fprintln(stdout, version)
		return nil
	}
	if *carootFlag {
		if *installFlag || *uninstallFlag {
			return fatalf("ERROR: you can't set -[un]install and -CAROOT at the same time")
		}
		_, _ = fmt.Fprintln(stdout, tlscert.DefaultRoot())
		return nil
	}
	if *installFlag && *uninstallFlag {
		return fatalf("ERROR: you can't set -install and -uninstall at the same time")
	}
	if *csrFlag != "" && (*pkcs12Flag || *ecdsaFlag || *clientFlag) {
		return fatalf("ERROR: can only combine -csr with -install and -cert-file")
	}
	if *csrFlag != "" && fs.NArg() != 0 {
		return fatalf("ERROR: can't specify extra arguments when using -csr")
	}
	r := &certRun{
		install: *installFlag, uninstall: *uninstallFlag, csrPath: *csrFlag,
		opts:     tlscert.Options{ECDSA: *ecdsaFlag, Client: *clientFlag, PKCS12: *pkcs12Flag},
		certFile: *certFileFlag, keyFile: *keyFileFlag, p12File: *p12FileFlag,
		log: stderr, usage: fs.Usage,
	}
	return r.run(fs.Args())
}

type certRun struct {
	install, uninstall         bool
	csrPath                    string
	opts                       tlscert.Options
	certFile, keyFile, p12File string
	log                        io.Writer
	usage                      func()
}

func (r *certRun) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(msg, "\n") {
		msg += "\n"
	}
	_, _ = io.WriteString(r.log, msg)
}

func fatalErr(err error) error { return fatalf("ERROR: %s", err) }

func (r *certRun) run(args []string) error {
	root := tlscert.DefaultRoot()
	if root == "" {
		return fatalf("ERROR: failed to find the default CA location, set one as the CAROOT env var")
	}
	ca, err := tlscert.Load(root, tlscert.LoadOptions{Log: r.log, ECDSA: r.opts.ECDSA})
	if err != nil {
		return fatalErr(err)
	}

	if r.install {
		if err := ca.Install("mock cert -install"); err != nil {
			return fatalErr(err)
		}
		if len(args) == 0 {
			return nil
		}
	} else if r.uninstall {
		if err := ca.Uninstall("mock cert -uninstall"); err != nil {
			return fatalErr(err)
		}
		return nil
	} else {
		notes, err := ca.TrustNotes("mock cert -install")
		for _, n := range notes {
			r.logf("%s", n)
		}
		if err != nil {
			return fatalErr(err)
		}
	}

	if r.csrPath != "" {
		return r.makeCertFromCSR(ca)
	}

	if len(args) == 0 {
		r.usage()
		return nil
	}

	hosts, err := tlscert.NormalizeHosts(args)
	if err != nil {
		return fatalErr(err)
	}
	return r.makeCert(ca, hosts)
}

func (r *certRun) makeCert(ca *tlscert.CA, hosts []string) error {
	c, err := ca.Issue(hosts, r.opts)
	if err != nil {
		return fatalErr(err)
	}

	certFile, keyFile, p12File := tlscert.FileNames(hosts, r.opts.Client)
	if r.certFile != "" {
		certFile = r.certFile
	}
	if r.keyFile != "" {
		keyFile = r.keyFile
	}
	if r.p12File != "" {
		p12File = r.p12File
	}

	if !r.opts.PKCS12 {
		certPEM := c.CertPEM()
		privPEM, err := c.KeyPEM()
		if err != nil {
			return fatalErr(err)
		}

		if certFile == keyFile {
			if err := os.WriteFile(keyFile, append(certPEM, privPEM...), 0o600); err != nil {
				return fatalf("ERROR: failed to save certificate and key: %s", err)
			}
		} else {
			if err := os.WriteFile(certFile, certPEM, 0o644); err != nil {
				return fatalf("ERROR: failed to save certificate: %s", err)
			}
			if err := os.WriteFile(keyFile, privPEM, 0o600); err != nil {
				return fatalf("ERROR: failed to save certificate key: %s", err)
			}
		}
	} else {
		pfxData, err := c.PKCS12()
		if err != nil {
			return fatalErr(err)
		}
		if err := os.WriteFile(p12File, pfxData, 0o644); err != nil {
			return fatalf("ERROR: failed to save PKCS#12: %s", err)
		}
	}

	_, _ = io.WriteString(r.log, tlscert.HostsMessage(hosts))

	if !r.opts.PKCS12 {
		if certFile == keyFile {
			r.logf("\nThe certificate and key are at \"%s\" ✅\n\n", certFile)
		} else {
			r.logf("\nThe certificate is at \"%s\" and the key at \"%s\" ✅\n\n", certFile, keyFile)
		}
	} else {
		r.logf("\nThe PKCS#12 bundle is at \"%s\" ✅\n", p12File)
		r.logf("\nThe legacy PKCS#12 encryption password is the often hardcoded default \"changeit\" ℹ️\n\n")
	}

	r.logf("It will expire on %s 🗓\n\n", c.NotAfter.Format("2 January 2006"))
	return nil
}

func (r *certRun) makeCertFromCSR(ca *tlscert.CA) error {
	if ca.Key == nil {
		return fatalf("ERROR: can't create new certificates because the CA key (rootCA-key.pem) is missing")
	}
	csrPEMBytes, err := os.ReadFile(r.csrPath)
	if err != nil {
		return fatalf("ERROR: failed to read the CSR: %s", err)
	}
	c, err := ca.IssueCSR(csrPEMBytes, r.opts.Client)
	if err != nil {
		return fatalErr(err)
	}
	certFile, _, _ := tlscert.FileNames(c.Hosts, r.opts.Client)
	if r.certFile != "" {
		certFile = r.certFile
	}
	if err := os.WriteFile(certFile, (&tlscert.Certificate{DER: c.DER}).CertPEM(), 0o644); err != nil {
		return fatalf("ERROR: failed to save certificate: %s", err)
	}

	_, _ = io.WriteString(r.log, tlscert.HostsMessage(c.Hosts))

	r.logf("\nThe certificate is at \"%s\" ✅\n\n", certFile)

	r.logf("It will expire on %s 🗓\n\n", c.NotAfter.Format("2 January 2006"))
	return nil
}
