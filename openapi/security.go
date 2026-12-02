package openapi

import (
	"encoding/base64"
	"regexp"
	"strings"

	"mock/internal/jsonv"
)

// Diagnostic severities (@stoplight/types DiagnosticSeverity).
const (
	SeverityError       = 0
	SeverityWarning     = 1
	SeverityInformation = 2
	SeverityHint        = 3
)

var severityNames = []string{"Error", "Warning", "Information", "Hint"}

// Diagnostic is IPrismDiagnostic: one validation finding.
type Diagnostic struct {
	Path     []string // nil when the finding has no location
	Code     any      // string, int or nil
	Message  string
	Severity int
	Tags     []string
}

// object renders the diagnostic the way the http server and the 422 response do:
// {location, severity, code, message}, with prefix put in front of the location.
func (d Diagnostic) object(prefix []string) *jsonv.Object {
	o := jsonv.NewObject()
	if prefix != nil {
		loc := make([]any, 0, len(prefix)+len(d.Path))
		for _, p := range prefix {
			loc = append(loc, p)
		}
		for _, p := range d.Path {
			loc = append(loc, p)
		}
		o.Set("location", loc)
	} else if d.Path != nil {
		loc := make([]any, len(d.Path))
		for i, p := range d.Path {
			loc[i] = p
		}
		o.Set("location", loc)
	}
	o.Set("severity", severityNames[d.Severity])
	switch c := d.Code.(type) {
	case int:
		o.Set("code", float64(c))
	case string:
		o.Set("code", c)
	}
	o.Set("message", d.Message)
	return o
}

func unauthorised(msg string) Diagnostic {
	d := Diagnostic{Severity: SeverityError, Message: "Invalid security scheme used", Code: 401, Tags: []string{}}
	if msg != "" {
		d.Tags = []string{msg}
	}
	return d
}

// securityHandler returns nil when the request satisfies the scheme.
type securityHandler func(req *request, name string) *Diagnostic

func when(cond bool, msg string) *Diagnostic {
	if cond {
		return nil
	}
	d := unauthorised(msg)
	return &d
}

var bearerRe = regexp.MustCompile(`^Bearer\s.+$`)

func bearerLike(msg string) securityHandler {
	return func(req *request, _ string) *Diagnostic {
		auth, ok := req.header("authorization")
		return when(ok && bearerRe.MatchString(auth), msg)
	}
}

const basicWWWAuthenticate = `Basic realm="*"`
const digestWWWAuthenticate = `Digest realm="*", nonce="abc123"`

func genRespForScheme(isScheme, credsGiven bool, msg string) *Diagnostic {
	if !isScheme {
		d := unauthorised(msg)
		return &d
	}
	return when(credsGiven, "")
}

func httpBasic(req *request, _ string) *Diagnostic {
	auth, _ := req.header("authorization")
	if auth == "" {
		d := unauthorised(basicWWWAuthenticate)
		return &d
	}
	parts := strings.Split(auth, " ")
	scheme := parts[0]
	token := ""
	if len(parts) > 1 {
		token = parts[1]
	}
	given := token != "" && len(strings.Split(string(decodeBase64Loose(token)), ":")) == 2
	return genRespForScheme(strings.ToLower(scheme) == "basic", given, basicWWWAuthenticate)
}

// decodeBase64Loose is Buffer.from(s, 'base64'): it skips characters outside the
// alphabet and stops at the first padding.
func decodeBase64Loose(s string) []byte {
	var clean strings.Builder
	for _, c := range s {
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '+', c == '/':
			clean.WriteRune(c)
		case c == '-':
			clean.WriteRune('+')
		case c == '_':
			clean.WriteRune('/')
		case c == '=':
			goto done
		}
	}
done:
	t := clean.String()
	if len(t)%4 == 1 {
		t = t[:len(t)-1]
	}
	b, _ := base64.RawStdEncoding.DecodeString(t)
	return b
}

var digestParamRe = regexp.MustCompile(`(?:'|")([a-z0-9]*)(?:'|")`)

func httpDigest(req *request, _ string) *Diagnostic {
	auth, _ := req.header("authorization")
	if auth == "" {
		d := unauthorised(digestWWWAuthenticate)
		return &d
	}
	parts := strings.Split(auth, " ")
	info := parts[1:]
	joined := strings.Join(info, "")
	given := len(info) > 0
	for _, k := range []string{"username=", "realm=", "nonce=", "uri=", "response="} {
		if !strings.Contains(joined, k) {
			given = false
		}
	}
	for _, p := range info {
		if !digestParamRe.MatchString(p) {
			given = false
		}
	}
	return genRespForScheme(strings.ToLower(parts[0]) == "digest", given, digestWWWAuthenticate)
}

func apiKeyInCookie(req *request, name string) *Diagnostic {
	cookie, ok := req.header("cookie")
	found := ok && regexp.MustCompile(regexp.QuoteMeta(name)+"=.+").MatchString(cookie)
	return when(found, "")
}

func apiKeyInHeader(req *request, name string) *Diagnostic {
	v, ok := req.header(strings.ToLower(name))
	return when(ok && v != "", "")
}

func apiKeyInQuery(req *request, name string) *Diagnostic {
	v, ok := req.query.Get(name)
	return when(ok && jsonv.Truthy(v), "")
}

func noneHandler(req *request) *Diagnostic {
	_, ok := req.header("authorization")
	return when(!ok, "None")
}

func findSecurityHandler(s *SecurityScheme) (securityHandler, *Diagnostic) {
	unsupported := func(what string) *Diagnostic {
		return &Diagnostic{Message: "We currently do not support this type of security scheme: " + what, Severity: SeverityWarning}
	}
	switch s.Type {
	case "http":
		switch s.Scheme {
		case "basic":
			return httpBasic, nil
		case "digest":
			return httpDigest, nil
		case "bearer":
			return bearerLike("Bearer"), nil
		}
		return nil, unsupported("http/" + s.Scheme)
	case "apiKey":
		switch s.In {
		case "cookie":
			return apiKeyInCookie, nil
		case "header":
			return apiKeyInHeader, nil
		case "query":
			return apiKeyInQuery, nil
		}
		return nil, unsupported("apiKey/" + s.In)
	case "oauth2":
		return bearerLike("OAuth2"), nil
	case "openIdConnect":
		return bearerLike("OpenID"), nil
	}
	return nil, unsupported(s.Type)
}

// validateSecurity is prism-http's validateSecurity: the request must satisfy one of the
// requirements; a failure reports the first requirement's first failure, tagged with
// every failure's WWW-Authenticate challenge.
func validateSecurity(op *Operation, req *request) []Diagnostic {
	if len(op.Security) == 0 {
		return nil
	}
	var all []Diagnostic
	for _, requirement := range op.Security {
		var failures []Diagnostic
		for _, scheme := range requirement {
			handler, diag := findSecurityHandler(scheme)
			if diag == nil {
				diag = handler(req, scheme.Name)
			}
			if diag != nil {
				failures = append(failures, *diag)
			}
		}
		if len(requirement) == 0 {
			if d := noneHandler(req); d != nil {
				failures = append(failures, *d)
			}
		}
		if len(failures) == 0 {
			return nil // this requirement is satisfied
		}
		all = append(all, failures...)
	}
	first := all[0]
	var tags []string
	for _, d := range all {
		tags = append(tags, d.Tags...)
	}
	first.Tags = tags
	if first.Tags == nil {
		first.Tags = []string{}
	}
	return []Diagnostic{first}
}
