// Package js reproduces JavaScript string semantics that the ported MSW code relies on:
// UTF-16 strings, decodeURIComponent/decodeURI/encodeURI and String.prototype.toLowerCase.
package js

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrURI is JavaScript's URIError ("URI malformed").
var ErrURI = errors.New("URIError: URI malformed")

// String is a JavaScript string: a sequence of UTF-16 code units.
type String []uint16

// S converts a Go string to a JavaScript string.
func S(s string) String {
	// Fast path for ASCII.
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		out := make(String, len(s))
		for i := 0; i < len(s); i++ {
			out[i] = uint16(s[i])
		}
		return out
	}
	return String(utf16.Encode([]rune(s)))
}

// String converts back to a Go string; lone surrogates become U+FFFD.
func (s String) String() string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c < 0x80:
			b.WriteByte(byte(c))
		case utf16.IsSurrogate(rune(c)):
			if c < 0xDC00 && i+1 < len(s) && s[i+1] >= 0xDC00 && s[i+1] <= 0xDFFF {
				b.WriteRune(utf16.DecodeRune(rune(c), rune(s[i+1])))
				i++
			} else {
				b.WriteRune(utf8.RuneError)
			}
		default:
			b.WriteRune(rune(c))
		}
	}
	return b.String()
}

// IndexOf is String.prototype.indexOf(sub, from).
func (s String) IndexOf(sub String, from int) int {
	if from < 0 {
		from = 0
	}
	if from > len(s) {
		from = len(s)
	}
	if len(sub) == 0 {
		return from
	}
	for i := from; i+len(sub) <= len(s); i++ {
		if s[i] == sub[0] && s.StartsWith(sub, i) {
			return i
		}
	}
	return -1
}

