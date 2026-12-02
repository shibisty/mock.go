package stripe

// The command line of stripe-mock (main.go), as `mock stripe`. Ported with these changes:
// flags go to a FlagSet, messages to the given writers, errors are returned instead of
// exiting, and the servers stop when the context is done.

import (
	"context"
	"crypto/tls"
	"errors"
	goflag "flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"

	"mock/presets/stripe/internal/embedded"
	"mock/presets/stripe/internal/server"
)

const defaultPortHTTP = 12111
const defaultPortHTTPS = 12112

// Version is the stripe-mock release this package ports.
const Version = "0.206.0"

// ---

// CLI runs stripe-mock's command line (`stripe-mock [options]`) until ctx is done.
func CLI(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var verbose bool
	flag := goflag.NewFlagSet("stripe-mock", goflag.ContinueOnError)
	flag.SetOutput(stderr)
	options := options{
		out:              stdout,
		httpPortDefault:  defaultPortHTTP,
		httpsPortDefault: defaultPortHTTPS,
	}

	// As you can probably tell, there are just too many HTTP/HTTPS binding
	// options, which is a result of me not thinking through the original
	// interface well enough.
	//
	// I've left them all in place for now for backwards compatibility, but we
	// should probably deprecate `-http-port`, `-https-port`, `-port`, and
	// `-unix` in favor of the remaining more expressive and more versatile
	// alternatives.
	//
	// Eventually, `-http` and `-https` could become shorthand synonyms for
	// `-http-addr` and `-https-addr`.
	flag.BoolVar(&options.http, "http", false, "Run with HTTP")
	flag.StringVar(&options.httpAddr, "http-addr", "", fmt.Sprintf("Host and port to listen on for HTTP as `<ip>:<port>`; empty <ip> to bind all system IPs, empty <port> to have system choose; e.g. ':%v', '127.0.0.1:%v'", defaultPortHTTP, defaultPortHTTP))
	flag.IntVar(&options.httpPort, "http-port", -1, "Port to listen on for HTTP; same as '-http-addr :<port>'")
	flag.StringVar(&options.httpUnixSocket, "http-unix", "", "Unix socket to listen on for HTTP")

	flag.BoolVar(&options.https, "https", false, "Run with HTTPS; also enables HTTP/2")
	flag.StringVar(&options.httpsAddr, "https-addr", "", fmt.Sprintf("Host and port to listen on for HTTPS as `<ip>:<port>`; empty <ip> to bind all system IPs, empty <port> to have system choose; e.g. ':%v', '127.0.0.1:%v'", defaultPortHTTPS, defaultPortHTTPS))
	flag.IntVar(&options.httpsPort, "https-port", -1, "Port to listen on for HTTPS; same as '-https-addr :<port>'")
	flag.StringVar(&options.httpsUnixSocket, "https-unix", "", "Unix socket to listen on for HTTPS")

	flag.IntVar(&options.port, "port", -1, "Port to listen on; also respects PORT from environment")
	flag.StringVar(&options.fixturesPath, "fixtures", "", "Path to fixtures to use instead of bundled version (should be JSON)")
	flag.StringVar(&options.specPath, "spec", "", "Path to OpenAPI spec to use instead of bundled version (should be JSON)")
	flag.BoolVar(&options.strictVersionCheck, "strict-version-check", false, "Errors if version sent in Stripe-Version doesn't match the one in OpenAPI")
	flag.StringVar(&options.unixSocket, "unix", "", "Unix socket to listen on")
	flag.BoolVar(&verbose, "verbose", false, "Enable verbose mode")
	flag.BoolVar(&options.showVersion, "version", false, "Show version and exit")
	flag.BoolVar(&options.beta, "beta", false, "Run with beta OpenAPI spec and fixtures")
	if err := flag.Parse(args); err != nil {
		if errors.Is(err, goflag.ErrHelp) {
			return nil
		}
		return err
	}

	server.Output = stdout
	fmt.Fprintf(stdout, "stripe-mock %s\n", Version)
	if options.showVersion || len(flag.Args()) == 1 && flag.Arg(0) == "version" {
		return nil
	}

	err := options.checkConflictingOptions()
	if err != nil {
		flag.Usage()
		return fmt.Errorf("Invalid options: %v", err)
	}

	server.Version = Version

	// For both spec and fixtures stripe-mock will by default load data from
	// internal assets compiled into the binary, but either one can be
	// overridden with a -spec or -fixtures argument and a path to a file.
	specBytes := embedded.OpenAPISpec()
	fixtureBytes := embedded.OpenAPIFixtures
	if options.beta {
		specBytes = embedded.BetaOpenAPISpec()
		fixtureBytes = embedded.BetaOpenAPIFixtures
	}
	stripeSpec, err := server.LoadSpec(specBytes, options.specPath)
	if err != nil {
		return err
	}

	fixtures, err := server.LoadFixtures(fixtureBytes, options.fixturesPath)
	if err != nil {
		return err
	}

	stub, err := server.NewStubServer(fixtures, stripeSpec, options.strictVersionCheck, verbose)
	if err != nil {
		return fmt.Errorf("Error initializing router: %v\n", err)
	}

	httpMux := http.NewServeMux()
	httpMux.HandleFunc("/", stub.HandleRequest)

	// Deduplicates doubled slashes in paths. e.g. `//v1/charges` becomes
	// `/v1/charges`.
	handler := &server.DoubleSlashFixHandler{Mux: httpMux}

	var servers []*http.Server
	failed := make(chan error, 2)

	httpListener, err := options.getHTTPListener()
	if err != nil {
		return err
	}

	// Only start HTTP if requested (it will activate by default with no arguments, but it won't start if
	// HTTPS is explicitly requested and HTTP is not).
	if httpListener != nil {
		server := &http.Server{
			Handler: handler,
		}
		servers = append(servers, server)

		// Listen in a new Goroutine that so we can start a simultaneous HTTPS
		// listener if necessary.
		go func() { failed <- server.Serve(httpListener) }()
	}

	httpsListener, err := options.getNonSecureHTTPSListener()
	if err != nil {
		return err
	}

	// Only start HTTPS if requested (it will activate by default with no
	// arguments, but it won't start if HTTP is explicitly requested and HTTPS
	// is not).
	if httpsListener != nil {
		// Our self-signed certificate is bundled up using go:embed so that
		// it stays easy to distribute stripe-mock as a standalone binary with
		// no other dependencies.
		certificate, err := getTLSCertificate()
		if err != nil {
			return err
		}

		tlsConfig := &tls.Config{
			Certificates: []tls.Certificate{certificate},

			// h2 is HTTP/2. A server with a default config normally doesn't
			// need this hint, but Go is somewhat inflexible, and we need this
			// here because we're using `Serve` and reading a TLS certificate
			// from memory instead of using `ServeTLS` which would've read a
			// certificate from file.
			NextProtos: []string{"h2"},
		}

		server := &http.Server{
			Handler:   handler,
			TLSConfig: tlsConfig,
		}
		servers = append(servers, server)
		tlsListener := tls.NewListener(httpsListener, tlsConfig)

		go func() { failed <- server.Serve(tlsListener) }()
	}

	// Serve until ctx is done (stripe-mock blocks forever); a failing server
	// stops the others.
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	for _, s := range servers {
		_ = s.Close()
	}
	return err
}

