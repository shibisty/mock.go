// Command mock serves mocks over HTTP.
//
//	mock serve [options] <document>
//
// serve answers requests from an OpenAPI 2.0/3.x document (YAML or JSON) or a Postman
// collection, like `prism mock`: the same flags, the same answers. The document is a file
// or an http(s) URL.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mock/internal/zerolog"
	"mock/oauth2"
	"mock/openapi"
	"mock/presets/clickguard"
	"mock/presets/github"
	"mock/presets/google"
	"mock/presets/openai"
	"mock/presets/stripe"
	"mock/toxiproxy"
)

const version = "0.2.0"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

const usage = `Usage: mock <command> [options]

Commands:
  serve <document>   mock an OpenAPI document or a Postman collection (prism mock)
  postman <collection>  mock a Postman collection's examples as a Postman mock server
  convert <document> convert an OpenAPI/Swagger document or a preset to a Postman collection
  oauth2 [options]   run an OAuth 2 / OpenID Connect server (oauth2-mock-server)
  toxiproxy [options] run a Toxiproxy server: TCP proxies with network failures
  stripe [options]   mock the Stripe API (stripe-mock's options)
  openai [options]   mock the OpenAI API (prism mock's options)
  clickguard [options]  mock the ClickGuard Website API: leads, cases, people, photos and
                     booking (prism mock's options, --signing-secret, --rate-limits ...)
  github [options]   serve the @octokit/fixtures scenarios (octokit-fixtures-server)
  google [options] <api>  mock a Google API: gmail:v1, drive:v3, youtube:v3 ... (prism mock's
                     options), or Google sign-in: signin
  version            print the version

Run "mock serve --help" for the options of serve.
`

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "serve", "mock":
		return serve(ctx, args[1:], stdout, stderr)
	case "postman":
		return postmanCommand(ctx, args[1:], stdout, stderr)
	case "convert":
		return convertCommand(ctx, args[1:], stdout, stderr)
	case "openai":
		return openaiCommand(ctx, args[1:], stdout, stderr)
	case "clickguard":
		return clickguardCommand(ctx, args[1:], stdout, stderr)
	case "google":
		return googleCommand(ctx, args[1:], stdout, stderr)
	case "github":
		return github.CLI(ctx, args[1:], stdout, stderr)
	case "stripe":
		return stripe.CLI(ctx, args[1:], stdout, stderr)
	case "toxiproxy":
		return runToxiproxy(ctx, args[1:], stdout, stderr)
	case "oauth2":
		return runOAuth2(ctx, args[1:], stdout, stderr)
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, version)
		return nil
	case "help", "--help", "-help":
		fmt.Fprint(stdout, usage)
		return nil
	}
	fmt.Fprint(stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

// serveFlags are prism mock's options.
type serveFlags struct {
	port           int
	host           string
	dynamic        bool
	cors           bool
	errors         bool
	seed           string
	ignoreExamples bool
	fillProperties string
	multiprocess   bool
	verboseLevel   string
}

func parseServe(args []string, stderr io.Writer) (*serveFlags, string, error) {
	f, docs, err := parseMockFlags("serve", "mock serve [options] <document>", args, stderr)
	if err != nil {
		return nil, "", err
	}
	if len(docs) != 1 {
		return nil, "", errors.New("serve takes one document")
	}
	return f, docs[0], nil
}

// parseMockFlags parses prism mock's options (and those extra adds) and returns the
// positional arguments.
func parseMockFlags(name, usage string, args []string, stderr io.Writer, extra ...func(*flag.FlagSet)) (*serveFlags, []string, error) {
	f := &serveFlags{}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	for _, add := range extra {
		add(fs)
	}
	fs.IntVar(&f.port, "port", 4010, "port the server listens on")
	fs.IntVar(&f.port, "p", 4010, "shorthand for --port")
	fs.StringVar(&f.host, "host", "127.0.0.1", "host the server listens on")
	fs.StringVar(&f.host, "h", "127.0.0.1", "shorthand for --host")
	fs.BoolVar(&f.dynamic, "dynamic", false, "generate responses from the schemas (json-schema-faker)")
	fs.BoolVar(&f.dynamic, "d", false, "shorthand for --dynamic")
	fs.BoolVar(&f.cors, "cors", true, "answer CORS preflight requests and add CORS headers")
	fs.BoolVar(&f.errors, "errors", false, "answer requests and responses that violate the document with errors")
	fs.StringVar(&f.seed, "seed", "", "seed for dynamic responses, so they repeat from run to run")
	fs.BoolVar(&f.ignoreExamples, "ignore-examples", false, "ignore examples and generate from the schemas")
	fs.StringVar(&f.fillProperties, "json-schema-faker-fillProperties", "", "false: do not add properties a schema does not require")
	fs.BoolVar(&f.multiprocess, "multiprocess", false, "accepted for compatibility with prism; mock always runs in one process")
	fs.BoolVar(&f.multiprocess, "m", false, "shorthand for --multiprocess")
	fs.StringVar(&f.verboseLevel, "verboseLevel", "info", "log level: info, or silent")
	fs.StringVar(&f.verboseLevel, "v", "info", "shorthand for --verboseLevel")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: "+usage)
		fs.PrintDefaults()
	}
	// Options may follow the document, as with prism.
	var positional []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return nil, nil, err
		}
		if fs.NArg() == 0 {
			break
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
	if f.fillProperties != "" && f.fillProperties != "true" && f.fillProperties != "false" {
		return nil, nil, fmt.Errorf("--json-schema-faker-fillProperties must be true or false, not %q", f.fillProperties)
	}
	if wantOne := name == "serve" || name == "google"; wantOne != (len(positional) == 1) {
		fs.Usage()
	}
	return f, positional, nil
}

