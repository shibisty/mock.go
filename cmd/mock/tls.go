package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"io"
	"net"
	"path/filepath"
	"strconv"

	"mock/tlscert"
)

// tlsFlags are the HTTPS options of the serving commands.
type tlsFlags struct {
	https     bool
	certFile  string
	keyFile   string
	logWriter io.Writer // where the local CA reports that it was created
}

func (t *tlsFlags) register(fs *flag.FlagSet) {
	fs.BoolVar(&t.https, "https", false, "serve HTTPS with a certificate from the local CA (see mock cert; trust it once with mock cert -install)")
	fs.StringVar(&t.certFile, "cert", "", "serve HTTPS with this certificate (PEM, with --key) instead")
	fs.StringVar(&t.keyFile, "key", "", "the key of --cert (PEM)")
}

// config is the server's TLS configuration, or nil for plain HTTP; notes are things to tell
// the user (an untrusted local CA).
func (t *tlsFlags) config(host string) (cfg *tls.Config, notes []string, err error) {
	if (t.certFile == "") != (t.keyFile == "") {
		return nil, nil, errors.New("--cert and --key go together")
	}
	if t.certFile != "" {
		pair, err := tls.LoadX509KeyPair(t.certFile, t.keyFile)
		if err != nil {
			return nil, nil, err
		}
		return &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}, nil, nil
	}
	if !t.https {
		return nil, nil, nil
	}
	ca, err := tlscert.Load(tlscert.DefaultRoot(), tlscert.LoadOptions{Log: t.logWriter})
	if err != nil {
		return nil, nil, err
	}
	cfg, err = ca.ServerConfig(tlscert.ServerHosts(host)...)
	if err != nil {
		return nil, nil, err
	}
	if !ca.Trusted() {
		notes = append(notes, "the local CA is not trusted on this machine: run \"mock cert -install\", or give clients "+
			filepath.Join(ca.Root, tlscert.RootName))
	}
	return cfg, notes, nil
}

// listen listens on host:port, with TLS when the flags ask for it, and returns the server's
// base URL.
func (t *tlsFlags) listen(host string, port int, logf func(string, ...any)) (net.Listener, string, error) {
	cfg, notes, err := t.config(host)
	if err != nil {
		return nil, "", err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, "", err
	}
	if cfg == nil {
		return ln, "http://" + ln.Addr().String(), nil
	}
	for _, n := range notes {
		logf("[CLI] note      %s", n)
	}
	return tls.NewListener(ln, cfg), "https://" + ln.Addr().String(), nil
}
