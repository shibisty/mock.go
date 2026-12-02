// Package jsregex is a backtracking matcher for JavaScript regular expressions (the
// syntax of new RegExp(source, "u")), for the patterns Go's RE2 cannot run: lookahead,
// lookbehind and back-references. Matching is on code points; there are no flags.
package jsregex

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// Regexp is a compiled pattern.
type Regexp struct {
	root   node
	groups int
	names  map[string]int
}

// ErrSyntax is returned for a pattern that is not a valid regular expression.
var ErrSyntax = errors.New("jsregex: invalid regular expression")

type node interface {
	// match tries to match at i and calls k with the end position; it returns k's result.
	match(m *matcher, i int, k func(int) bool) bool
}

type matcher struct {
	in   []rune
	caps []int // start, end per group (-1 unset)
}

// Compile parses a pattern.
func Compile(src string) (re *Regexp, err error) {
	p := &parser{src: []rune(src), names: map[string]int{}}
	defer func() {
		if r := recover(); r != nil {
			if r == errParse {
				re, err = nil, ErrSyntax
				return
			}
			panic(r)
		}
	}()
	// group count first, for forward references
	p.countGroups()
	root := p.parseAlt()
	if p.pos < len(p.src) {
		panic(errParse)
	}
	return &Regexp{root: root, groups: p.groupCount, names: p.names}, nil
}

// MatchString is RegExp.prototype.test(s).
func (re *Regexp) MatchString(s string) bool {
	in := []rune(s)
	for start := 0; start <= len(in); start++ {
		m := &matcher{in: in, caps: make([]int, 2*(re.groups+1))}
		for i := range m.caps {
			m.caps[i] = -1
		}
		if re.root.match(m, start, func(int) bool { return true }) {
			return true
		}
	}
	return false
}

var errParse = errors.New("parse")

type parser struct {
	src        []rune
	pos        int
	groupCount int
	nextGroup  int
	names      map[string]int
}

func (p *parser) peek() rune {
	if p.pos < len(p.src) {
		return p.src[p.pos]
	}
	return -1
}

func (p *parser) eat(r rune) bool {
	if p.peek() == r {
		p.pos++
		return true
	}
	return false
}

func (p *parser) countGroups() {
	inClass := false
	for i := 0; i < len(p.src); i++ {
		c := p.src[i]
		switch {
		case c == '\\':
			i++
		case c == '[':
			inClass = true
		case c == ']':
			inClass = false
		case c == '(' && !inClass:
			if i+1 < len(p.src) && p.src[i+1] == '?' {
				if i+2 < len(p.src) && p.src[i+2] == '<' && i+3 < len(p.src) && p.src[i+3] != '=' && p.src[i+3] != '!' {
					p.groupCount++
				}
				continue
			}
			p.groupCount++
		}
	}
}

type alt []node
type seq []node

func (a alt) match(m *matcher, i int, k func(int) bool) bool {
	for _, n := range a {
		if n.match(m, i, k) {
			return true
		}
	}
	return false
}

func (s seq) match(m *matcher, i int, k func(int) bool) bool {
	if len(s) == 0 {
		return k(i)
	}
	return s[0].match(m, i, func(j int) bool { return s[1:].match(m, j, k) })
}

func (p *parser) parseAlt() node {
	var alts alt
	for {
		alts = append(alts, p.parseSeq())
		if !p.eat('|') {
			break
		}
	}
	if len(alts) == 1 {
		return alts[0]
	}
	return alts
}

func (p *parser) parseSeq() node {
	var s seq
	for p.pos < len(p.src) && p.peek() != '|' && p.peek() != ')' {
		atom := p.parseAtom()
		s = append(s, p.parseQuant(atom))
	}
	return s
}

type quant struct {
	n        node
	min, max int // max -1: unbounded
	lazy     bool
}

func (q *quant) match(m *matcher, i int, k func(int) bool) bool {
	var try func(count, at int) bool
	try = func(count, at int) bool {
		more := func() bool {
			if q.max >= 0 && count >= q.max {
				return false
			}
			return q.n.match(m, at, func(j int) bool {
				if j == at && count >= q.min {
					return false // an empty iteration ends the loop
				}
				return try(count+1, j)
			})
		}
		if count < q.min {
			return more()
		}
		if q.lazy {
			return k(at) || more()
		}
		return more() || k(at)
	}
	return try(0, i)
}

