package whatwg

import "strings"

const upperHex = "0123456789ABCDEF"

func isASCIIDigit(c rune) bool { return c >= '0' && c <= '9' }

func isASCIIAlpha(c rune) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isASCIIAlphanumeric(c rune) bool { return isASCIIAlpha(c) || isASCIIDigit(c) }

func isASCIIHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func toLowerASCII(c rune) rune {
	if c >= 'A' && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}

// Percent-encode sets (https://url.spec.whatwg.org/#percent-encoded-bytes). They test bytes.

func isC0ControlPercentEncode(c byte) bool { return c <= 0x1f || c > 0x7e }

func isFragmentPercentEncode(c byte) bool {
	return isC0ControlPercentEncode(c) || c == ' ' || c == '"' || c == '<' || c == '>' || c == '`'
}

func isQueryPercentEncode(c byte) bool {
	return isC0ControlPercentEncode(c) || c == ' ' || c == '"' || c == '#' || c == '<' || c == '>'
}

func isSpecialQueryPercentEncode(c byte) bool { return isQueryPercentEncode(c) || c == '\'' }

func isPathPercentEncode(c byte) bool {
	return isQueryPercentEncode(c) || c == '?' || c == '`' || c == '{' || c == '}' || c == '^'
}

func isUserinfoPercentEncode(c byte) bool {
	if isPathPercentEncode(c) {
		return true
	}
	switch c {
	case '/', ':', ';', '=', '@', '[', '\\', ']', '|':
		return true
	}
	return false
}

// IsComponentPercentEncode is the component percent-encode set (encodeURIComponent-like).
func IsComponentPercentEncode(c byte) bool {
	if isUserinfoPercentEncode(c) {
		return true
	}
	switch c {
	case '$', '%', '&', '+', ',':
		return true
	}
	return false
}

// IsFormURLEncodedPercentEncode is the application/x-www-form-urlencoded percent-encode set.
func IsFormURLEncodedPercentEncode(c byte) bool {
	if IsComponentPercentEncode(c) {
		return true
	}
	switch c {
	case '!', '\'', '(', ')', '~':
		return true
	}
	return false
}

func percentEncodeRune(c rune, set func(byte) bool) string {
	var buf [4]byte
	n := encodeRune(buf[:], c)
	var b strings.Builder
	for _, x := range buf[:n] {
		if set(x) {
			b.WriteByte('%')
			b.WriteByte(upperHex[x>>4])
			b.WriteByte(upperHex[x&15])
		} else {
			b.WriteByte(x)
		}
	}
	return b.String()
}

// PercentEncodeString UTF-8 percent-encodes s with the given set.
func PercentEncodeString(s string, set func(byte) bool) string { return percentEncodeString(s, set) }

func percentEncodeString(s string, set func(byte) bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		x := s[i]
		if set(x) {
			b.WriteByte('%')
			b.WriteByte(upperHex[x>>4])
			b.WriteByte(upperHex[x&15])
		} else {
			b.WriteByte(x)
		}
	}
	return b.String()
}

// encodeRune writes the UTF-8 encoding of c; surrogates (which Go strings cannot hold as
// valid UTF-8 anyway) become U+FFFD like in a JavaScript TextEncoder.
func encodeRune(buf []byte, c rune) int {
	if c >= 0xD800 && c <= 0xDFFF {
		c = 0xFFFD
	}
	switch {
	case c < 0x80:
		buf[0] = byte(c)
		return 1
	case c < 0x800:
		buf[0] = 0xC0 | byte(c>>6)
		buf[1] = 0x80 | byte(c)&0x3F
		return 2
	case c < 0x10000:
		buf[0] = 0xE0 | byte(c>>12)
		buf[1] = 0x80 | byte(c>>6)&0x3F
		buf[2] = 0x80 | byte(c)&0x3F
		return 3
	}
	buf[0] = 0xF0 | byte(c>>18)
	buf[1] = 0x80 | byte(c>>12)&0x3F
	buf[2] = 0x80 | byte(c>>6)&0x3F
	buf[3] = 0x80 | byte(c)&0x3F
	return 4
}

// PercentDecode is the percent-decode algorithm on bytes.
func PercentDecode(b []byte) []byte { return percentDecode(b) }

func percentDecode(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		c := b[i]
		if c == '%' && i+2 < len(b) && isASCIIHex(b[i+1]) && isASCIIHex(b[i+2]) {
			h, _ := hexVal(rune(b[i+1]))
			l, _ := hexVal(rune(b[i+2]))
			out = append(out, byte(h<<4|l))
			i += 2
			continue
		}
		out = append(out, c)
	}
	return out
}

// ParseURLEncoded parses an application/x-www-form-urlencoded string into its name-value
// pairs, as URLSearchParams does.
func ParseURLEncoded(input string) [][2]string {
	var out [][2]string
	for _, seq := range strings.Split(input, "&") {
		if seq == "" {
			continue
		}
		name, value := seq, ""
		if i := strings.IndexByte(seq, '='); i >= 0 {
			name, value = seq[:i], seq[i+1:]
		}
		decode := func(s string) string {
			return utf8DecodeWithoutBOM(percentDecode([]byte(strings.ReplaceAll(s, "+", " "))))
		}
		out = append(out, [2]string{decode(name), decode(value)})
	}
	return out
}

// SearchParam returns the first value of name in the URL's query
// (url.searchParams.get(name)); ok is false when there is none.
func (u *URL) SearchParam(name string) (value string, ok bool) {
	q := u.Search()
	if q != "" {
		q = q[1:]
	}
	for _, p := range ParseURLEncoded(q) {
		if p[0] == name {
			return p[1], true
		}
	}
	return "", false
}
