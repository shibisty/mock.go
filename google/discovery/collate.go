package discovery

// String.prototype.localeCompare in Node.js (ICU, root collation as for "en-US") for the
// keys of Discovery documents: printable ASCII. Characters compare first by their primary
// weight (punctuation, then symbols, then digits, then letters without case), and strings
// that tie compare by case, lowercase first. Other characters compare after ASCII by code
// unit: no Discovery document has them in keys.

import "unicode/utf16"

// icuASCII is the printable ASCII characters in ICU's order; a letter's lowercase and
// uppercase forms share a primary weight.
const icuASCII = " _-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$0123456789aAbBcCdDeEfFgGhHiIjJkKlLmMnNoOpPqQrRsStTuUvVwWxXyYzZ"

var primaryWeight [128]int

func init() {
	w := 0
	for i := 0; i < len(icuASCII); i++ {
		c := icuASCII[i]
		if c >= 'A' && c <= 'Z' {
			primaryWeight[c] = primaryWeight[c+'a'-'A']
			continue
		}
		w++
		primaryWeight[c] = w
	}
}

func weights(s string) (primary, tertiary []int) {
	for _, u := range utf16.Encode([]rune(s)) {
		switch {
		case u < 128 && primaryWeight[u] > 0:
			primary = append(primary, primaryWeight[u])
			t := 0
			if u >= 'A' && u <= 'Z' {
				t = 1
			}
			tertiary = append(tertiary, t)
		default:
			primary = append(primary, 1000+int(u))
			tertiary = append(tertiary, 0)
		}
	}
	return primary, tertiary
}

func compareInts(a, b []int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}

// localeCompare is a.localeCompare(b) for printable ASCII strings.
func localeCompare(a, b string) int {
	pa, ta := weights(a)
	pb, tb := weights(b)
	if c := compareInts(pa, pb); c != 0 {
		return c
	}
	return compareInts(ta, tb)
}