func (p *parser) parseQuant(atom node) node {
	var min, max int
	switch p.peek() {
	case '*':
		p.pos++
		min, max = 0, -1
	case '+':
		p.pos++
		min, max = 1, -1
	case '?':
		p.pos++
		min, max = 0, 1
	case '{':
		save := p.pos
		p.pos++
		a, ok := p.number()
		if !ok {
			panic(errParse)
		}
		min, max = a, a
		if p.eat(',') {
			if b, ok := p.number(); ok {
				max = b
			} else {
				max = -1
			}
		}
		if !p.eat('}') {
			p.pos = save
			panic(errParse)
		}
		if max >= 0 && max < min {
			panic(errParse)
		}
	default:
		return atom
	}
	switch atom.(type) {
	case assertion, *look:
		panic(errParse)
	}
	lazy := p.eat('?')
	return &quant{n: atom, min: min, max: max, lazy: lazy}
}

func (p *parser) number() (int, bool) {
	start := p.pos
	for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
		p.pos++
	}
	if p.pos == start {
		return 0, false
	}
	n, err := strconv.Atoi(string(p.src[start:p.pos]))
	if err != nil {
		n = 1 << 30
	}
	return n, true
}

type assertion struct{ kind rune } // ^ $ b B

func isWord(r rune) bool {
	return r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
}

func (a assertion) match(m *matcher, i int, k func(int) bool) bool {
	switch a.kind {
	case '^':
		return i == 0 && k(i)
	case '$':
		return i == len(m.in) && k(i)
	}
	before := i > 0 && isWord(m.in[i-1])
	after := i < len(m.in) && isWord(m.in[i])
	if (before != after) == (a.kind == 'b') {
		return k(i)
	}
	return false
}

type look struct {
	n      node
	behind bool
	neg    bool
}

func (l *look) match(m *matcher, i int, k func(int) bool) bool {
	saved := append([]int(nil), m.caps...)
	var ok bool
	if l.behind {
		for j := i; j >= 0 && !ok; j-- {
			ok = l.n.match(m, j, func(e int) bool { return e == i })
		}
	} else {
		ok = l.n.match(m, i, func(int) bool { return true })
	}
	if l.neg {
		copy(m.caps, saved)
		if ok {
			return false
		}
		return k(i)
	}
	if !ok {
		copy(m.caps, saved)
		return false
	}
	if k(i) {
		return true
	}
	copy(m.caps, saved)
	return false
}

type group struct {
	n   node
	idx int // 0: not capturing
}

func (g *group) match(m *matcher, i int, k func(int) bool) bool {
	if g.idx == 0 {
		return g.n.match(m, i, k)
	}
	s0, e0 := m.caps[2*g.idx], m.caps[2*g.idx+1]
	ok := g.n.match(m, i, func(j int) bool {
		ps, pe := m.caps[2*g.idx], m.caps[2*g.idx+1]
		m.caps[2*g.idx], m.caps[2*g.idx+1] = i, j
		if k(j) {
			return true
		}
		m.caps[2*g.idx], m.caps[2*g.idx+1] = ps, pe
		return false
	})
	if !ok {
		m.caps[2*g.idx], m.caps[2*g.idx+1] = s0, e0
	}
	return ok
}

type backref struct{ idx int }

func (b backref) match(m *matcher, i int, k func(int) bool) bool {
	s, e := m.caps[2*b.idx], m.caps[2*b.idx+1]
	if s < 0 || e < 0 {
		return k(i)
	}
	n := e - s
	if i+n > len(m.in) {
		return false
	}
	for j := 0; j < n; j++ {
		if m.in[s+j] != m.in[i+j] {
			return false
		}
	}
	return k(i + n)
}

type class struct {
	ranges [][2]rune
	sets   []func(rune) bool
	neg    bool
}

func (c *class) has(r rune) bool {
	in := false
	for _, rg := range c.ranges {
		if r >= rg[0] && r <= rg[1] {
			in = true
			break
		}
	}
	if !in {
		for _, f := range c.sets {
			if f(r) {
				in = true
				break
			}
		}
	}
	return in != c.neg
}

