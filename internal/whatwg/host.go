package whatwg

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// parseHost is the host parser. isOpaque is true for non-special URLs.
func parseHost(input string, isOpaque bool) (*Host, error) {
	if strings.HasPrefix(input, "[") {
		if !strings.HasSuffix(input, "]") {
			return nil, ErrInvalid
		}
		addr, ok := parseIPv6([]rune(input[1 : len(input)-1]))
		if !ok {
			return nil, ErrInvalid
		}
		return &Host{Kind: HostIPv6, IPv6: addr}, nil
	}
	if isOpaque {
		if containsForbiddenHostCodePoint(input, false) {
			return nil, ErrInvalid
		}
		return &Host{Name: percentEncodeString(input, isC0ControlPercentEncode)}, nil
	}
	domain := utf8DecodeWithoutBOM(percentDecode([]byte(input)))
	ascii, err := domainToASCII(domain)
	if err != nil {
		return nil, err
	}
	if endsInANumber(ascii) {
		v4, ok := parseIPv4(ascii)
		if !ok {
			return nil, ErrInvalid
		}
		return &Host{Kind: HostIPv4, IPv4: v4}, nil
	}
	return &Host{Name: ascii}, nil
}

// domainToASCII is the domain parser for non-strict parsing.
func domainToASCII(domain string) (string, error) {
	for i := 0; i < len(domain); i++ {
		if domain[i] >= 0x80 {
			return "", ErrIDNA
		}
	}
	// For web compatibility an ASCII domain is lower-cased regardless of ToASCII's outcome.
	result := strings.ToLower(domain)
	if result == "" || containsForbiddenHostCodePoint(result, true) {
		return "", ErrInvalid
	}
	return result, nil
}

func containsForbiddenHostCodePoint(s string, domain bool) bool {
	for _, c := range s {
		switch c {
		case 0x00, 0x09, 0x0a, 0x0d, 0x20, '#', '/', ':', '<', '>', '?', '@', '[', '\\', ']', '^', '|':
			return true
		}
		if domain && (c <= 0x1f || c == '%' || c == 0x7f) {
			return true
		}
	}
	return false
}

// utf8DecodeWithoutBOM decodes bytes as UTF-8, replacing invalid sequences with U+FFFD the
// way the WHATWG Encoding Standard does (one replacement per maximal invalid subpart).
func utf8DecodeWithoutBOM(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r == utf8.RuneError && size <= 1 {
			sb.WriteRune(utf8.RuneError)
			b = b[maximalSubpart(b):]
			continue
		}
		sb.WriteRune(r)
		b = b[size:]
	}
	return sb.String()
}

// maximalSubpart returns the length of the maximal subpart of an ill-formed sequence at the
// start of b (Unicode §3.9, U+FFFD substitution of maximal subparts); at least 1.
func maximalSubpart(b []byte) int {
	c := b[0]
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		need, lo = 2, 0xA0
	case c >= 0xE1 && c <= 0xEC, c == 0xEE, c == 0xEF:
		need = 2
	case c == 0xED:
		need, hi = 2, 0x9F
	case c == 0xF0:
		need, lo = 3, 0x90
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	case c == 0xF4:
		need, hi = 3, 0x8F
	default:
		return 1
	}
	n := 1
	for i := 0; i < need && n < len(b); i++ {
		x := b[n]
		if x < lo || x > hi {
			break
		}
		lo, hi = 0x80, 0xBF
		n++
	}
	return n
}

func endsInANumber(input string) bool {
	parts := strings.Split(input, ".")
	if parts[len(parts)-1] == "" {
		if len(parts) == 1 {
			return false
		}
		parts = parts[:len(parts)-1]
	}
	last := parts[len(parts)-1]
	if last != "" && strings.Trim(last, "0123456789") == "" {
		return true
	}
	_, ok := parseIPv4Number(last)
	return ok
}

// parseIPv4Number returns the number (saturated at 2^40, which is beyond every limit the
// callers check) and whether input is a valid IPv4 number.
func parseIPv4Number(input string) (uint64, bool) {
	if input == "" {
		return 0, false
	}
	r := uint64(10)
	if len(input) >= 2 && input[0] == '0' && (input[1] == 'x' || input[1] == 'X') {
		input, r = input[2:], 16
	} else if len(input) >= 2 && input[0] == '0' {
		input, r = input[1:], 8
	}
	if input == "" {
		return 0, true
	}
	var n uint64
	for i := 0; i < len(input); i++ {
		c := input[i]
		var d uint64
		switch {
		case c >= '0' && c <= '9':
			d = uint64(c - '0')
		case r == 16 && c >= 'a' && c <= 'f':
			d = uint64(c-'a') + 10
		case r == 16 && c >= 'A' && c <= 'F':
			d = uint64(c-'A') + 10
		default:
			return 0, false
		}
		if d >= r {
			return 0, false
		}
		if n < 1<<40 {
			n = n*r + d
		}
	}
	if n > 1<<40 {
		n = 1 << 40
	}
	return n, true
}

