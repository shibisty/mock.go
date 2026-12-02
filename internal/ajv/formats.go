package ajv

import (
	"math"
	"regexp"
	"strings"

	"mock/internal/jsonv"
	"mock/internal/jsregex"
)

// matcher is a compiled pattern.
type matcher interface{ MatchString(string) bool }

// pattern compiles a JavaScript regular expression (as `new RegExp(p, "u")`) into Go's
// syntax. It returns nil when the expression cannot be translated. With Options.JSRegexp
// the u-mode syntax is checked first, and the patterns RE2 cannot run (lookaround,
// back-references) are run by a backtracking matcher.
func (v *validator) pattern(p string) matcher {
	if re, ok := v.patterns[p]; ok {
		return re
	}
	var m matcher
	if v.opts.JSRegexp {
		js, err := jsregex.Compile(p)
		if err == nil {
			m = js
			if re, err := regexp.Compile(translateJSRegexp(p)); err == nil && !unsupportedRe.MatchString(p) {
				m = re
			}
		}
	} else if re, err := regexp.Compile(translateJSRegexp(p)); err == nil {
		m = re
	}
	v.patterns[p] = m
	return m
}

var unsupportedRe = regexp.MustCompile(`\(\?[=!]|\(\?<[=!]|\\[1-9]|\\k<`)

// unsupportedPattern reports whether p uses JavaScript features Go's RE2 lacks
// (lookaround, back-references); such patterns are skipped instead of failing the schema
// (unless Options.JSRegexp runs them).
func (v *validator) unsupportedPattern(p string) bool {
	return !v.opts.JSRegexp && unsupportedRe.MatchString(p)
}

// translateJSRegexp rewrites the JavaScript escapes RE2 spells differently.
func translateJSRegexp(p string) string {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c != '\\' || i+1 >= len(p) {
			b.WriteByte(c)
			continue
		}
		n := p[i+1]
		switch {
		case n == 'u' && i+2 < len(p) && p[i+2] == '{':
			end := strings.IndexByte(p[i:], '}')
			if end > 0 {
				b.WriteString(`\x{` + p[i+3:i+end] + `}`)
				i += end
				continue
			}
		case n == 'u' && i+5 < len(p):
			b.WriteString(`\x{` + p[i+2:i+6] + `}`)
			i += 5
			continue
		case n == '/':
			b.WriteString(`/`)
			i++
			continue
		}
		b.WriteByte(c)
		b.WriteByte(n)
		i++
	}
	return b.String()
}