func (c *class) match(m *matcher, i int, k func(int) bool) bool {
	if i < len(m.in) && c.has(m.in[i]) {
		return k(i + 1)
	}
	return false
}

func isSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a || unicode.Is(unicode.Zs, r)
}

func digit(r rune) bool { return r >= '0' && r <= '9' }

func not(f func(rune) bool) func(rune) bool { return func(r rune) bool { return !f(r) } }

func charClass(c rune) func(rune) bool {
	switch c {
	case 'd':
		return digit
	case 'D':
		return not(digit)
	case 'w':
		return isWord
	case 'W':
		return not(isWord)
	case 's':
		return isSpace
	case 'S':
		return not(isSpace)
	}
	return nil
}

func lit(r rune) *class { return &class{ranges: [][2]rune{{r, r}}} }

func (p *parser) parseAtom() node {
	c := p.peek()
	p.pos++
	switch c {
	case '^', '$':
		return assertion{c}
	case '.':
		return &class{ranges: [][2]rune{{'\n', '\n'}, {'\r', '\r'}, {0x2028, 0x2029}}, neg: true}
	case '(':
		return p.parseGroup()
	case '[':
		return p.parseClass()
	case '\\':
		return p.parseEscape(false)
	case '*', '+', '?', '{', '}', ']', ')':
		panic(errParse) // u-mode: no lone quantifiers or brackets
	}
	return lit(c)
}

func (p *parser) parseGroup() node {
	if p.eat('?') {
		switch {
		case p.eat(':'):
			n := p.parseAlt()
			p.expect(')')
			return &group{n: n}
		case p.eat('='):
			n := p.parseAlt()
			p.expect(')')
			return &look{n: n}
		case p.eat('!'):
			n := p.parseAlt()
			p.expect(')')
			return &look{n: n, neg: true}
		case p.eat('<'):
			if p.eat('=') {
				n := p.parseAlt()
				p.expect(')')
				return &look{n: n, behind: true}
			}
			if p.eat('!') {
				n := p.parseAlt()
				p.expect(')')
				return &look{n: n, behind: true, neg: true}
			}
			start := p.pos
			for p.pos < len(p.src) && p.src[p.pos] != '>' {
				p.pos++
			}
			name := string(p.src[start:p.pos])
			p.expect('>')
			p.nextGroup++
			idx := p.nextGroup
			if name == "" {
				panic(errParse)
			}
			if _, dup := p.names[name]; dup {
				panic(errParse)
			}
			p.names[name] = idx
			n := p.parseAlt()
			p.expect(')')
			return &group{n: n, idx: idx}
		}
		panic(errParse)
	}
	p.nextGroup++
	idx := p.nextGroup
	n := p.parseAlt()
	p.expect(')')
	return &group{n: n, idx: idx}
}

func (p *parser) expect(r rune) {
	if !p.eat(r) {
		panic(errParse)
	}
}

func (p *parser) hex(n int) rune {
	if p.pos+n > len(p.src) {
		panic(errParse)
	}
	v, err := strconv.ParseUint(string(p.src[p.pos:p.pos+n]), 16, 32)
	if err != nil {
		panic(errParse)
	}
	p.pos += n
	return rune(v)
}