// IndexOfUnit finds a single code unit from position from.
func (s String) IndexOfUnit(c uint16, from int) int {
	for i := max(from, 0); i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// LastIndexOfUnit is lastIndexOf(c, from) for a single code unit.
func (s String) LastIndexOfUnit(c uint16, from int) int {
	if from >= len(s) {
		from = len(s) - 1
	}
	for i := from; i >= 0; i-- {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// StartsWith is String.prototype.startsWith(sub, pos).
func (s String) StartsWith(sub String, pos int) bool {
	if pos < 0 {
		pos = 0
	}
	if pos+len(sub) > len(s) {
		return false
	}
	for i, c := range sub {
		if s[pos+i] != c {
			return false
		}
	}
	return true
}

// Equal compares two strings.
func (s String) Equal(t String) bool {
	if len(s) != len(t) {
		return false
	}
	for i := range s {
		if s[i] != t[i] {
			return false
		}
	}
	return true
}

// Slice is String.prototype.slice(start, end) for 0 <= start <= end <= len.
func (s String) Slice(start, end int) String { return s[start:end:end] }

// Concat joins strings.
func Concat(parts ...String) String {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make(String, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func hexDigit(c uint16) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return byte(c - '0'), true
	case c >= 'a' && c <= 'f':
		return byte(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return byte(c-'A') + 10, true
	}
	return 0, false
}

// decode is the Decode abstract operation of ECMA-262 (19.2.6.5).
func decode(s String, reserved string) (String, error) {
	out := make(String, 0, len(s))
	for k := 0; k < len(s); k++ {
		c := s[k]
		if c != '%' {
			out = append(out, c)
			continue
		}
		start := k
		if k+2 >= len(s) {
			return nil, ErrURI
		}
		h, ok1 := hexDigit(s[k+1])
		l, ok2 := hexDigit(s[k+2])
		if !ok1 || !ok2 {
			return nil, ErrURI
		}
		b := h<<4 | l
		k += 2
		if b < 0x80 {
			if strings.IndexByte(reserved, b) >= 0 {
				out = append(out, s[start:k+1]...)
			} else {
				out = append(out, uint16(b))
			}
			continue
		}
		n := 0
		for b<<n&0x80 != 0 {
			n++
		}
		if n == 1 || n > 4 {
			return nil, ErrURI
		}
		octets := []byte{b}
		if k+3*(n-1) >= len(s) {
			return nil, ErrURI
		}
		for j := 1; j < n; j++ {
			k++
			if s[k] != '%' {
				return nil, ErrURI
			}
			h, ok1 := hexDigit(s[k+1])
			l, ok2 := hexDigit(s[k+2])
			if !ok1 || !ok2 {
				return nil, ErrURI
			}
			x := h<<4 | l
			if x&0xC0 != 0x80 {
				return nil, ErrURI
			}
			k += 2
			octets = append(octets, x)
		}
		r, size := utf8.DecodeRune(octets)
		if (r == utf8.RuneError && size == 1) || size != len(octets) {
			return nil, ErrURI
		}
		if r < 0x10000 {
			out = append(out, uint16(r))
		} else {
			hi, lo := utf16.EncodeRune(r)
			out = append(out, uint16(hi), uint16(lo))
		}
	}
	return out, nil
}

// DecodeURIComponent is decodeURIComponent().
func DecodeURIComponent(s String) (String, error) { return decode(s, "") }

// DecodeURI is decodeURI(): escapes of reserved characters and "#" stay encoded.
func DecodeURI(s String) (String, error) { return decode(s, ";/?:@&=+$,#") }

const uriUnreservedMarks = "-_.!~*'()"

func encode(s String, unescaped func(uint16) bool) (String, error) {
	out := make(String, 0, len(s))
	const hex = "0123456789ABCDEF"
	var buf [4]byte
	for k := 0; k < len(s); k++ {
		c := s[k]
		if c < 0x80 && unescaped(c) {
			out = append(out, c)
			continue
		}
		var r rune
		switch {
		case c >= 0xDC00 && c <= 0xDFFF:
			return nil, ErrURI
		case c >= 0xD800 && c <= 0xDBFF:
			if k+1 >= len(s) || s[k+1] < 0xDC00 || s[k+1] > 0xDFFF {
				return nil, ErrURI
			}
			r = utf16.DecodeRune(rune(c), rune(s[k+1]))
			k++
		default:
			r = rune(c)
		}
		n := utf8.EncodeRune(buf[:], r)
		for _, x := range buf[:n] {
			out = append(out, '%', uint16(hex[x>>4]), uint16(hex[x&15]))
		}
	}
	return out, nil
}

func isAlnum(c uint16) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// EncodeURI is encodeURI().
func EncodeURI(s String) (String, error) {
	return encode(s, func(c uint16) bool {
		return isAlnum(c) || strings.IndexByte(uriUnreservedMarks+";/?:@&=+$,#", byte(c)) >= 0
	})
}

// EncodeURIComponent is encodeURIComponent().
func EncodeURIComponent(s String) (String, error) {
	return encode(s, func(c uint16) bool {
		return isAlnum(c) || strings.IndexByte(uriUnreservedMarks, byte(c)) >= 0
	})
}

// ToLower is String.prototype.toLowerCase(): the Unicode default lower-case mapping,
// including U+0130 → "i̇" and the final-sigma rule.
func ToLower(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == 0x130:
			b.WriteString("i̇")
		case r == 0x3A3 && isFinalSigma(runes, i):
			b.WriteRune(0x3C2)
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// isFinalSigma implements the Final_Sigma casing context (Unicode §3.13): a cased letter
// before (skipping case-ignorable characters) and none after.
func isFinalSigma(r []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if caseIgnorable(r[j]) {
			continue
		}
		before = cased(r[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(r); j++ {
		if caseIgnorable(r[j]) {
			continue
		}
		return !cased(r[j])
	}
	return true
}

func cased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.In(r, unicode.Other_Lowercase, unicode.Other_Uppercase)
}

func caseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '^', '`', 0xB7, 0x2018, 0x2019, 0x2024, 0xFE52, 0xFF07, 0xFF0E:
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}
