// Package whatwg implements the parts of the WHATWG URL Standard (https://url.spec.whatwg.org/)
// that mock needs to behave like MSW: URL parsing and serialization as done by `new URL()`
// in browsers and Node.js. It is a port of jsdom's whatwg-url (MIT), checked against the
// web-platform-tests URL test data.
//
// Not ported yet: domain-to-ASCII for non-ASCII host names (UTS #46). Parsing such a URL
// returns ErrIDNA. ASCII host names follow the standard exactly (they are lower-cased).
package whatwg

import (
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ErrInvalid is returned for input the URL parser rejects ("TypeError: Invalid URL").
var ErrInvalid = errors.New("invalid URL")

// ErrIDNA is returned for a host name that needs UTS #46 processing, which is not ported.
var ErrIDNA = errors.New("non-ASCII host names are not supported")

// HostKind says what a URL's host is.
type HostKind int

const (
	HostDomain HostKind = iota // a domain, or an opaque host of a non-special URL
	HostIPv4
	HostIPv6
)

// Host is a parsed host.
type Host struct {
	Kind HostKind
	Name string    // HostDomain; may be "" (an empty host)
	IPv4 uint32    // HostIPv4
	IPv6 [8]uint16 // HostIPv6
}

// URL is a parsed URL record.
type URL struct {
	Scheme   string
	Username string
	Password string
	Host     *Host // nil: no host
	Port     int   // -1: no port
	// Path holds the segments; an opaque path (e.g. "mailto:x") is in OpaquePath.
	Path       []string
	Opaque     bool
	OpaquePath string
	Query      *string
	Fragment   *string
}

var specialSchemes = map[string]int{"ftp": 21, "file": -1, "http": 80, "https": 443, "ws": 80, "wss": 443}

func isSpecialScheme(s string) bool {
	_, ok := specialSchemes[s]
	return ok
}

func defaultPort(s string) int {
	if p, ok := specialSchemes[s]; ok {
		return p
	}
	return -1
}

// Special reports whether the URL's scheme is special (http, https, ws, wss, ftp, file).
func (u *URL) Special() bool { return isSpecialScheme(u.Scheme) }

func (u *URL) includesCredentials() bool { return u.Username != "" || u.Password != "" }

// Parse parses input against an optional base URL, like `new URL(input, base)`.
func Parse(input string, base *URL) (*URL, error) {
	m := &machine{base: base, url: &URL{Port: -1, Path: []string{}}}
	input = trimControlChars(input)
	input = trimTabAndNewline(input)
	m.input = []rune(input)
	m.state = stSchemeStart
	for m.pointer = 0; m.pointer <= len(m.input); m.pointer++ {
		c := eof
		if m.pointer < len(m.input) {
			c = m.input[m.pointer]
		}
		ok, err := m.step(c)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
	}
	return m.url, nil
}

// ParseString parses input against an optional base URL string.
func ParseString(input, base string) (*URL, error) {
	var b *URL
	if base != "" {
		var err error
		if b, err = Parse(base, nil); err != nil {
			return nil, err
		}
	}
	return Parse(input, b)
}

const eof rune = -1

type state int

const (
	stSchemeStart state = iota
	stScheme
	stNoScheme
	stSpecialRelativeOrAuthority
	stPathOrAuthority
	stRelative
	stRelativeSlash
	stSpecialAuthoritySlashes
	stSpecialAuthorityIgnoreSlashes
	stAuthority
	stHost
	stPort
	stFile
	stFileSlash
	stFileHost
	stPathStart
	stPath
	stOpaquePath
	stQuery
	stFragment
)

type machine struct {
	input            []rune
	pointer          int
	base             *URL
	url              *URL
	state            state
	buffer           strings.Builder
	atSignSeen       bool
	insideBrackets   bool
	passwordTokenSee bool
}

func (m *machine) at(i int) rune {
	if i >= 0 && i < len(m.input) {
		return m.input[i]
	}
	return eof
}

// step runs one state for code point c. It returns false to stop and an error on failure.
func (m *machine) step(c rune) (bool, error) {
	u := m.url
	switch m.state {
	case stSchemeStart:
		if isASCIIAlpha(c) {
			m.buffer.WriteRune(toLowerASCII(c))
			m.state = stScheme
		} else {
			m.state = stNoScheme
			m.pointer--
		}
	case stScheme:
		switch {
		case isASCIIAlphanumeric(c) || c == '+' || c == '-' || c == '.':
			m.buffer.WriteRune(toLowerASCII(c))
		case c == ':':
			u.Scheme = m.buffer.String()
			m.buffer.Reset()
			switch {
			case u.Scheme == "file":
				m.state = stFile
			case u.Special() && m.base != nil && m.base.Scheme == u.Scheme:
				m.state = stSpecialRelativeOrAuthority
			case u.Special():
				m.state = stSpecialAuthoritySlashes
			case m.at(m.pointer+1) == '/':
				m.state = stPathOrAuthority
				m.pointer++
			default:
				u.Opaque = true
				u.OpaquePath = ""
				m.state = stOpaquePath
			}
		default:
			m.buffer.Reset()
			m.state = stNoScheme
			m.pointer = -1
		}
	case stNoScheme:
		b := m.base
		switch {
		case b == nil || (b.Opaque && c != '#'):
			return false, ErrInvalid
		case b.Opaque && c == '#':
			u.Scheme = b.Scheme
			u.Opaque = true
			u.OpaquePath = b.OpaquePath
			u.Query = copyStr(b.Query)
			u.Fragment = strPtr("")
			m.state = stFragment
		case b.Scheme == "file":
			m.state = stFile
			m.pointer--
		default:
			m.state = stRelative
			m.pointer--
		}
	case stSpecialRelativeOrAuthority:
		if c == '/' && m.at(m.pointer+1) == '/' {
			m.state = stSpecialAuthorityIgnoreSlashes
			m.pointer++
		} else {
			m.state = stRelative
			m.pointer--
		}
	case stPathOrAuthority:
		if c == '/' {
			m.state = stAuthority
		} else {
			m.state = stPath
			m.pointer--
		}
	case stRelative:
		b := m.base
		u.Scheme = b.Scheme
		if c == '/' || (u.Special() && c == '\\') {
			m.state = stRelativeSlash
		} else {
			u.Username, u.Password, u.Host, u.Port = b.Username, b.Password, copyHost(b.Host), b.Port
			u.Path = append([]string{}, b.Path...)
			u.Query = copyStr(b.Query)
			switch {
			case c == '?':
				u.Query = strPtr("")
				m.state = stQuery
			case c == '#':
				u.Fragment = strPtr("")
				m.state = stFragment
			case c != eof:
				u.Query = nil
				if len(u.Path) > 0 {
					u.Path = u.Path[:len(u.Path)-1]
				}
				m.state = stPath
				m.pointer--
			}
		}
	case stRelativeSlash:
		if u.Special() && (c == '/' || c == '\\') {
			m.state = stSpecialAuthorityIgnoreSlashes
		} else if c == '/' {
			m.state = stAuthority
		} else {
			b := m.base
			u.Username, u.Password, u.Host, u.Port = b.Username, b.Password, copyHost(b.Host), b.Port
			m.state = stPath
			m.pointer--
		}
	case stSpecialAuthoritySlashes:
		m.state = stSpecialAuthorityIgnoreSlashes
		if c == '/' && m.at(m.pointer+1) == '/' {
			m.pointer++
		} else {
			m.pointer--
		}
	case stSpecialAuthorityIgnoreSlashes:
		if c != '/' && c != '\\' {
			m.state = stAuthority
			m.pointer--
		}
	case stAuthority:
		switch {
		case c == '@':
			buf := m.buffer.String()
			if m.atSignSeen {
				buf = "%40" + buf
			}
			m.atSignSeen = true
			for _, cp := range buf {
				if cp == ':' && !m.passwordTokenSee {
					m.passwordTokenSee = true
					continue
				}
				enc := percentEncodeRune(cp, isUserinfoPercentEncode)
				if m.passwordTokenSee {
					u.Password += enc
				} else {
					u.Username += enc
				}
			}
			m.buffer.Reset()
		case c == eof || c == '/' || c == '?' || c == '#' || (u.Special() && c == '\\'):
			if m.atSignSeen && m.buffer.Len() == 0 {
				return false, ErrInvalid
			}
			m.pointer -= utf8.RuneCountInString(m.buffer.String()) + 1
			m.buffer.Reset()
			m.state = stHost
		default:
			m.buffer.WriteRune(c)
		}
	case stHost:
		switch {
		case c == ':' && !m.insideBrackets:
			if m.buffer.Len() == 0 {
				return false, ErrInvalid
			}
			h, err := parseHost(m.buffer.String(), !u.Special())
			if err != nil {
				return false, err
			}
			u.Host = h
			m.buffer.Reset()
			m.state = stPort
		case c == eof || c == '/' || c == '?' || c == '#' || (u.Special() && c == '\\'):
			m.pointer--
			if u.Special() && m.buffer.Len() == 0 {
				return false, ErrInvalid
			}
			h, err := parseHost(m.buffer.String(), !u.Special())
			if err != nil {
				return false, err
			}
			u.Host = h
			m.buffer.Reset()
			m.state = stPathStart
		default:
			if c == '[' {
				m.insideBrackets = true
			} else if c == ']' {
				m.insideBrackets = false
			}
			m.buffer.WriteRune(c)
		}
	case stPort:
		switch {
		case isASCIIDigit(c):
			m.buffer.WriteRune(c)
		case c == eof || c == '/' || c == '?' || c == '#' || (u.Special() && c == '\\'):
			if m.buffer.Len() != 0 {
				port, ok := parsePort(m.buffer.String())
				if !ok {
					return false, ErrInvalid
				}
				if port == defaultPort(u.Scheme) {
					u.Port = -1
				} else {
					u.Port = port
				}
				m.buffer.Reset()
			}
			m.state = stPathStart
			m.pointer--
		default:
			return false, ErrInvalid
		}
	case stFile:
		u.Scheme = "file"
		u.Host = &Host{}
		b := m.base
		switch {
		case c == '/' || c == '\\':
			m.state = stFileSlash
		case b != nil && b.Scheme == "file":
			u.Host = copyHost(b.Host)
			u.Path = append([]string{}, b.Path...)
			u.Query = copyStr(b.Query)
			switch {
			case c == '?':
				u.Query = strPtr("")
				m.state = stQuery
			case c == '#':
				u.Fragment = strPtr("")
				m.state = stFragment
			case c != eof:
				u.Query = nil
				if !startsWithWindowsDriveLetter(m.input, m.pointer) {
					shortenPath(u)
				} else {
					u.Path = []string{}
				}
				m.state = stPath
				m.pointer--
			}
		default:
			m.state = stPath
			m.pointer--
		}
	case stFileSlash:
		if c == '/' || c == '\\' {
			m.state = stFileHost
		} else {
			b := m.base
			if b != nil && b.Scheme == "file" {
				if !startsWithWindowsDriveLetter(m.input, m.pointer) && len(b.Path) > 0 &&
					isNormalizedWindowsDriveLetter(b.Path[0]) {
					u.Path = append(u.Path, b.Path[0])
				}
				u.Host = copyHost(b.Host)
			}
			m.state = stPath
			m.pointer--
		}
	case stFileHost:
		if c == eof || c == '/' || c == '\\' || c == '?' || c == '#' {
			m.pointer--
			buf := m.buffer.String()
			switch {
			case isWindowsDriveLetter(buf):
				m.state = stPath
			case buf == "":
				u.Host = &Host{}
				m.state = stPathStart
			default:
				h, err := parseHost(buf, !u.Special())
				if err != nil {
					return false, err
				}
				if h.Kind == HostDomain && h.Name == "localhost" {
					h.Name = ""
				}
				u.Host = h
				m.buffer.Reset()
				m.state = stPathStart
			}
		} else {
			m.buffer.WriteRune(c)
		}
	case stPathStart:
		switch {
		case u.Special():
			m.state = stPath
			if c != '/' && c != '\\' {
				m.pointer--
			}
		case c == '?':
			u.Query = strPtr("")
			m.state = stQuery
		case c == '#':
			u.Fragment = strPtr("")
			m.state = stFragment
		case c != eof:
			m.state = stPath
			if c != '/' {
				m.pointer--
			}
		}
	case stPath:
		if c == eof || c == '/' || (u.Special() && c == '\\') || c == '?' || c == '#' {
			buf := m.buffer.String()
			slash := c == '/' || (u.Special() && c == '\\')
			switch {
			case isDoubleDot(buf):
				shortenPath(u)
				if !slash {
					u.Path = append(u.Path, "")
				}
			case isSingleDot(buf) && !slash:
				u.Path = append(u.Path, "")
			case !isSingleDot(buf):
				if u.Scheme == "file" && len(u.Path) == 0 && isWindowsDriveLetter(buf) {
					buf = buf[:1] + ":"
				}
				u.Path = append(u.Path, buf)
			}
			m.buffer.Reset()
			if c == '?' {
				u.Query = strPtr("")
				m.state = stQuery
			}
			if c == '#' {
				u.Fragment = strPtr("")
				m.state = stFragment
			}
		} else {
			m.buffer.WriteString(percentEncodeRune(c, isPathPercentEncode))
		}
	case stOpaquePath:
		switch {
		case c == '?':
			u.Query = strPtr("")
			m.state = stQuery
		case c == '#':
			u.Fragment = strPtr("")
			m.state = stFragment
		case c == ' ':
			if next := m.at(m.pointer + 1); next == '?' || next == '#' {
				u.OpaquePath += "%20"
			} else {
				u.OpaquePath += " "
			}
		case c != eof:
			u.OpaquePath += percentEncodeRune(c, isC0ControlPercentEncode)
		}
	case stQuery:
		if c == '#' || c == eof {
			set := isQueryPercentEncode
			if u.Special() {
				set = isSpecialQueryPercentEncode
			}
			*u.Query += percentEncodeString(m.buffer.String(), set)
			m.buffer.Reset()
			if c == '#' {
				u.Fragment = strPtr("")
				m.state = stFragment
			}
		} else {
			m.buffer.WriteRune(c)
		}
	case stFragment:
		if c != eof {
			*u.Fragment += percentEncodeRune(c, isFragmentPercentEncode)
		}
	}
	return true, nil
}

func parsePort(s string) (int, bool) {
	s = strings.TrimLeft(s, "0")
	if len(s) > 5 {
		return 0, false
	}
	if s == "" {
		return 0, true
	}
	n, _ := strconv.Atoi(s)
	return n, n <= 65535
}

func strPtr(s string) *string { return &s }

func copyStr(s *string) *string {
	if s == nil {
		return nil
	}
	v := *s
	return &v
}

func copyHost(h *Host) *Host {
	if h == nil {
		return nil
	}
	v := *h
	return &v
}

func trimControlChars(s string) string {
	start, end := 0, len(s)
	for start < end && s[start] <= 0x20 {
		start++
	}
	for end > start && s[end-1] <= 0x20 {
		end--
	}
	return s[start:end]
}

func trimTabAndNewline(s string) string {
	if !strings.ContainsAny(s, "\t\n\r") {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
}

func isSingleDot(s string) bool { return s == "." || strings.EqualFold(s, "%2e") }

func isDoubleDot(s string) bool {
	s = strings.ToLower(s)
	return s == ".." || s == "%2e." || s == ".%2e" || s == "%2e%2e"
}

func isWindowsDriveLetter(s string) bool {
	return len(s) == 2 && isASCIIAlpha(rune(s[0])) && (s[1] == ':' || s[1] == '|')
}

func isNormalizedWindowsDriveLetter(s string) bool {
	return len(s) == 2 && isASCIIAlpha(rune(s[0])) && s[1] == ':'
}

func startsWithWindowsDriveLetter(input []rune, p int) bool {
	n := len(input) - p
	if n < 2 || !isASCIIAlpha(input[p]) || (input[p+1] != ':' && input[p+1] != '|') {
		return false
	}
	if n == 2 {
		return true
	}
	switch input[p+2] {
	case '/', '\\', '?', '#':
		return true
	}
	return false
}

func shortenPath(u *URL) {
	if len(u.Path) == 0 {
		return
	}
	if u.Scheme == "file" && len(u.Path) == 1 && isNormalizedWindowsDriveLetter(u.Path[0]) {
		return
	}
	u.Path = u.Path[:len(u.Path)-1]
}

// Href serializes the URL (the `href` getter).
func (u *URL) Href() string { return u.serialize(false) }

// String is Href.
func (u *URL) String() string { return u.Href() }

func (u *URL) serialize(excludeFragment bool) string {
	var b strings.Builder
	b.WriteString(u.Scheme)
	b.WriteByte(':')
	if u.Host != nil {
		b.WriteString("//")
		if u.includesCredentials() {
			b.WriteString(u.Username)
			if u.Password != "" {
				b.WriteByte(':')
				b.WriteString(u.Password)
			}
			b.WriteByte('@')
		}
		b.WriteString(u.Host.String())
		if u.Port >= 0 {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(u.Port))
		}
	}
	if u.Host == nil && !u.Opaque && len(u.Path) > 1 && u.Path[0] == "" {
		b.WriteString("/.")
	}
	b.WriteString(u.Pathname())
	if u.Query != nil {
		b.WriteByte('?')
		b.WriteString(*u.Query)
	}
	if !excludeFragment && u.Fragment != nil {
		b.WriteByte('#')
		b.WriteString(*u.Fragment)
	}
	return b.String()
}

// Pathname is the `pathname` getter.
func (u *URL) Pathname() string {
	if u.Opaque {
		return u.OpaquePath
	}
	var b strings.Builder
	for _, s := range u.Path {
		b.WriteByte('/')
		b.WriteString(s)
	}
	return b.String()
}

// Origin is the `origin` getter.
func (u *URL) Origin() string {
	switch u.Scheme {
	case "blob":
		p, err := Parse(u.Pathname(), nil)
		if err != nil || (p.Scheme != "http" && p.Scheme != "https") {
			return "null"
		}
		return p.Origin()
	case "ftp", "http", "https", "ws", "wss":
		s := u.Scheme + "://" + u.Host.String()
		if u.Port >= 0 {
			s += ":" + strconv.Itoa(u.Port)
		}
		return s
	}
	return "null"
}

// Protocol is the `protocol` getter.
func (u *URL) Protocol() string { return u.Scheme + ":" }

// HostPort is the `host` getter: host and port.
func (u *URL) HostPort() string {
	if u.Host == nil {
		return ""
	}
	if u.Port < 0 {
		return u.Host.String()
	}
	return u.Host.String() + ":" + strconv.Itoa(u.Port)
}

// Hostname is the `hostname` getter.
func (u *URL) Hostname() string {
	if u.Host == nil {
		return ""
	}
	return u.Host.String()
}

// PortString is the `port` getter.
func (u *URL) PortString() string {
	if u.Port < 0 {
		return ""
	}
	return strconv.Itoa(u.Port)
}

// Search is the `search` getter.
func (u *URL) Search() string {
	if u.Query == nil || *u.Query == "" {
		return ""
	}
	return "?" + *u.Query
}

// Hash is the `hash` getter.
func (u *URL) Hash() string {
	if u.Fragment == nil || *u.Fragment == "" {
		return ""
	}
	return "#" + *u.Fragment
}

// String serializes the host.
func (h *Host) String() string {
	switch h.Kind {
	case HostIPv4:
		n := h.IPv4
		return strconv.Itoa(int(n>>24)) + "." + strconv.Itoa(int(n>>16&255)) + "." +
			strconv.Itoa(int(n>>8&255)) + "." + strconv.Itoa(int(n&255))
	case HostIPv6:
		return "[" + serializeIPv6(h.IPv6) + "]"
	}
	return h.Name
}