//
// Private types
//

// options is a container for the command line options passed to stripe-mock.
type options struct {
	out io.Writer // where the listening messages go

	fixturesPath string

	http            bool
	httpAddr        string
	httpPortDefault int // For testability -- in practice always defaultPortHTTP
	httpPort        int
	httpUnixSocket  string

	https            bool
	httpsAddr        string
	httpsPortDefault int // For testability -- in practice always defaultPortHTTPS
	httpsPort        int
	httpsUnixSocket  string

	port               int
	showVersion        bool
	specPath           string
	strictVersionCheck bool
	unixSocket         string
	beta               bool
}

func (o *options) checkConflictingOptions() error {
	if o.unixSocket != "" && o.port != -1 {
		return fmt.Errorf("Please specify only one of -port or -unix")
	}

	//
	// HTTP
	//

	if o.http && (o.httpUnixSocket != "" || o.httpAddr != "" || o.httpPort != -1) {
		return fmt.Errorf("Please don't specify -http when using -http-addr, -http-port, or -http-unix")
	}

	if (o.unixSocket != "" || o.port != -1) && (o.httpUnixSocket != "" || o.httpAddr != "" || o.httpPort != -1) {
		return fmt.Errorf("Please don't specify -port or -unix when using -http-addr, -http-port, or -http-unix")
	}

	var numHTTPOptions int

	if o.httpUnixSocket != "" {
		numHTTPOptions++
	}
	if o.httpAddr != "" {
		numHTTPOptions++
	}
	if o.httpPort != -1 {
		numHTTPOptions++
	}

	if numHTTPOptions > 1 {
		return fmt.Errorf("Please specify only one of -http-addr, -http-port, or -http-unix")
	}

	//
	// HTTPS
	//

	if o.https && (o.httpsUnixSocket != "" || o.httpsAddr != "" || o.httpsPort != -1) {
		return fmt.Errorf("Please don't specify -https when using -https-addr, -https-port, or -https-unix")
	}

	if (o.unixSocket != "" || o.port != -1) && (o.httpsUnixSocket != "" || o.httpAddr != "" || o.httpsPort != -1) {
		return fmt.Errorf("Please don't specify -port or -unix when using -https-addr, -https-port, or -https-unix")
	}

	var numHTTPSOptions int

	if o.httpsUnixSocket != "" {
		numHTTPSOptions++
	}
	if o.httpsAddr != "" {
		numHTTPSOptions++
	}
	if o.httpsPort != -1 {
		numHTTPSOptions++
	}

	if numHTTPSOptions > 1 {
		return fmt.Errorf("Please specify only one of -https-addr, -https-port, or -https-unix")
	}

	return nil
}

