package jsf

// A port of randexp 0.5.3 with the ret 0.3 tokenizer and drange 1.1 it bundles: random
// strings that match a regular expression source. Like json-schema-faker, it reads the
// source with ret (not with JavaScript's RegExp), so the same quirks apply: only upper-case
// hex digits in \u and \x escapes, lookarounds produce nothing, sets are limited to
// printable ASCII.

import (
	"math"
	"strconv"

	"mock/internal/js"
)

// Token types (ret.types).
const (
	tRoot = iota
	tGroup
	tPosition
	tSet
	tRange
	tRepetition
	tReference
	tChar
)

type retToken struct {
	typ int
	// GROUP and ROOT
	stack         []*retToken
	options       [][]*retToken
	remember      bool
	followedBy    bool
	notFollowedBy bool
	groupNumber   int // -1 until assigned
	// SET
	set []*retToken
	not bool
	// RANGE
	from, to int
	// REPETITION
	min, max int // max -1 is Infinity
	value    *retToken
	// CHAR, REFERENCE
	code int
	// POSITION
	pos byte
}

// jsError is a JavaScript error: Name is its constructor ("Error", "SyntaxError",
// "TypeError"), Message its message.
type jsError struct {
	Name    string
	Message string
	path    []string // ParseError's path
	hasPath bool
}

func (e *jsError) Error() string { return e.Message }

// stack is error.stack without the frames: "Name: message".
func (e *jsError) stack() string {
	if e.Message == "" {
		return e.Name
	}
	return e.Name + ": " + e.Message
}

func throwJS(name, msg string) { panic(&jsError{Name: name, Message: msg}) }

func retError(source js.String, msg string) {
	throwJS("SyntaxError", "Invalid regular expression: /"+source.String()+"/: "+msg)
}

func words() []*retToken {
	return []*retToken{{typ: tChar, code: 95}, {typ: tRange, from: 97, to: 122}, {typ: tRange, from: 65, to: 90}, {typ: tRange, from: 48, to: 57}}
}

func ints() []*retToken { return []*retToken{{typ: tRange, from: 48, to: 57}} }

func whitespace() []*retToken {
	var out []*retToken
	for _, c := range []int{9, 10, 11, 12, 13, 32, 160, 5760} {
		out = append(out, &retToken{typ: tChar, code: c})
	}
	out = append(out, &retToken{typ: tRange, from: 8192, to: 8202})
	for _, c := range []int{8232, 8233, 8239, 8287, 12288, 65279} {
		out = append(out, &retToken{typ: tChar, code: c})
	}
	return out
}

func notAnyChar() []*retToken {
	return []*retToken{{typ: tChar, code: 10}, {typ: tChar, code: 13}, {typ: tChar, code: 8232}, {typ: tChar, code: 8233}}
}

func setOf(items []*retToken, not bool) *retToken { return &retToken{typ: tSet, set: items, not: not} }

func isHexUpper(c uint16) bool { return c >= '0' && c <= '9' || c >= 'A' && c <= 'F' }
func isOctal(c uint16) bool    { return c >= '0' && c <= '7' }

const ctrlChars = "@ABCDEFGHIJKLMNOPQRSTUVWXYZ[\\]^ ?"

// strToChars is ret's util.strToChars: it decodes escapes for characters into the
// characters themselves (escaping the ones that are special in a regex).
func strToChars(str js.String) js.String {
	var out js.String
	n := len(str)
	at := func(i int) int {
		if i < n {
			return int(str[i])
		}
		return -1
	}
	// escape matches \u, \x, octal, \c or \[0tnvfr] at i (the backslash), returning the
	// code and the end.
	escape := func(i int) (code int, end int, ok bool) {
		if at(i) != '\\' {
			return 0, 0, false
		}
		c := at(i + 1)
		switch {
		case c == 'u' && i+5 < n+0 && isHexUpper(str[i+2]) && isHexUpper(str[i+3]) && isHexUpper(str[i+4]) && i+5 <= n-1 && isHexUpper(str[i+5]):
			v, _ := strconv.ParseInt(str[i+2:i+6].String(), 16, 32)
			return int(v), i + 6, true
		case c == 'x' && i+3 < n && isHexUpper(str[i+2]) && isHexUpper(str[i+3]):
			v, _ := strconv.ParseInt(str[i+2:i+4].String(), 16, 32)
			return int(v), i + 4, true
		}
		// (0?[0-7]{2})
		if c == '0' && i+3 < n && isOctal(str[i+2]) && isOctal(str[i+3]) {
			v, _ := strconv.ParseInt(str[i+1:i+4].String(), 8, 32)
			return int(v), i + 4, true
		}
		if c >= 0 && isOctal(uint16(c)) && i+2 < n && isOctal(str[i+2]) {
			v, _ := strconv.ParseInt(str[i+1:i+3].String(), 8, 32)
			return int(v), i + 3, true
		}
		if c == 'c' && i+2 < n {
			for k, ch := range ctrlChars {
				if int(str[i+2]) == int(ch) && ch != ' ' {
					return k, i + 3, true
				}
			}
		}
		switch c {
		case '0':
			return 0, i + 2, true
		case 't':
			return 9, i + 2, true
		case 'n':
			return 10, i + 2, true
		case 'v':
			return 11, i + 2, true
		case 'f':
			return 12, i + 2, true
		case 'r':
			return 13, i + 2, true
		}
		return 0, 0, false
	}
	for i := 0; i < n; {
		// (\[\\b\])
		if i+3 < n && str[i] == '[' && str[i+1] == '\\' && str[i+2] == 'b' && str[i+3] == ']' {
			out = appendChar(out, 8)
			i += 4
			continue
		}
		// (\\)?\\(?:...): an escaped backslash in front keeps the match as it is.
		if at(i) == '\\' {
			if _, end, ok := escape(i + 1); ok {
				out = append(out, str[i:end]...)
				i = end
				continue
			}
			if code, end, ok := escape(i); ok {
				out = appendChar(out, code)
				i = end
				continue
			}
		}
		out = append(out, str[i])
		i++
	}
	return out
}