func (f *serveFlags) options() openapi.Options {
	return openapi.Options{
		Dynamic:          f.dynamic,
		Errors:           f.errors,
		NoCORS:           !f.cors,
		IgnoreExamples:   f.ignoreExamples,
		Seed:             f.seed,
		NoFillProperties: f.fillProperties == "false",
	}
}

func loadDocument(ctx context.Context, src string) ([]byte, error) {
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode/100 != 2 {
			return nil, fmt.Errorf("%s: %s", src, resp.Status)
		}
		return io.ReadAll(resp.Body)
	}
	return os.ReadFile(src)
}

func serve(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	f, src, err := parseServe(args, stderr)
	if err != nil {
		return err
	}
	logf := func(format string, a ...any) {
		if f.verboseLevel != "silent" {
			fmt.Fprintf(stdout, format+"\n", a...)
		}
	}
	doc, err := loadDocument(ctx, src)
	if err != nil {
		return err
	}
	logf("[CLI] awaiting  Starting mock…")
	m, err := openapi.New(doc, f.options())
	if err != nil {
		return err
	}
	return runMock(ctx, f, m, logf)
}

// openaiCommand is `mock openai`: the OpenAI preset with prism mock's options.
func openaiCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	f, rest, err := parseMockFlags("openai", "mock openai [options]", args, stderr)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return errors.New("openai takes no document")
	}
	logf := func(format string, a ...any) {
		if f.verboseLevel != "silent" {
			fmt.Fprintf(stdout, format+"\n", a...)
		}
	}
	logf("[CLI] awaiting  Starting mock…")
	m, err := openai.New(f.options())
	if err != nil {
		return err
	}
	return runMock(ctx, f, m, logf)
}

// clickguardCommand is `mock clickguard`: the ClickGuard preset with prism mock's options
// and its own.
func clickguardCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	var o clickguard.Options
	f, rest, err := parseMockFlags("clickguard", "mock clickguard [options]", args, stderr, func(fs *flag.FlagSet) {
		fs.StringVar(&o.SigningSecret, "signing-secret", "", "the website's tbs_… secret for X-Webhook-Signature (empty: signature_not_configured)")
		fs.StringVar(&o.SiteKey, "site-key", "", "the only site key accepted (default: any tbk_… key)")
		fs.StringVar(&o.ReadKey, "read-key", "", "the only read key accepted (default: any tbc_… key)")
		fs.IntVar(&o.SiteID, "site-id", 0, "the only website number of the signed webhook (default: any)")
		fs.StringVar(&o.LinkToken, "link-token", "", "the only webhook link token accepted (default: any tbu_… token)")
		fs.BoolVar(&o.RateLimits, "rate-limits", false, "enforce 120 reads, 60 leads and 30 bookings a minute")
	})
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return errors.New("clickguard takes no document")
	}
	logf := func(format string, a ...any) {
		if f.verboseLevel != "silent" {
			fmt.Fprintf(stdout, format+"\n", a...)
		}
	}
	logf("[CLI] awaiting  Starting mock…")
	o.Prism = f.options()
	m, err := clickguard.New(o)
	if err != nil {
		return err
	}
	return runHandler(ctx, f, m, m.Operations(), "", logf)
}

// googleCommand is `mock google <api>`: one API of the Google preset with prism mock's
// options, and --prism-errors to keep Prism's error answers.
func googleCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	prismErrors := false
	var rest []string
	for _, a := range args {
		if a == "--prism-errors" || a == "-prism-errors" {
			prismErrors = true
			continue
		}
		rest = append(rest, a)
	}
	f, apis, err := parseMockFlags("google", "mock google [options] <api> (one of: "+strings.Join(google.APIs(), ", ")+"; or signin)", rest, stderr)
	if err != nil {
		return err
	}
	if len(apis) != 1 {
		return fmt.Errorf("google takes one API: %s", strings.Join(google.APIs(), ", "))
	}
	logf := func(format string, a ...any) {
		if f.verboseLevel != "silent" {
			fmt.Fprintf(stdout, format+"\n", a...)
		}
	}
	logf("[CLI] awaiting  Starting mock…")
	if apis[0] == "signin" {
		return runSignIn(ctx, f, logf)
	}
	api, err := google.New(apis[0], google.Options{Prism: f.options(), PrismErrors: prismErrors})
	if err != nil {
		return err
	}
	return runHandler(ctx, f, api, api.Operations(), "/"+strings.TrimSuffix(api.ServicePath, "/"), logf)
}