var (
	reDate      = regexp.MustCompile(`^(\d\d\d\d)-(\d\d)-(\d\d)$`)
	reTime      = regexp.MustCompile(`(?i)^(\d\d):(\d\d):(\d\d)(\.\d+)?(z|[+-]\d\d(?::?\d\d)?)?$`)
	reDTSep     = regexp.MustCompile(`(?i)t|\s`)
	reTZ        = regexp.MustCompile(`^[Zz]$`)
	rePlusMinus = regexp.MustCompile(`^[+-]`)
	reISOTime   = regexp.MustCompile(`^[+-](?:[01][0-9]|2[0-4])(?::?[0-5][0-9])?$`)

	reDuration    = regexp.MustCompile(`^P((\d+Y)?(\d+M)?(\d+D)?(T(\d+H)?(\d+M)?(\d+S)?)?|(\d+W)?)$`)
	reURIRef      = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+\-.]*:)?(?:/?/(?:(?:[a-z0-9\-._~!$&'()*+,;=:]|%[0-9a-f]{2})*@)?(?:\[(?:(?:(?:(?:[0-9a-f]{1,4}:){6}|::(?:[0-9a-f]{1,4}:){5}|(?:[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){4}|(?:(?:[0-9a-f]{1,4}:){0,1}[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){3}|(?:(?:[0-9a-f]{1,4}:){0,2}[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){2}|(?:(?:[0-9a-f]{1,4}:){0,3}[0-9a-f]{1,4})?::[0-9a-f]{1,4}:|(?:(?:[0-9a-f]{1,4}:){0,4}[0-9a-f]{1,4})?::)(?:[0-9a-f]{1,4}:[0-9a-f]{1,4}|(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?))|(?:(?:[0-9a-f]{1,4}:){0,5}[0-9a-f]{1,4})?::[0-9a-f]{1,4}|(?:(?:[0-9a-f]{1,4}:){0,6}[0-9a-f]{1,4})?::)|[Vv][0-9a-f]+\.[a-z0-9\-._~!$&'()*+,;=:]+)\]|(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?)|(?:[a-z0-9\-._~!$&'"()*+,;=]|%[0-9a-f]{2})*)(?::\d*)?(?:/(?:[a-z0-9\-._~!$&'"()*+,;=:@]|%[0-9a-f]{2})*)*|/(?:(?:[a-z0-9\-._~!$&'"()*+,;=:@]|%[0-9a-f]{2})+(?:/(?:[a-z0-9\-._~!$&'"()*+,;=:@]|%[0-9a-f]{2})*)*)?|(?:[a-z0-9\-._~!$&'"()*+,;=:@]|%[0-9a-f]{2})+(?:/(?:[a-z0-9\-._~!$&'"()*+,;=:@]|%[0-9a-f]{2})*)*)?(?:\?(?:[a-z0-9\-._~!$&'"()*+,;=:@/?]|%[0-9a-f]{2})*)?(?:#(?:[a-z0-9\-._~!$&'"()*+,;=:@/?]|%[0-9a-f]{2})*)?$`)
	reURITemplate = regexp.MustCompile(`(?i)^(?:(?:[^\x00-\x20"'<>%\\^` + "`" + `{|}]|%[0-9a-f]{2})|\{[+#./;?&=,!@|]?(?:[a-z0-9_]|%[0-9a-f]{2})+(?::[1-9][0-9]{0,3}|\*)?(?:,(?:[a-z0-9_]|%[0-9a-f]{2})+(?::[1-9][0-9]{0,3}|\*)?)*\})*$`)
	reURL         = regexp.MustCompile(`(?i)^(?:https?|ftp)://(?:\S+(?::\S*)?@)?(?:((?:[1-9]\d?|1\d\d|2[01]\d|22[0-3])(?:\.(?:1?\d{1,2}|2[0-4]\d|25[0-5])){2}(?:\.(?:[1-9]\d?|1\d\d|2[0-4]\d|25[0-4])))|(?:(?:[a-z0-9\x{00a1}-\x{ffff}]+-)*[a-z0-9\x{00a1}-\x{ffff}]+)(?:\.(?:[a-z0-9\x{00a1}-\x{ffff}]+-)*[a-z0-9\x{00a1}-\x{ffff}]+)*(?:\.(?:[a-z\x{00a1}-\x{ffff}]{2,})))(?::\d{2,5})?(?:/[^\s]*)?$`)
	rePrivateIP   = regexp.MustCompile(`^(?:(?:10|127)(?:\.\d{1,3}){3}|(?:169\.254|192\.168)(?:\.\d{1,3}){2}|172\.(?:1[6-9]|2\d|3[0-1])(?:\.\d{1,3}){2})`)
	reEmail       = regexp.MustCompile("(?i)^[a-z0-9!#$%&'*+/=?^_`{|}~-]+(?:\\.[a-z0-9!#$%&'*+/=?^_`{|}~-]+)*@(?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\\.)+[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$")
	reHostname    = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[-0-9a-z]{0,61}[0-9a-z])?)*\.?$`)
	reIPv4        = regexp.MustCompile(`^(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?)$`)
	reIPv6        = regexp.MustCompile(`(?i)^((([0-9a-f]{1,4}:){7}([0-9a-f]{1,4}|:))|(([0-9a-f]{1,4}:){6}(:[0-9a-f]{1,4}|((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3})|:))|(([0-9a-f]{1,4}:){5}(((:[0-9a-f]{1,4}){1,2})|:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3})|:))|(([0-9a-f]{1,4}:){4}(((:[0-9a-f]{1,4}){1,3})|((:[0-9a-f]{1,4})?:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}))|:))|(([0-9a-f]{1,4}:){3}(((:[0-9a-f]{1,4}){1,4})|((:[0-9a-f]{1,4}){0,2}:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}))|:))|(([0-9a-f]{1,4}:){2}(((:[0-9a-f]{1,4}){1,5})|((:[0-9a-f]{1,4}){0,3}:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}))|:))|(([0-9a-f]{1,4}:){1}(((:[0-9a-f]{1,4}){1,6})|((:[0-9a-f]{1,4}){0,4}:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}))|:))|(:(((:[0-9a-f]{1,4}){1,7})|((:[0-9a-f]{1,4}){0,5}:((25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(\.(25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)){3}))|:)))$`)
	reUUID        = regexp.MustCompile(`(?i)^(?:urn:uuid:)?[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)
	reJSONPointer = regexp.MustCompile(`^(?:/(?:[^~/]|~0|~1)*)*$`)
	reJSONPtrFrag = regexp.MustCompile(`(?i)^#(?:/(?:[a-z0-9_\-.!$&'()*+,;:=@]|%[0-9a-f]{2}|~0|~1)*)*$`)
	reRelJSONPtr  = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:#|(?:/(?:[^~/]|~0|~1)*)*)$`)
	reByte        = regexp.MustCompile(`(?m)^(?:[A-Za-z0-9+/]{4})*(?:[A-Za-z0-9+/]{2}==|[A-Za-z0-9+/]{3}=)?$`)
	reNotURIFrag  = regexp.MustCompile(`/|:`)
	reZAnchor     = regexp.MustCompile(`[^\\]\\Z`)
	reURI         = regexp.MustCompile(`(?i)^(?:[a-z][a-z0-9+\-.]*:)(?:/?/(?:(?:[a-z0-9\-._~!$&'()*+,;=:]|%[0-9a-f]{2})*@)?(?:\[(?:(?:(?:(?:[0-9a-f]{1,4}:){6}|::(?:[0-9a-f]{1,4}:){5}|(?:[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){4}|(?:(?:[0-9a-f]{1,4}:){0,1}[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){3}|(?:(?:[0-9a-f]{1,4}:){0,2}[0-9a-f]{1,4})?::(?:[0-9a-f]{1,4}:){2}|(?:(?:[0-9a-f]{1,4}:){0,3}[0-9a-f]{1,4})?::[0-9a-f]{1,4}:|(?:(?:[0-9a-f]{1,4}:){0,4}[0-9a-f]{1,4})?::)(?:[0-9a-f]{1,4}:[0-9a-f]{1,4}|(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?))|(?:(?:[0-9a-f]{1,4}:){0,5}[0-9a-f]{1,4})?::[0-9a-f]{1,4}|(?:(?:[0-9a-f]{1,4}:){0,6}[0-9a-f]{1,4})?::)|[Vv][0-9a-f]+\.[a-z0-9\-._~!$&'()*+,;=:]+)\]|(?:(?:25[0-5]|2[0-4]\d|[01]?\d\d?)\.){3}(?:25[0-5]|2[0-4]\d|[01]?\d\d?)|(?:[a-z0-9\-._~!$&'()*+,;=]|%[0-9a-f]{2})*)(?::\d*)?(?:/(?:[a-z0-9\-._~!$&'()*+,;=:@]|%[0-9a-f]{2})*)*|/(?:(?:[a-z0-9\-._~!$&'()*+,;=:@]|%[0-9a-f]{2})+(?:/(?:[a-z0-9\-._~!$&'()*+,;=:@]|%[0-9a-f]{2})*)*)?|(?:[a-z0-9\-._~!$&'()*+,;=:@]|%[0-9a-f]{2})+(?:/(?:[a-z0-9\-._~!$&'()*+,;=:@]|%[0-9a-f]{2})*)*)(?:\?(?:[a-z0-9\-._~!$&'()*+,;=:@/?]|%[0-9a-f]{2})*)?(?:#(?:[a-z0-9\-._~!$&'()*+,;=:@/?]|%[0-9a-f]{2})*)?$`)
)

