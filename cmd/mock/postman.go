package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"mock/postman"
	"mock/presets/clickguard"
	"mock/presets/google"
	"mock/presets/openai"
	"mock/presets/stripe"
)

// postmanCommand is `mock postman <collection>`: the collection's examples, served as a
// Postman mock server serves them.
func postmanCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("postman", flag.ContinueOnError)
	fs.SetOutput(stderr)
	port := fs.Int("port", 4010, "port the server listens on")
	fs.IntVar(port, "p", 4010, "shorthand for --port")
	host := fs.String("host", "127.0.0.1", "host the server listens on")
	fs.StringVar(host, "h", "127.0.0.1", "shorthand for --host")
	env := fs.String("environment", "", "a Postman environment (exported JSON): its variables take precedence over the collection's")
	fs.StringVar(env, "e", "", "shorthand for --environment")
	matchBody := fs.Bool("match-body", false, "remove examples whose request body differs (x-mock-match-request-body overrides it)")
	matchHeaders := fs.String("match-headers", "", "comma-separated headers whose values examples must match (x-mock-match-request-headers overrides it)")
	delay := fs.Duration("delay", 0, "wait before every response, e.g. 300ms")
	cors := fs.Bool("cors", true, "answer CORS preflight requests and add CORS headers")
	seed := fs.String("seed", "", "seed for dynamic variables ({{$randomFullName}} ...), so they repeat from run to run")
	verbose := fs.String("verboseLevel", "info", "log level: info, or silent")
	fs.StringVar(verbose, "v", "info", "shorthand for --verboseLevel")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mock postman [options] <collection>")
		fs.PrintDefaults()
	}
	positional, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		fs.Usage()
		return errors.New("postman takes one collection")
	}
	logf := func(format string, a ...any) {
		if *verbose != "silent" {
			fmt.Fprintf(stdout, format+"\n", a...)
		}
	}
	data, err := loadDocument(ctx, positional[0])
	if err != nil {
		return err
	}
	c, err := postman.Parse(data)
	if err != nil {
		return err
	}
	opts := postman.MockOptions{MatchBody: *matchBody, Delay: *delay, NoCORS: !*cors, Seed: *seed}
	if *matchHeaders != "" {
		for _, h := range strings.Split(*matchHeaders, ",") {
			if h = strings.TrimSpace(h); h != "" {
				opts.MatchHeaders = append(opts.MatchHeaders, h)
			}
		}
	}
	if *env != "" {
		raw, err := loadDocument(ctx, *env)
		if err != nil {
			return err
		}
		if opts.Environment, err = postman.ParseEnvironment(raw); err != nil {
			return err
		}
	}
	logf("[CLI] awaiting  Starting mock…")
	m, err := postman.NewPostmanMock(c, opts)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(*host, strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	for _, e := range m.Examples() {
		logf("[CLI] info      %s", e)
	}
	return serveListener(ctx, ln, m, logf)
}

// parseInterspersed parses flags that may come before or after the positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	rest := args
	for {
		if err := fs.Parse(rest); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		rest = fs.Args()[1:]
	}
}

// convertCommand is `mock convert <document>`: an OpenAPI or Swagger document, or a
// preset's specification, converted to a Postman collection as Postman imports it.
func convertCommand(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("convert", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var o postman.ConvertOptions
	out := fs.String("output", "", "write the collection to this file (default: standard output)")
	fs.StringVar(out, "o", "", "shorthand for --output")
	fs.StringVar(&o.FolderStrategy, "folder-strategy", "Paths", "group requests by Paths or Tags")
	fs.BoolVar(&o.NestedFolderHierarchy, "nested-folders", false, "nest tag folders by their parent tags (OpenAPI 3.2)")
	fs.StringVar(&o.RequestNameSource, "request-name-source", "Fallback", "name requests by Fallback (summary, operationId, URL) or URL")
	fs.StringVar(&o.IndentCharacter, "indent-character", "Space", "indent generated bodies with Space or Tab")
	fs.StringVar(&o.ParametersResolution, "parameters-resolution", "Schema", "fill parameters and bodies from the Schema or from Examples")
	fs.StringVar(&o.PreferredRequestBodyType, "preferred-body-type", "first-listed", "request body among several media types: first-listed, x-www-form-urlencoded, form-data or raw")
	optional := fs.Bool("optional-parameters", true, "enable optional parameters")
	deprecated := fs.Bool("include-deprecated", true, "include deprecated operations and parameters")
	authInExample := fs.Bool("auth-in-examples", true, "include auth details in examples")
	fs.BoolVar(&o.KeepImplicitHeaders, "keep-implicit-headers", false, "keep Content-Type, Accept and Authorization headers")
	fs.BoolVar(&o.IncludeWebhooks, "include-webhooks", false, "add a folder for webhooks")
	fs.BoolVar(&o.AlwaysInheritAuthentication, "always-inherit-auth", false, "requests inherit the collection's auth")
	fs.StringVar(&o.Seed, "seed", "", "seed for generated values and IDs, so the collection repeats from run to run")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mock convert [options] <document>")
		fmt.Fprintln(stderr, "  <document> is an OpenAPI 3.x or Swagger 2.0 file or URL, or a preset: openai, clickguard,")
		fmt.Fprintln(stderr, "  stripe, stripe:beta, google:<api> ("+strings.Join(google.APIs(), ", ")+")")
		fs.PrintDefaults()
	}
	positional, err := parseInterspersed(fs, args)
	if err != nil {
		return err
	}
	if len(positional) != 1 {
		fs.Usage()
		return errors.New("convert takes one document")
	}
	o.DisableOptionalParameters = !*optional
	o.ExcludeDeprecated = !*deprecated
	o.ExcludeAuthInfoInExample = !*authInExample
	doc, err := presetDocument(ctx, positional[0])
	if err != nil {
		return err
	}
	c, err := postman.FromOpenAPI(doc, o)
	if err != nil {
		return err
	}
	data := append(c.Indent("\t"), '\n')
	if *out == "" {
		_, err = stdout.Write(data)
		return err
	}
	return os.WriteFile(*out, data, 0o644)
}

// presetDocument is a preset's OpenAPI document, or the document at src.
func presetDocument(ctx context.Context, src string) ([]byte, error) {
	switch {
	case src == "openai":
		return openai.Spec(), nil
	case src == "clickguard":
		return clickguard.Spec(), nil
	case src == "stripe":
		return stripe.Spec(false), nil
	case src == "stripe:beta":
		return stripe.Spec(true), nil
	case strings.HasPrefix(src, "google:"):
		return google.OpenAPI(strings.TrimPrefix(src, "google:"))
	}
	return loadDocument(ctx, src)
}