// getHTTPListener gets a listener on a port or unix socket depending on the
// options provided. If HTTP should not be enabled, it returns nil.
func (o *options) getHTTPListener() (net.Listener, error) {
	protocol := "HTTP"

	if o.httpAddr != "" {
		return getPortListener(o.out, o.httpAddr, protocol)
	}

	if o.httpPort != -1 {
		return getPortListener(o.out, fmt.Sprintf(":%v", o.httpPort), protocol)
	}

	if o.httpUnixSocket != "" {
		return getUnixSocketListener(o.out, o.httpUnixSocket, protocol)
	}

	// HTTPS is active by default, but only if HTTP has not been explicitly
	// activated.
	if o.https || o.httpsPort != -1 || o.httpsUnixSocket != "" {
		return nil, nil
	}

	if o.port != -1 {
		return getPortListener(o.out, fmt.Sprintf(":%v", o.port), protocol)
	}

	if o.unixSocket != "" {
		return getUnixSocketListener(o.out, o.unixSocket, protocol)
	}

	return getPortListenerDefault(o.out, o.httpPortDefault, protocol)
}

// getNonSecureHTTPSListener gets a basic listener on a port or unix socket
// depending on the options provided. Its return listener must still be wrapped
// in a TLSListener. If HTTPS should not be enabled, it returns nil.
func (o *options) getNonSecureHTTPSListener() (net.Listener, error) {
	protocol := "HTTPS"

	if o.httpsAddr != "" {
		return getPortListener(o.out, o.httpsAddr, protocol)
	}

	if o.httpsPort != -1 {
		return getPortListener(o.out, fmt.Sprintf(":%v", o.httpsPort), protocol)
	}

	if o.httpsUnixSocket != "" {
		return getUnixSocketListener(o.out, o.httpsUnixSocket, protocol)
	}

	// HTTPS is active by default, but only if HTTP has not been explicitly
	// activated. HTTP may be activated with `-http`, `-http-port`, or
	// `-http-unix`, but also with the old backwards compatible basic `-port`
	// option.
	if o.http || o.httpPort != -1 || o.httpUnixSocket != "" || o.port != -1 {
		return nil, nil
	}

	if o.port != -1 {
		return getPortListener(o.out, fmt.Sprintf(":%v", o.port), protocol)
	}

	if o.unixSocket != "" {
		return getUnixSocketListener(o.out, o.unixSocket, protocol)
	}

	return getPortListenerDefault(o.out, o.httpsPortDefault, protocol)
}

//
// Private functions
//

// getTLSCertificate reads a certificate and key embedded into the binary
func getTLSCertificate() (tls.Certificate, error) {
	return tls.X509KeyPair(embedded.CertCert, embedded.CertKey)
}

func getPortListener(w io.Writer, addr string, protocol string) (net.Listener, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("error listening at address: %v", err)
	}

	if w == nil {
		w = io.Discard
	}
	fmt.Fprintf(w, "Listening for %s at address: %v\n", protocol, listener.Addr())
	return listener, nil
}

// getPortListenerDefault gets a port listener based on the environment
// variable `PORT`, or falls back to a listener on the default port
// (`defaultPort`) if one was not present.
func getPortListenerDefault(w io.Writer, defaultPort int, protocol string) (net.Listener, error) {
	if os.Getenv("PORT") != "" {
		envPort, err := strconv.Atoi(os.Getenv("PORT"))
		if err != nil {
			return nil, err
		}
		return getPortListener(w, fmt.Sprintf(":%v", envPort), protocol)
	}

	return getPortListener(w, fmt.Sprintf(":%v", defaultPort), protocol)
}

func getUnixSocketListener(w io.Writer, unixSocket, protocol string) (net.Listener, error) {
	listener, err := net.Listen("unix", unixSocket)
	if err != nil {
		return nil, fmt.Errorf("error listening on socket: %v", err)
	}

	if w == nil {
		w = io.Discard
	}
	fmt.Fprintf(w, "Listening for %s on Unix socket: %s\n", protocol, unixSocket)
	return listener, nil
}