func appendChar(out js.String, code int) js.String {
	switch code {
	case '[', ']', '{', '}', '^', '$', '.', '|', '?', '*', '+', '(', ')':
		out = append(out, '\\')
	}
	return append(out, uint16(code))
}

func isLineTerminator(c uint16) bool { return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 }

// tokenizeClass is ret's util.tokenizeClass: the tokens of a character class body and the
// index just past its closing bracket.
func tokenizeClass(str, source js.String) ([]*retToken, int) {
	var tokens []*retToken
	n := len(str)
	p := 0
	for p < n {
		c := str[p]
		// \w \d \s \W \D \S
		if c == '\\' && p+1 < n {
			switch str[p+1] {
			case 'w':
				tokens = append(tokens, setOf(words(), false))
				p += 2
				continue
			case 'd':
				tokens = append(tokens, setOf(ints(), false))
				p += 2
				continue
			case 's':
				tokens = append(tokens, setOf(whitespace(), false))
				p += 2
				continue
			case 'W':
				tokens = append(tokens, setOf(words(), true))
				p += 2
				continue
			case 'D':
				tokens = append(tokens, setOf(ints(), true))
				p += 2
				continue
			case 'S':
				tokens = append(tokens, setOf(whitespace(), true))
				p += 2
				continue
			}
		}
		// a range: (?:\\(.)|([^\]\\]))-(?:\\)?([^\]])
		from, q := -1, 0
		if c == '\\' && p+1 < n && !isLineTerminator(str[p+1]) {
			from, q = int(str[p+1]), p+2
		} else if c != ']' && c != '\\' {
			from, q = int(c), p+1
		}
		if from >= 0 && q < n && str[q] == '-' {
			q++
			to, end := -1, 0
			if q < n && str[q] == '\\' && q+1 < n && str[q+1] != ']' {
				to, end = int(str[q+1]), q+2
			} else if q < n && str[q] != ']' {
				to, end = int(str[q]), q+1
			}
			if to >= 0 {
				tokens = append(tokens, &retToken{typ: tRange, from: from, to: to})
				p = end
				continue
			}
		}
		if c == ']' {
			return tokens, p + 1
		}
		// (?:\\)?([^])
		if c == '\\' && p+1 < n {
			tokens = append(tokens, &retToken{typ: tChar, code: int(str[p+1])})
			p += 2
			continue
		}
		tokens = append(tokens, &retToken{typ: tChar, code: int(c)})
		p++
	}
	retError(source, "Unterminated character class")
	return nil, 0
}