// runSignIn serves Google sign-in (google.SignIn) with its endpoints at the server's
// address.
func runSignIn(ctx context.Context, f *serveFlags, logf func(string, ...any)) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(f.host, strconv.Itoa(f.port)))
	if err != nil {
		return err
	}
	base := "http://" + ln.Addr().String()
	s := google.NewSignIn(google.SignInOptions{BaseURL: base})
	for _, p := range []string{"/.well-known/openid-configuration", "/o/oauth2/v2/auth", "/token", "/device/code", "/tokeninfo", "/revoke", "/v1/userinfo", "/oauth2/v2/userinfo", "/oauth2/v3/certs", "/oauth2/v1/certs"} {
		logf("[CLI] info      %s%s", base, p)
	}
	return serveListener(ctx, ln, s, logf)
}

// runMock serves m as prism mock does, until ctx is done.
func runMock(ctx context.Context, f *serveFlags, m *openapi.Mock, logf func(string, ...any)) error {
	return runHandler(ctx, f, m, m.Operations(), "", logf)
}

// runHandler serves h as prism mock serves a document whose operations are ops (under
// prefix), until ctx is done.
func runHandler(ctx context.Context, f *serveFlags, m http.Handler, ops []*openapi.Operation, prefix string, logf func(string, ...any)) error {
	ln, err := net.Listen("tcp", net.JoinHostPort(f.host, strconv.Itoa(f.port)))
	if err != nil {
		return err
	}
	base := "http://" + ln.Addr().String() + strings.TrimSuffix(prefix, "/")
	lines := make([]string, 0, len(ops))
	for _, op := range ops {
		lines = append(lines, fmt.Sprintf("[CLI] info      %-10s %s%s", strings.ToUpper(op.Method), base, op.Path))
	}
	for _, l := range lines {
		logf("%s", l)
	}
	return serveListener(ctx, ln, m, logf)
}

// serveListener serves h on ln, logging each request, until ctx is done.
func serveListener(ctx context.Context, ln net.Listener, m http.Handler, logf func(string, ...any)) error {
	logf("[CLI] start     mock is listening on %s", "http://"+ln.Addr().String())

	srv := &http.Server{
		Handler: logRequests(m, logf),
		// Bodies of mocked responses are small; a slow client must not hold a goroutine
		// forever.
		ReadHeaderTimeout: 30 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// logRequests prints one line per request: method, path, status.
func logRequests(h http.Handler, logf func(string, ...any)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(sw, r)
		logf("[HTTP SERVER] %s %s %d", strings.ToLower(r.Method), r.URL.RequestURI(), sw.status)
	})
}

// runOAuth2 runs oauth2-mock-server's command line until ctx is done.
func runOAuth2(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	srv, err := oauth2.CLI(args, stdout, io.Discard) // main prints the error
	if err != nil || srv == nil {
		return err
	}
	<-ctx.Done()
	return srv.Stop()
}

// runToxiproxy is toxiproxy-server (cmd/server): the HTTP API on -host:-port, the proxies
// of -config, JSON logs on stdout (LOG_LEVEL sets the level), TOXIPROXY_AUTH_TOKEN for a
// bearer token. It stops when ctx is done.
func runToxiproxy(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mock toxiproxy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	host := fs.String("host", "localhost", "Host for toxiproxy's API to listen on")
	port := fs.String("port", "8474", "Port for toxiproxy's API to listen on")
	config := fs.String("config", "", "JSON file containing proxies to create on startup")
	fs.Int64("seed", time.Now().UTC().UnixNano(), "Seed for randomizing toxics with (ignored, as in toxiproxy)")
	fs.Bool("runtime-metrics", false, `enable runtime-related prometheus metrics (not supported)`)
	fs.Bool("proxy-metrics", false, `enable toxiproxy-specific prometheus metrics (not supported)`)
	printVersion := fs.Bool("version", false, `print the version (default "false")`)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if *printVersion {
		fmt.Fprintf(stdout, "toxiproxy-server version %s\n", toxiproxy.Version)
		return nil
	}
	logger := zerolog.New(stdout).With().Caller().Timestamp().Logger()
	if val, ok := os.LookupEnv("LOG_LEVEL"); ok {
		if lvl, err := zerolog.ParseLevel(val); err == nil {
			logger = logger.Level(lvl)
		} else {
			logger.Err(err).Msgf("unknown LOG_LEVEL value: \"%s\"", val)
		}
	}
	logger.Info().Str("version", toxiproxy.Version).Msg("Starting Toxiproxy")
	server := toxiproxy.NewServer(toxiproxy.NewMetricsContainer(), logger)
	server.AuthToken = strings.TrimSpace(os.Getenv("TOXIPROXY_AUTH_TOKEN"))
	if *config != "" {
		server.PopulateConfig(*config)
	}
	done := make(chan error, 1)
	go func() { done <- server.Listen(net.JoinHostPort(*host, *port)) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	server.Logger.Info().Msg("Shutdown started")
	for _, p := range server.Collection.Proxies() {
		p.Stop()
	}
	if err := server.Shutdown(); err != nil {
		logger.Err(err).Msg("Shutdown finished with error")
	}
	return <-done
}
