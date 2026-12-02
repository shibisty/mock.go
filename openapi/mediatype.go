package openapi

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// contentType is the result of the content-type package's parse (1.0.5).
type contentType struct {
	Type       string
	Parameters map[string]string
	order      []string
}

var (
	ctParamRe = regexp.MustCompile(`^; *([!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+) *= *("(?:[\x0b\x20\x21\x23-\x5b\x5d-\x7e\x{80}-\x{ff}]|\\[\x0b\x20-\x{ff}])*"|[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+) *`)
	ctTypeRe  = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+/[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
	ctTokenRe = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)
	ctTextRe  = regexp.MustCompile(`^[\x0b\x20-\x7e\x{80}-\x{ff}]+$`)
	ctQescRe  = regexp.MustCompile(`\\([\x0b\x20-\x{ff}])`)
)

var errInvalidMediaType = errors.New("invalid media type")

// parseContentType is content-type's parse.
func parseContentType(header string) (*contentType, error) {
	if header == "" {
		return nil, errors.New("argument string is required")
	}
	index := strings.IndexByte(header, ';')
	typ := strings.TrimSpace(header)
	if index != -1 {
		typ = strings.TrimSpace(header[:index])
	}
	if !ctTypeRe.MatchString(typ) {
		return nil, errInvalidMediaType
	}
	ct := &contentType{Type: strings.ToLower(typ), Parameters: map[string]string{}}
	if index != -1 {
		for index < len(header) {
			m := ctParamRe.FindStringSubmatch(header[index:])
			if m == nil {
				return nil, errors.New("invalid parameter format")
			}
			index += len(m[0])
			key := strings.ToLower(m[1])
			value := m[2]
			if strings.HasPrefix(value, `"`) {
				value = value[1 : len(value)-1]
				if strings.Contains(value, `\`) {
					value = ctQescRe.ReplaceAllString(value, "$1")
				}
			}
			if _, seen := ct.Parameters[key]; !seen {
				ct.order = append(ct.order, key)
			}
			ct.Parameters[key] = value
		}
	}
	return ct, nil
}

// format is content-type's format.
func (ct *contentType) format() (string, error) {
	if !ctTypeRe.MatchString(ct.Type) {
		return "", errors.New("invalid type")
	}
	keys := make([]string, 0, len(ct.Parameters))
	for k := range ct.Parameters {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	s := ct.Type
	for _, k := range keys {
		if !ctTokenRe.MatchString(k) {
			return "", errors.New("invalid parameter name")
		}
		v := ct.Parameters[k]
		if !ctTokenRe.MatchString(v) {
			if v != "" && !ctTextRe.MatchString(v) {
				return "", errors.New("invalid parameter value")
			}
			v = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		}
		s += "; " + k + "=" + v
	}
	return s, nil
}

// ---- negotiator 0.6.3 (through accepts 1.3.8) ----

type acceptSpec struct {
	typ, subtype string
	params       map[string]string
	paramOrder   []string
	q            float64
	i            int
}

var simpleMediaTypeRe = regexp.MustCompile(`^\s*([^\s/;]+)/([^;\s]+)\s*(?:;(.*))?$`)

func quoteCount(s string) int { return strings.Count(s, `"`) }

func splitQuoted(s string, sep string) []string {
	parts := strings.Split(s, sep)
	out := []string{parts[0]}
	for _, p := range parts[1:] {
		if quoteCount(out[len(out)-1])%2 == 0 {
			out = append(out, p)
		} else {
			out[len(out)-1] += sep + p
		}
	}
	return out
}

func parseAcceptMediaType(s string, i int) *acceptSpec {
	m := simpleMediaTypeRe.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	spec := &acceptSpec{typ: m[1], subtype: m[2], params: map[string]string{}, q: 1, i: i}
	if m[3] != "" {
		params := splitQuoted(m[3], ";")
		for _, p := range params {
			p = strings.TrimSpace(p)
			key, val, hasVal := strings.Cut(p, "=")
			key = strings.ToLower(key)
			if hasVal && len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
				val = val[1 : len(val)-1]
			}
			if key == "q" {
				spec.q = parseFloatPrefix(val)
				break
			}
			if _, seen := spec.params[key]; !seen {
				spec.paramOrder = append(spec.paramOrder, key)
			}
			spec.params[key] = val
		}
	}
	return spec
}

// parseFloatPrefix is JavaScript's parseFloat.
func parseFloatPrefix(s string) float64 {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	re := regexp.MustCompile(`^[+-]?(Infinity|(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?)`)
	m := re.FindString(s)
	if m == "" {
		return nan()
	}
	if strings.HasSuffix(m, "Infinity") {
		if m[0] == '-' {
			return negInf()
		}
		return posInf()
	}
	f, _ := strconv.ParseFloat(m, 64)
	return f
}

func parseAccept(accept string) []*acceptSpec {
	var out []*acceptSpec
	for i, s := range splitQuoted(accept, ",") {
		if spec := parseAcceptMediaType(strings.TrimSpace(s), i); spec != nil {
			out = append(out, spec)
		}
	}
	return out
}

type priority struct {
	i, o int
	q    float64
	s    int
}

func specify(typ string, spec *acceptSpec, index int) *priority {
	p := parseAcceptMediaType(typ, 0)
	if p == nil {
		return nil
	}
	s := 0
	if strings.EqualFold(spec.typ, p.typ) {
		s |= 4
	} else if spec.typ != "*" {
		return nil
	}
	if strings.EqualFold(spec.subtype, p.subtype) {
		s |= 2
	} else if spec.subtype != "*" {
		return nil
	}
	if len(spec.paramOrder) > 0 {
		for _, k := range spec.paramOrder {
			if spec.params[k] != "*" && !strings.EqualFold(spec.params[k], p.params[k]) {
				return nil
			}
		}
		s |= 1
	}
	return &priority{i: index, o: spec.i, q: spec.q, s: s}
}

func preferredMediaTypes(accept string, provided []string) []string {
	accepts := parseAccept(accept)
	prios := make([]*priority, len(provided))
	for idx, t := range provided {
		best := &priority{o: -1}
		for _, a := range accepts {
			spec := specify(t, a, idx)
			if spec == nil {
				continue
			}
			var cmp float64
			if d := best.s - spec.s; d != 0 {
				cmp = float64(d)
			} else if d := best.q - spec.q; d != 0 {
				cmp = d
			} else {
				cmp = float64(best.o - spec.o)
			}
			if cmp < 0 {
				best = spec
			}
		}
		prios[idx] = best
	}
	var good []*priority
	for _, p := range prios {
		if p.q > 0 {
			good = append(good, p)
		}
	}
	sort.SliceStable(good, func(a, b int) bool {
		x, y := good[a], good[b]
		if x.q != y.q {
			return x.q > y.q
		}
		if x.s != y.s {
			return x.s > y.s
		}
		if x.o != y.o {
			return x.o < y.o
		}
		return x.i < y.i
	})
	out := make([]string, len(good))
	for k, p := range good {
		for idx := range prios {
			if prios[idx] == p {
				out[k] = provided[idx]
				break
			}
		}
	}
	return out
}

// acceptsType is accepts(req).type(types) for an Accept header value: the best of types,
// or "" when none is acceptable.
func acceptsType(accept string, types []string) (string, bool) {
	if len(types) == 0 {
		return "", false
	}
	if accept == "" {
		return types[0], true
	}
	var mimes []string
	var valid []string
	for _, t := range types {
		if strings.Contains(t, "/") {
			mimes = append(mimes, t)
			valid = append(valid, t)
		} else {
			mimes = append(mimes, "")
		}
	}
	best := preferredMediaTypes(accept, valid)
	if len(best) == 0 {
		return "", false
	}
	for i, m := range mimes {
		if m == best[0] {
			return types[i], true
		}
	}
	return "", false
}

// ---- media-typer 0.3.0 / type-is 1.6.18 ----

var mtTypeRe = regexp.MustCompile(`^ *([A-Za-z0-9][A-Za-z0-9!#$&^_-]{0,126})/([A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,126}) *$`)
var mtParamRe = regexp.MustCompile(`^; *([!#$%&'*+\-.0-9A-Z^_` + "`" + `a-z|~]+) *= *("(?:[ !\x23-\x5b\x5d-\x7e\x{80}-\x{ff}]|\\[\x20-\x7e])*"|[!#$%&'*+\-.0-9A-Z^_` + "`" + `a-z|~]+) *`)

// normalizeMediaType is type-is's tryNormalizeType: "type/subtype+suffix" in lower case,
// or "" when the value does not parse.
func normalizeMediaType(value string) string {
	if value == "" {
		return ""
	}
	typ := value
	index := strings.IndexByte(value, ';')
	if index != -1 {
		typ = value[:index]
	}
	m := mtTypeRe.FindStringSubmatch(strings.ToLower(typ))
	if m == nil {
		return ""
	}
	if index != -1 {
		for index < len(value) {
			pm := mtParamRe.FindStringSubmatch(value[index:])
			if pm == nil {
				return ""
			}
			index += len(pm[0])
		}
	}
	return m[1] + "/" + m[2]
}

func mimeMatch(expected, actual string) bool {
	if expected == "" {
		return false
	}
	ap := strings.Split(actual, "/")
	ep := strings.Split(expected, "/")
	if len(ap) != 2 || len(ep) != 2 {
		return false
	}
	if ep[0] != "*" && ep[0] != ap[0] {
		return false
	}
	if strings.HasPrefix(ep[1], "*+") {
		return len(ep[1]) <= len(ap[1])+1 && strings.HasSuffix(ap[1], ep[1][1:])
	}
	return ep[1] == "*" || ep[1] == ap[1]
}

// typeIs is type-is's is(value, types): the matching type (or the normalized value for
// wildcard types), "" when nothing matches.
func typeIs(value string, types ...string) string {
	val := normalizeMediaType(value)
	if val == "" {
		return ""
	}
	for _, t := range types {
		n := t
		switch {
		case t == "urlencoded":
			n = "application/x-www-form-urlencoded"
		case t == "multipart":
			n = "multipart/*"
		case strings.HasPrefix(t, "+"):
			n = "*/*" + t
		case !strings.Contains(t, "/"):
			n = ""
		}
		if mimeMatch(n, val) {
			if strings.HasPrefix(t, "+") || strings.Contains(t, "*") {
				return val
			}
			return t
		}
	}
	return ""
}

// ---- prism's wildcardMediaTypeMatch ----

var contentTypeSplitRe = regexp.MustCompile(`^(.+)/(?:(.+)\+)?(.+)$`)

func splitMediaType(mt string) (typ, subtype string, ok bool) {
	ct, err := parseContentType(mt)
	if err != nil {
		return "", "", false
	}
	m := contentTypeSplitRe.FindStringSubmatch(strings.ToLower(ct.Type))
	if m == nil {
		return "", "", false
	}
	return m[1], m[3], true
}

func wildcardMediaTypeMatch(a, b string) bool {
	at, as, ok1 := splitMediaType(a)
	bt, bs, ok2 := splitMediaType(b)
	if !ok1 || !ok2 {
		return false
	}
	return (at == bt || bt == "*") && (as == bs || bs == "*")
}