// retParse is ret(regexpStr): the token tree of a regular expression source.
func retParse(source js.String) *retToken {
	start := &retToken{typ: tRoot, groupNumber: -1}
	lastGroup := start
	last := &start.stack
	var groupStack []*retToken
	repeatErr := func(i int) { retError(source, "Nothing to repeat at column "+strconv.Itoa(i-1)) }
	str := strToChars(source)
	l := len(str)
	i := 0
	push := func(t *retToken) { *last = append(*last, t) }
	pop := func() *retToken {
		s := *last
		t := s[len(s)-1]
		*last = s[:len(s)-1]
		return t
	}
	for i < l {
		c := str[i]
		i++
		switch c {
		case '\\':
			if i >= l {
				i++
				throwJS("TypeError", "Cannot read properties of undefined (reading 'charCodeAt')")
			}
			c = str[i]
			i++
			switch c {
			case 'b':
				push(&retToken{typ: tPosition, pos: 'b'})
			case 'B':
				push(&retToken{typ: tPosition, pos: 'B'})
			case 'w':
				push(setOf(words(), false))
			case 'W':
				push(setOf(words(), true))
			case 'd':
				push(setOf(ints(), false))
			case 'D':
				push(setOf(ints(), true))
			case 's':
				push(setOf(whitespace(), false))
			case 'S':
				push(setOf(whitespace(), true))
			default:
				if c >= '0' && c <= '9' {
					push(&retToken{typ: tReference, code: int(c - '0')})
				} else {
					push(&retToken{typ: tChar, code: int(c)})
				}
			}
		case '^':
			push(&retToken{typ: tPosition, pos: '^'})
		case '$':
			push(&retToken{typ: tPosition, pos: '$'})
		case '[':
			not := false
			if i < l && str[i] == '^' {
				not = true
				i++
			}
			tokens, n := tokenizeClass(str[i:], source)
			i += n
			push(&retToken{typ: tSet, set: tokens, not: not})
		case '.':
			push(setOf(notAnyChar(), true))
		case '(':
			group := &retToken{typ: tGroup, remember: true, groupNumber: -1}
			if i < l && str[i] == '?' {
				next := -1
				if i+1 < l {
					next = int(str[i+1])
				}
				i += 2
				switch next {
				case '=':
					group.followedBy = true
				case '!':
					group.notFollowedBy = true
				case ':':
				default:
					ch := "undefined"
					if next >= 0 {
						ch = js.String{uint16(next)}.String()
					}
					retError(source, "Invalid group, character '"+ch+"' after '?' at column "+strconv.Itoa(i-1))
				}
				group.remember = false
			}
			push(group)
			groupStack = append(groupStack, lastGroup)
			lastGroup = group
			last = &group.stack
		case ')':
			if len(groupStack) == 0 {
				retError(source, "Unmatched ) at column "+strconv.Itoa(i-1))
			}
			lastGroup = groupStack[len(groupStack)-1]
			groupStack = groupStack[:len(groupStack)-1]
			if lastGroup.options != nil {
				last = &lastGroup.options[len(lastGroup.options)-1]
			} else {
				last = &lastGroup.stack
			}
		case '|':
			if lastGroup.options == nil {
				lastGroup.options = [][]*retToken{lastGroup.stack}
				lastGroup.stack = nil
			}
			lastGroup.options = append(lastGroup.options, []*retToken{})
			last = &lastGroup.options[len(lastGroup.options)-1]
		case '{':
			if min, max, n, ok := repetitionBraces(str[i:]); ok {
				if len(*last) == 0 {
					repeatErr(i)
				}
				i += n
				push(&retToken{typ: tRepetition, min: min, max: max, value: pop()})
			} else {
				push(&retToken{typ: tChar, code: 123})
			}
		case '?', '+', '*':
			if len(*last) == 0 {
				repeatErr(i)
			}
			min, max := 0, 1
			if c == '+' {
				min, max = 1, -1
			} else if c == '*' {
				max = -1
			}
			push(&retToken{typ: tRepetition, min: min, max: max, value: pop()})
		default:
			push(&retToken{typ: tChar, code: int(c)})
		}
	}
	if len(groupStack) != 0 {
		retError(source, "Unterminated group")
	}
	return start
}

// repetitionBraces matches /^(\d+)(,(\d+)?)?\}/.
func repetitionBraces(s js.String) (min, max, n int, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, 0, 0, false
	}
	min = parseIntPrefix(s[:i])
	max = min
	if i < len(s) && s[i] == ',' {
		j := i + 1
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		if j > i+1 {
			max = parseIntPrefix(s[i+1 : j])
		} else {
			max = -1
		}
		i = j
	}
	if i < len(s) && s[i] == '}' {
		return min, max, i + 1, true
	}
	return 0, 0, 0, false
}

func parseIntPrefix(s js.String) int {
	f, _ := strconv.ParseFloat(s.String(), 64)
	if f > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(f)
}

// dRange is drange's DRange: a set of integers as sorted, non-touching subranges.
type dRange struct{ ranges [][2]int }

func subLen(r [2]int) int { return 1 + r[1] - r[0] }

func (d *dRange) length() int {
	n := 0
	for _, r := range d.ranges {
		n += subLen(r)
	}
	return n
}

func overlaps(a, b [2]int) bool { return !(a[1] < b[0] || a[0] > b[1]) }
func touches(a, b [2]int) bool  { return !(a[1]+1 < b[0] || a[0]-1 > b[1]) }