func parseIPv4(input string) (uint32, bool) {
	parts := strings.Split(input, ".")
	if parts[len(parts)-1] == "" && len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 4 {
		return 0, false
	}
	numbers := make([]uint64, 0, len(parts))
	for _, p := range parts {
		n, ok := parseIPv4Number(p)
		if !ok {
			return 0, false
		}
		numbers = append(numbers, n)
	}
	for _, n := range numbers[:len(numbers)-1] {
		if n > 255 {
			return 0, false
		}
	}
	last := numbers[len(numbers)-1]
	if last >= uint64(1)<<(8*(5-len(numbers))) {
		return 0, false
	}
	ipv4 := last
	for i, n := range numbers[:len(numbers)-1] {
		ipv4 += n << (8 * (3 - i))
	}
	return uint32(ipv4), true
}

func hexVal(c rune) (int, bool) {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0'), true
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10, true
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10, true
	}
	return 0, false
}

func parseIPv6(input []rune) ([8]uint16, bool) {
	var address [8]uint16
	pieceIndex, compress, pointer := 0, -1, 0
	at := func(i int) rune {
		if i < len(input) {
			return input[i]
		}
		return eof
	}
	if at(pointer) == ':' {
		if at(pointer+1) != ':' {
			return address, false
		}
		pointer += 2
		pieceIndex++
		compress = pieceIndex
	}
	for pointer < len(input) {
		if pieceIndex == 8 {
			return address, false
		}
		if at(pointer) == ':' {
			if compress != -1 {
				return address, false
			}
			pointer++
			pieceIndex++
			compress = pieceIndex
			continue
		}
		value, length := 0, 0
		for length < 4 {
			d, ok := hexVal(at(pointer))
			if !ok {
				break
			}
			value = value*16 + d
			pointer++
			length++
		}
		if at(pointer) == '.' {
			if length == 0 {
				return address, false
			}
			pointer -= length
			if pieceIndex > 6 {
				return address, false
			}
			numbersSeen := 0
			for at(pointer) != eof {
				ipv4Piece := -1
				if numbersSeen > 0 {
					if at(pointer) == '.' && numbersSeen < 4 {
						pointer++
					} else {
						return address, false
					}
				}
				if !isASCIIDigit(at(pointer)) {
					return address, false
				}
				for isASCIIDigit(at(pointer)) {
					number := int(at(pointer) - '0')
					switch ipv4Piece {
					case -1:
						ipv4Piece = number
					case 0:
						return address, false
					default:
						ipv4Piece = ipv4Piece*10 + number
					}
					if ipv4Piece > 255 {
						return address, false
					}
					pointer++
				}
				address[pieceIndex] = address[pieceIndex]*0x100 + uint16(ipv4Piece)
				numbersSeen++
				if numbersSeen == 2 || numbersSeen == 4 {
					pieceIndex++
				}
			}
			if numbersSeen != 4 {
				return address, false
			}
			break
		} else if at(pointer) == ':' {
			pointer++
			if at(pointer) == eof {
				return address, false
			}
		} else if at(pointer) != eof {
			return address, false
		}
		address[pieceIndex] = uint16(value)
		pieceIndex++
	}
	if compress != -1 {
		swaps := pieceIndex - compress
		pieceIndex = 7
		for pieceIndex != 0 && swaps > 0 {
			address[compress+swaps-1], address[pieceIndex] = address[pieceIndex], address[compress+swaps-1]
			pieceIndex--
			swaps--
		}
	} else if pieceIndex != 8 {
		return address, false
	}
	return address, true
}

func serializeIPv6(address [8]uint16) string {
	// Find the first longest run of more than one zero piece.
	compress, longest := -1, 1
	for i := 0; i < 8; {
		if address[i] != 0 {
			i++
			continue
		}
		j := i
		for j < 8 && address[j] == 0 {
			j++
		}
		if j-i > longest {
			compress, longest = i, j-i
		}
		i = j
	}
	var b strings.Builder
	ignore0 := false
	for i := 0; i <= 7; i++ {
		if ignore0 && address[i] == 0 {
			continue
		}
		ignore0 = false
		if compress == i {
			if i == 0 {
				b.WriteString("::")
			} else {
				b.WriteString(":")
			}
			ignore0 = true
			continue
		}
		b.WriteString(strconv.FormatUint(uint64(address[i]), 16))
		if i != 7 {
			b.WriteByte(':')
		}
	}
	return b.String()
}
