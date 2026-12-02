package oauth2

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"mock/internal/jsonv"
)

const cliName = "oauth2-mock-server"

// CLIUsage is the help of the command.
const CLIUsage = `Usage: oauth2-mock-server [options]
       oauth2-mock-server -a localhost -p 8080

Options:
  -h, --help                   Shows this help information.
  -a <address>                 Address on which the server will listen for connections.
                               If omitted, the server will accept connections on [::]
                               if IPv6 is available, or 0.0.0.0 otherwise.
  -p <port>                    TCP port on which the server will listen for connections.
                               If omitted, 8080 will be used.
                               If 0 is provided, the operating system will assign
                               an arbitrary unused port.
  --issuer-url-trailing-slash  Adds a trailing slash to the issuer url.
  -c <cert>                    Optional file path to an SSL cert. Both cert and key need
                               to be supplied to enable SSL.
  -k <key>                     Optional file path to an SSL key. Both key and cert need
                               to be supplied to enable SSL.
  --jwk <filename>             Adds a JSON-formatted key to the server's keystore.
                               Can be specified many times.
  --save-jwk                   Saves all the keys in the keystore as "{kid}.json".

If no keys are added via the --jwk option, a new random RSA key
will be generated. This key can then be saved to disk with the --save-jwk
for later reuse.
`

type cliOptions struct {
	host, cert, key string
	port            int
	keys            []*Object
	saveJWK         bool
	trailingSlash   bool
}

// writeFile saves keys (a variable for tests).
var writeFile = func(name string, data []byte) error { return os.WriteFile(name, data, 0o644) }

// CLI is oauth2-mock-server's command line: it starts a server and returns it (nil for
// --help). Messages go to stdout; a bad option is written to stderr and returned.
func CLI(args []string, stdout, stderr io.Writer) (*Server, error) {
	opts, err := parseCLIArgs(args)
	if err != nil {
		fmt.Fprintln(stderr, err.Error())
		return nil, err
	}
	if opts == nil {
		fmt.Fprint(stdout, CLIUsage)
		return nil, nil
	}
	return startCLIServer(opts, stdout)
}

func shift(args *[]string) (string, error) {
	if len(*args) == 0 {
		return "", &AssertionError{Message: "Empty array"}
	}
	v := (*args)[0]
	*args = (*args)[1:]
	return v, nil
}

func parseCLIArgs(args []string) (*cliOptions, error) {
	opts := &cliOptions{port: 8080}
	args = append([]string(nil), args...)
	for len(args) > 0 {
		arg, _ := shift(&args)
		next := func() (string, error) { return shift(&args) }
		var err error
		switch arg {
		case "-h", "--help":
			return nil, nil
		case "-a":
			opts.host, err = next()
		case "-p":
			var v string
			if v, err = next(); err == nil {
				opts.port, err = parsePort(v)
			}
		case "-c":
			opts.cert, err = next()
		case "-k":
			opts.key, err = next()
		case "--jwk":
			var file string
			if file, err = next(); err == nil {
				var key *Object
				if key, err = readJSONFromFile(file); err == nil {
					opts.keys = append(opts.keys, key)
				}
			}
		case "--save-jwk":
			opts.saveJWK = true
		case "--issuer-url-trailing-slash":
			opts.trailingSlash = true
		default:
			return nil, fmt.Errorf("Unrecognized option '%s'.", arg)
		}
		if err != nil {
			return nil, err
		}
	}
	return opts, nil
}

// parsePort is parseInt(port, 10) with the range check.
func parsePort(s string) (int, error) {
	t := strings.TrimLeft(s, " \t\n\r\f\v")
	sign := 1
	if strings.HasPrefix(t, "-") || strings.HasPrefix(t, "+") {
		if t[0] == '-' {
			sign = -1
		}
		t = t[1:]
	}
	i := 0
	for i < len(t) && t[i] >= '0' && t[i] <= '9' {
		i++
	}
	n, err := strconv.Atoi(t[:i])
	if err != nil || sign*n < 0 || sign*n > 65535 {
		return 0, errors.New("Invalid port number.")
	}
	return sign * n, nil
}

func readJSONFromFile(path string) (*Object, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := jsonv.Parse(string(b))
	if err != nil {
		return nil, err
	}
	o, ok := v.(*Object)
	if !ok {
		return nil, &AssertionError{Message: fmt.Sprintf(`File "%s" doesn't contain a properly JSON serialized object.`, path)}
	}
	return o, nil
}

func startCLIServer(opts *cliOptions, stdout io.Writer) (*Server, error) {
	trailing := opts.trailingSlash
	srv, err := NewServer(Options{KeyFile: opts.key, CertFile: opts.cert, TrailingSlash: &trailing})
	if err != nil {
		return nil, err
	}
	for _, k := range opts.keys {
		jwk, err := srv.Issuer().Keys().Add(k)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(stdout, "Added key with kid %q\n", jwk.Kid())
	}
	if len(opts.keys) == 0 {
		jwk, err := srv.Issuer().Keys().Generate("RS256")
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(stdout, "Generated new RSA key with kid %q\n", jwk.Kid())
	}
	if opts.saveJWK {
		for _, k := range srv.Issuer().Keys().Keys(true) {
			name := k.Kid() + ".json"
			s, _ := jsonv.StringifyIndent(k.obj, "  ")
			if err := writeFile(name, []byte(s)); err != nil {
				return nil, err
			}
			fmt.Fprintf(stdout, "JSON web key written to file %q.\n", name)
		}
	}
	if err := srv.Start(opts.port, opts.host); err != nil {
		return nil, err
	}
	addr, _ := srv.Address()
	host := addr.IP.String()
	if addr.IP.To4() == nil {
		host = "[" + host + "]"
	}
	fmt.Fprintf(stdout, "OAuth 2 server listening on http://%s:%d\n", host, addr.Port)
	issuer, _ := srv.Issuer().URL()
	fmt.Fprintf(stdout, "OAuth 2 issuer is %s\n", issuer)
	return srv, nil
}