// parseEscape reads after a backslash; inClass gives class semantics (\b is backspace).
func (p *parser) parseEscape(inClass bool) node {
	c := p.peek()
	if c < 0 {
		panic(errParse)
	}
	p.pos++
	if f := charClass(c); f != nil {
		return &class{sets: []func(rune) bool{f}}
	}
	switch c {
	case 'b':
		if inClass {
			return lit('\b')
		}
		return assertion{'b'}
	case 'B':
		if inClass {
			panic(errParse)
		}
		return assertion{'B'}
	case 't':
		return lit('\t')
	case 'n':
		return lit('\n')
	case 'r':
		return lit('\r')
	case 'v':
		return lit('\v')
	case 'f':
		return lit('\f')
	case '0':
		if digit(p.peek()) {
			panic(errParse)
		}
		return lit(0)
	case 'x':
		return lit(p.hex(2))
	case 'u':
		if p.eat('{') {
			start := p.pos
			for p.pos < len(p.src) && p.src[p.pos] != '}' {
				p.pos++
			}
			v, err := strconv.ParseUint(string(p.src[start:p.pos]), 16, 32)
			if err != nil || v > 0x10ffff {
				panic(errParse)
			}
			p.expect('}')
			return lit(rune(v))
		}
		r := p.hex(4)
		if r >= 0xd800 && r <= 0xdbff && p.pos+1 < len(p.src) && p.src[p.pos] == '\\' && p.src[p.pos+1] == 'u' {
			save := p.pos
			p.pos += 2
			lo := p.hex(4)
			if lo >= 0xdc00 && lo <= 0xdfff {
				return lit((r-0xd800)<<10 + (lo - 0xdc00) + 0x10000)
			}
			p.pos = save
		}
		return lit(r)
	case 'c':
		l := p.peek()
		if l >= 'a' && l <= 'z' || l >= 'A' && l <= 'Z' {
			p.pos++
			return lit(l % 32)
		}
		panic(errParse)
	case 'k':
		if inClass {
			panic(errParse)
		}
		p.expect('<')
		start := p.pos
		for p.pos < len(p.src) && p.src[p.pos] != '>' {
			p.pos++
		}
		name := string(p.src[start:p.pos])
		p.expect('>')
		idx, ok := p.names[name]
		if !ok {
			// a forward reference to a group defined later
			idx = p.lookupName(name)
		}
		return backref{idx}
	case '-':
		if inClass {
			return lit('-')
		}
		panic(errParse)
	}
	if digit(c) {
		if inClass {
			panic(errParse)
		}
		p.pos--
		n, _ := p.number()
		if n > p.groupCount {
			panic(errParse)
		}
		return backref{n}
	}
	// u-mode identity escapes: syntax characters and /
	if strings.ContainsRune(`^$\.*+?()[]{}|/`, c) {
		return lit(c)
	}
	panic(errParse)
}

// lookupName finds a named group defined later in the pattern.
func (p *parser) lookupName(name string) int {
	idx := 0
	inClass := false
	for i := 0; i < len(p.src); i++ {
		c := p.src[i]
		switch {
		case c == '\\':
			i++
		case c == '[':
			inClass = true
		case c == ']':
			inClass = false
		case c == '(' && !inClass:
			if i+1 < len(p.src) && p.src[i+1] == '?' {
				if i+2 < len(p.src) && p.src[i+2] == '<' && i+3 < len(p.src) && p.src[i+3] != '=' && p.src[i+3] != '!' {
					idx++
					end := i + 3
					for end < len(p.src) && p.src[end] != '>' {
						end++
					}
					if string(p.src[i+3:end]) == name {
						return idx
					}
				}
				continue
			}
			idx++
		}
	}
	panic(errParse)
}

func (p *parser) parseClass() node {
	c := &class{}
	if p.eat('^') {
		c.neg = true
	}
	for {
		r := p.peek()
		if r < 0 {
			panic(errParse)
		}
		if r == ']' {
			p.pos++
			return c
		}
		lo, loSet := p.classAtom()
		if p.peek() == '-' && p.pos+1 < len(p.src) && p.src[p.pos+1] != ']' {
			p.pos++
			hi, hiSet := p.classAtom()
			if loSet != nil || hiSet != nil || hi < lo {
				panic(errParse)
			}
			c.ranges = append(c.ranges, [2]rune{lo, hi})
			continue
		}
		if loSet != nil {
			c.sets = append(c.sets, loSet)
		} else {
			c.ranges = append(c.ranges, [2]rune{lo, lo})
		}
	}
}

// classAtom reads one class member: a character, or a set escape (\d...).
func (p *parser) classAtom() (rune, func(rune) bool) {
	r := p.peek()
	p.pos++
	if r != '\\' {
		return r, nil
	}
	n := p.parseEscape(true)
	switch x := n.(type) {
	case *class:
		if len(x.ranges) == 1 && len(x.sets) == 0 && !x.neg && x.ranges[0][0] == x.ranges[0][1] {
			return x.ranges[0][0], nil
		}
		return 0, x.has
	}
	panic(errParse)
}