func (d *dRange) addSub(sub [2]int) {
	i := 0
	for i < len(d.ranges) && !touches(sub, d.ranges[i]) {
		i++
	}
	newRanges := append([][2]int{}, d.ranges[:i]...)
	for i < len(d.ranges) && touches(sub, d.ranges[i]) {
		sub = [2]int{min(sub[0], d.ranges[i][0]), max(sub[1], d.ranges[i][1])}
		i++
	}
	newRanges = append(newRanges, sub)
	d.ranges = append(newRanges, d.ranges[i:]...)
}

func (d *dRange) add(o *dRange) {
	for _, r := range o.ranges {
		d.addSub(r)
	}
}

func subtractSub(r, o [2]int) [][2]int {
	switch {
	case o[0] <= r[0] && o[1] >= r[1]:
		return nil
	case o[0] > r[0] && o[1] < r[1]:
		return [][2]int{{r[0], o[0] - 1}, {o[1] + 1, r[1]}}
	case o[0] <= r[0]:
		return [][2]int{{o[1] + 1, r[1]}}
	}
	return [][2]int{{r[0], o[0] - 1}}
}

func (d *dRange) subtract(o *dRange) {
	for _, sub := range o.ranges {
		i := 0
		for i < len(d.ranges) && !overlaps(sub, d.ranges[i]) {
			i++
		}
		newRanges := append([][2]int{}, d.ranges[:i]...)
		for i < len(d.ranges) && overlaps(sub, d.ranges[i]) {
			newRanges = append(newRanges, subtractSub(d.ranges[i], sub)...)
			i++
		}
		d.ranges = append(newRanges, d.ranges[i:]...)
	}
}

func (d *dRange) intersect(o *dRange) {
	var newRanges [][2]int
	for _, sub := range o.ranges {
		i := 0
		for i < len(d.ranges) && !overlaps(sub, d.ranges[i]) {
			i++
		}
		for i < len(d.ranges) && overlaps(sub, d.ranges[i]) {
			newRanges = append(newRanges, [2]int{max(d.ranges[i][0], sub[0]), min(d.ranges[i][1], sub[1])})
			i++
		}
	}
	d.ranges = newRanges
}

func (d *dRange) index(index int) int {
	i := 0
	for i < len(d.ranges) && subLen(d.ranges[i]) <= index {
		index -= subLen(d.ranges[i])
		i++
	}
	if i >= len(d.ranges) {
		throwJS("TypeError", "Cannot read properties of undefined (reading 'low')")
	}
	return d.ranges[i][0] + index
}

// randExp generates strings for a regex source with json-schema-faker's settings.
type randExp struct {
	max     int // repetitions past the minimum for * and +
	randInt func(a, b int) int
}

func (r *randExp) gen(source string) string {
	tokens := retParse(js.S(source))
	var out js.String
	var groups []js.String
	var hasGroup []bool
	var genTok func(t *retToken) js.String
	genTok = func(t *retToken) js.String {
		switch t.typ {
		case tRoot, tGroup:
			if t.followedBy || t.notFollowedBy {
				return nil
			}
			if t.remember && t.groupNumber < 0 {
				groups = append(groups, nil)
				hasGroup = append(hasGroup, false)
				t.groupNumber = len(groups) - 1
			}
			stack := t.stack
			if t.options != nil {
				stack = t.options[r.randInt(0, len(t.options)-1)]
			}
			var s js.String
			for _, x := range stack {
				s = append(s, genTok(x)...)
			}
			if t.remember {
				groups[t.groupNumber] = s
				hasGroup[t.groupNumber] = true
			}
			return s
		case tPosition:
			return nil
		case tSet:
			set := r.expand(t)
			n := set.length()
			if n == 0 {
				return nil
			}
			return js.String{uint16(set.index(r.randInt(0, n-1)))}
		case tRepetition:
			hi := t.max
			if hi < 0 {
				hi = t.min + r.max
			}
			n := r.randInt(t.min, hi)
			var s js.String
			for i := 0; i < n; i++ {
				s = append(s, genTok(t.value)...)
			}
			return s
		case tReference:
			if k := t.code - 1; k >= 0 && k < len(groups) {
				return groups[k]
			}
			return nil
		case tChar:
			return js.String{uint16(t.code)}
		}
		return nil
	}
	out = genTok(tokens)
	return out.String()
}

func (r *randExp) expand(t *retToken) *dRange {
	switch t.typ {
	case tChar:
		return &dRange{ranges: [][2]int{{t.code, t.code}}}
	case tRange:
		return &dRange{ranges: [][2]int{{t.from, t.to}}}
	}
	d := &dRange{}
	for _, s := range t.set {
		d.add(r.expand(s))
	}
	def := &dRange{ranges: [][2]int{{32, 126}}}
	if t.not {
		def.subtract(d)
	} else {
		def.intersect(d)
	}
	return def
}
