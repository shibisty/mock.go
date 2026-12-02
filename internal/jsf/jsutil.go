package jsf

// JavaScript number and Date behaviour json-schema-faker relies on.

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"mock/internal/js"
	"mock/internal/jsonv"
)

// num is Number(v) for the values a schema holds.
func num(v any) float64 { return jsonv.ToNumber(v) }

func isUndef(v any) bool { return jsonv.IsUndefined(v) }

// jsLen is a string's length in UTF-16 code units.
func jsLen(s string) int { return len(js.S(s)) }

// substr is String.prototype.substr(start, length) for start >= 0.
func substr(s string, start, length int) string {
	u := js.S(s)
	if start > len(u) {
		start = len(u)
	}
	end := start + length
	if length < 0 {
		end = start
	}
	if end > len(u) {
		end = len(u)
	}
	return u[start:end].String()
}

// toFixed is Number.prototype.toFixed(digits).
func toFixed(x float64, digits float64) string {
	f := int(digits) // ToIntegerOrInfinity; json-schema-faker passes small integers
	if f < 0 || f > 100 {
		throwJS("RangeError", "toFixed() digits argument must be between 0 and 100")
	}
	if math.IsNaN(x) {
		return "NaN"
	}
	if math.Abs(x) >= 1e21 || math.IsInf(x, 0) {
		return jsonv.NumberString(x)
	}
	sign := ""
	if x < 0 {
		sign = "-"
		x = -x
	}
	r := new(big.Rat).SetFloat64(x)
	scale := new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(f)), nil))
	r.Mul(r, scale)
	r.Add(r, big.NewRat(1, 2))
	n := new(big.Int).Quo(r.Num(), r.Denom()) // floor for non-negative values
	s := n.String()
	if f > 0 {
		for len(s) <= f {
			s = "0" + s
		}
		s = s[:len(s)-f] + "." + s[len(s)-f:]
	}
	if sign == "-" && strings.Trim(s, "0.") == "" {
		// (-0.0001).toFixed(2) is "-0.00": the sign stays.
		return "-" + s
	}
	return sign + s
}

// toExponential is Number.prototype.toExponential() with no argument.
func toExponential(x float64) string {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return jsonv.NumberString(x)
	}
	s := strconv.FormatFloat(x, 'e', -1, 64)
	mant, exp, _ := strings.Cut(s, "e")
	e, _ := strconv.Atoi(exp)
	sign := "+"
	if e < 0 {
		sign = "-"
		e = -e
	}
	return mant + "e" + sign + strconv.Itoa(e)
}

// parseFloatJS is parseFloat for the decimal strings toFixed produces.
func parseFloatJS(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return math.NaN()
	}
	return f
}

// jsDate is a JavaScript Date: milliseconds since the epoch, NaN for an invalid date.
type jsDate float64

const msPerDay = 86400000

// timeClip is TimeClip.
func timeClip(t float64) jsDate {
	if math.IsNaN(t) || math.IsInf(t, 0) || math.Abs(t) > 8.64e15 {
		return jsDate(math.NaN())
	}
	return jsDate(math.Trunc(t) + 0) // +0 turns -0 into 0
}

// toISOString is Date.prototype.toISOString.
func (d jsDate) toISOString() string {
	t := float64(d)
	if math.IsNaN(t) {
		throwJS("RangeError", "Invalid time value")
	}
	ms := int64(t)
	days := floorDiv(ms, msPerDay)
	rem := ms - days*msPerDay
	y, m, dd := civilFromDays(days)
	year := ""
	switch {
	case y >= 0 && y <= 9999:
		year = fmt.Sprintf("%04d", y)
	case y < 0:
		year = fmt.Sprintf("-%06d", -y)
	default:
		year = fmt.Sprintf("+%06d", y)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ", year, m, dd,
		rem/3600000, rem/60000%60, rem/1000%60, rem%1000)
}

func floorDiv(a, b int64) int64 {
	q := a / b
	if (a%b != 0) && ((a < 0) != (b < 0)) {
		q--
	}
	return q
}