var days = []int{0, 31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

func isLeapYear(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func validDate(s string) bool {
	m := reDate.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	y, mo, d := atoi(m[1]), atoi(m[2]), atoi(m[3])
	if mo < 1 || mo > 12 || d < 1 {
		return false
	}
	max := days[mo]
	if mo == 2 && isLeapYear(y) {
		max = 29
	}
	return d <= max
}

func validTime(s string, withTZ bool, prism bool) bool {
	m := reTime.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	h, mi, sec := atoi(m[1]), atoi(m[2]), atoi(m[3])
	tz := m[5]
	if !((h <= 23 && mi <= 59 && sec <= 59) || (h == 23 && mi == 59 && sec == 60)) {
		return false
	}
	if !withTZ {
		return true
	}
	if !prism {
		return tz != ""
	}
	return reTZ.MatchString(tz) || (rePlusMinus.MatchString(tz) && validTime(tz[1:]+":00", false, true)) || reISOTime.MatchString(tz)
}

// validDateTime is Prism's date_time (ajv-formats' with the time zone fix).
func validDateTime(s string) bool {
	parts := reDTSep.Split(s, -1)
	return len(parts) == 2 && validDate(parts[0]) && validTime(parts[1], true, true)
}

func validHostname(s string) bool {
	n := len([]rune(s))
	if strings.ContainsAny(s, "\n\r  ") {
		return false
	}
	if !(n >= 1 && n <= 253 || n == 254 && strings.HasSuffix(s, ".")) {
		return false
	}
	return reHostname.MatchString(s)
}

func validDuration(s string) bool {
	if s == "P" || !reDuration.MatchString(s) {
		return false
	}
	if i := strings.IndexByte(s, 'T'); i >= 0 {
		return i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9'
	}
	return true
}

func validURL(s string) bool {
	m := reURL.FindStringSubmatch(s)
	if m == nil {
		return false
	}
	// the negative lookaheads of ajv-formats: no private network addresses
	rest := s[strings.Index(s, "://")+3:]
	if at := strings.LastIndex(strings.SplitN(rest, "/", 2)[0], "@"); at >= 0 {
		rest = rest[at+1:]
	}
	return !rePrivateIP.MatchString(rest)
}

func (v *validator) validRegex(s string) bool {
	if reZAnchor.MatchString(s) {
		return false
	}
	return v.pattern(s) != nil || v.unsupportedPattern(s)
}

// format is the format keyword: formats of ajv-formats (full mode) with Prism's date-time.
func (v *validator) format(s *jsonv.Object, val, data any, st state, groupType string) bool {
	name, ok := val.(string)
	if !ok {
		return true
	}
	fmtType := "string"
	var valid bool
	switch name {
	case "int32", "int64", "float", "double":
		fmtType = "number"
	}
	if fmtType != groupType {
		return true
	}
	if fmtType == "number" {
		n := data.(float64)
		isInt := !math.IsInf(n, 0) && !math.IsNaN(n) && n == math.Trunc(n)
		switch name {
		case "int32":
			valid = isInt && n <= math.MaxInt32 && n >= math.MinInt32
		case "int64":
			valid = isInt
		default:
			valid = true
		}
	} else {
		str := data.(string)
		switch name {
		case "date":
			valid = validDate(str)
		case "time":
			valid = validTime(str, false, false)
		case "date-time":
			if v.opts.AjvFormats {
				parts := reDTSep.Split(str, -1)
				valid = len(parts) == 2 && validDate(parts[0]) && validTime(parts[1], false, false)
			} else {
				valid = validDateTime(str)
			}
		case "duration":
			valid = validDuration(str)
		case "uri":
			valid = reNotURIFrag.MatchString(str) && reURI.MatchString(str)
		case "uri-reference":
			valid = reURIRef.MatchString(str)
		case "uri-template":
			valid = reURITemplate.MatchString(str)
		case "url":
			valid = validURL(str)
		case "email":
			valid = reEmail.MatchString(str)
		case "hostname":
			valid = validHostname(str)
		case "ipv4":
			valid = reIPv4.MatchString(str)
		case "ipv6":
			valid = reIPv6.MatchString(str)
		case "regex":
			valid = v.validRegex(str)
		case "uuid":
			valid = reUUID.MatchString(str)
		case "json-pointer":
			valid = reJSONPointer.MatchString(str)
		case "json-pointer-uri-fragment":
			valid = reJSONPtrFrag.MatchString(str)
		case "relative-json-pointer":
			valid = reRelJSONPtr.MatchString(str)
		case "byte":
			valid = reByte.MatchString(str)
		default:
			return true // password, binary and unknown formats
		}
	}
	if !valid {
		v.report(st, "format", `must match format "`+name+`"`, nil)
	}
	return valid
}

// CompileJS compiles a JavaScript regular expression source (new RegExp(p)) into Go's
// syntax. It returns nil when RE2 cannot express it (lookaround, back-references).
func CompileJS(p string) *regexp.Regexp {
	if unsupportedRe.MatchString(p) {
		return nil
	}
	re, err := regexp.Compile(translateJSRegexp(p))
	if err != nil {
		return nil
	}
	return re
}