// civilFromDays converts days since 1970-01-01 to a proleptic Gregorian date.
func civilFromDays(z int64) (y int64, m, d int) {
	z += 719468
	era := floorDiv(z, 146097)
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y = yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d = int(doy - (153*mp+2)/5 + 1)
	if mp < 10 {
		m = int(mp + 3)
	} else {
		m = int(mp - 9)
	}
	if m <= 2 {
		y++
	}
	return y, m, d
}

// daysFromCivil is the inverse of civilFromDays.
func daysFromCivil(y int64, m, d int) int64 {
	if m <= 2 {
		y--
	}
	era := floorDiv(y, 400)
	yoe := y - era*400
	mm := int64(m)
	var doy int64
	if m > 2 {
		doy = (153*(mm-3)+2)/5 + int64(d) - 1
	} else {
		doy = (153*(mm+9)+2)/5 + int64(d) - 1
	}
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// parseDate is new Date(string) for the forms json-schema-faker builds: the ISO format
// (date only, or date and time with "T" or a space, with or without "Z"). A time without
// "Z" is read as local time, and local time is UTC here. Anything else is an invalid date.
func parseDate(s string) jsDate {
	invalid := jsDate(math.NaN())
	p := 0
	digits := func(n int) (int64, bool) {
		if p+n > len(s) {
			return 0, false
		}
		v := int64(0)
		for i := 0; i < n; i++ {
			c := s[p+i]
			if c < '0' || c > '9' {
				return 0, false
			}
			v = v*10 + int64(c-'0')
		}
		p += n
		return v, true
	}
	var year int64
	var ok bool
	if p < len(s) && (s[p] == '+' || s[p] == '-') {
		neg := s[p] == '-'
		p++
		if year, ok = digits(6); !ok || (neg && year == 0) {
			return invalid
		}
		if neg {
			year = -year
		}
	} else if year, ok = digits(4); !ok {
		return invalid
	}
	month, day := int64(1), int64(1)
	if p < len(s) && s[p] == '-' {
		p++
		if month, ok = digits(2); !ok {
			return invalid
		}
		if p < len(s) && s[p] == '-' {
			p++
			if day, ok = digits(2); !ok {
				return invalid
			}
		}
	}
	// V8 takes any day up to 31 and rolls over into the next month.
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return invalid
	}
	var hh, mi, ss, ms int64
	local := false
	if p < len(s) {
		if s[p] != 'T' && s[p] != ' ' {
			return invalid
		}
		p++
		if hh, ok = digits(2); !ok || p >= len(s) || s[p] != ':' {
			return invalid
		}
		p++
		if mi, ok = digits(2); !ok {
			return invalid
		}
		if p < len(s) && s[p] == ':' {
			p++
			if ss, ok = digits(2); !ok {
				return invalid
			}
			if p < len(s) && s[p] == '.' {
				p++
				start := p
				for p < len(s) && s[p] >= '0' && s[p] <= '9' {
					p++
				}
				if p == start {
					return invalid
				}
				frac := (s[start:p] + "00")[:3]
				ms, _ = strconv.ParseInt(frac, 10, 64)
			}
		}
		if hh > 24 || mi > 59 || ss > 59 || (hh == 24 && (mi != 0 || ss != 0 || ms != 0)) {
			return invalid
		}
		switch {
		case p == len(s):
			local = true
		case s[p] == 'Z' && p+1 == len(s):
		case s[p] == '+' || s[p] == '-':
			sign := int64(1)
			if s[p] == '-' {
				sign = -1
			}
			p++
			oh, ok1 := digits(2)
			if !ok1 || p >= len(s) || s[p] != ':' {
				return invalid
			}
			p++
			om, ok2 := digits(2)
			if !ok2 || p != len(s) {
				return invalid
			}
			mi -= sign * (oh*60 + om)
		default:
			return invalid
		}

	}
	_ = local // local time is UTC in this port
	t := float64(daysFromCivil(year, int(month), int(day))*msPerDay + hh*3600000 + mi*60000 + ss*1000 + ms)
	return timeClip(t)
}

// nowMillis is Date.now(); a variable for tests.
var nowMillis = func() float64 { return float64(time.Now().UnixMilli()) }
