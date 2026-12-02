// Package urlpattern is a port of @msw/url's matchPattern (MIT): matching a URL against a
// path pattern with :params, modifiers (? + *) and wildcards, as MSW does for request
// handlers. Strings are UTF-16 (internal/js) so indexes and lengths behave as in JavaScript.
package urlpattern

import (
	"fmt"
	"strings"
	"sync"

	"mock/internal/js"
)

// Params are the captured parameters: a string, or []string for a repeated name.
type Params map[string]any

// Result is the outcome of a match.
type Result struct {
	Matches bool
	Params  Params
}

const (
	asterisk     = '*'
	slash        = '/'
	colon        = ':'
	questionMark = '?'
	plus         = '+'
	backslash    = '\\'
	underscore   = '_'
	openBracket  = '['
	closeBracket = ']'
	upperA       = 'A'
	upperZ       = 'Z'
)

type tokenType int

const (
	literal tokenType = iota
	wildcard
	param
)

type token struct {
	typ                     tokenType
	value                   js.String // literal
	name                    string    // param
	modifier                byte      // param: 0, '?', '+', '*'
	nextLiteral             js.String // nil: undefined
	nextLiteralWithoutSlash js.String // nil: undefined
}

const (
	// MaxInputLength is the longest input (in UTF-16 code units) matchPattern accepts.
	MaxInputLength     = 8192
	patternCacheLimit  = 1000
	maxMatchSteps      = 100_000
	errInputTooLongFmt = "matchPattern: input URL exceeds the maximum allowed length of %d characters (received %d)."
)

type parsedPattern struct {
	tokens            []*token
	isLiteralOnly     bool
	hasTrailingSlash  bool
	normalizedPattern js.String
}

// The pattern cache is an insertion-ordered map evicting its oldest entry, like the
// original's Map.
var cache = struct {
	sync.Mutex
	m     map[string]*parsedPattern
	order []string
}{m: map[string]*parsedPattern{}}

func noMatch() Result { return Result{Matches: false, Params: Params{}} }

func isIdentStart(c uint16) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == underscore
}

func isIdentChar(c uint16) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// lowercaseSchemeAndHost lowercases the scheme and the host of a URL; the userinfo, the
// path and :param names in the host keep their case.
func lowercaseSchemeAndHost(url js.String) js.String {
	sep := url.IndexOf(js.S("://"), 0)
	if sep == -1 {
		return url
	}
	if url.IndexOfUnit(slash, 0) != sep+1 {
		return url
	}
	authorityStart := sep + 3
	hostEnd := url.IndexOfUnit(slash, authorityStart)
	if hostEnd == -1 {
		hostEnd = len(url)
	}
	needs := false
	for i := 0; i < hostEnd; i++ {
		c := url[i]
		if (c >= upperA && c <= upperZ) || c > 127 {
			needs = true
			break
		}
	}
	if !needs {
		return url
	}
	userinfoEnd := url.LastIndexOfUnit('@', hostEnd-1)
	lower := func(s js.String) js.String { return js.S(js.ToLower(s.String())) }

	var result js.String
	plainStart, i := 0, 0
	inBrackets := false
	for i < hostEnd {
		if i == authorityStart && userinfoEnd >= authorityStart {
			result = js.Concat(result, lower(url.Slice(plainStart, i)), url.Slice(i, userinfoEnd+1))
			i = userinfoEnd + 1
			plainStart = i
			continue
		}
		c := url[i]
		if c == openBracket {
			inBrackets = true
		} else if c == closeBracket {
			inBrackets = false
		} else if c == colon && !inBrackets && i+1 < hostEnd && isIdentStart(url[i+1]) {
			result = js.Concat(result, lower(url.Slice(plainStart, i)))
			paramStart := i
			i++
			for i < hostEnd && isIdentChar(url[i]) {
				i++
			}
			result = js.Concat(result, url.Slice(paramStart, i))
			plainStart = i
			continue
		}
		i++
	}
	return js.Concat(result, lower(url.Slice(plainStart, hostEnd)), url.Slice(hostEnd, len(url)))
}

func parsePatternOrGetFromCache(pattern string) *parsedPattern {
	cache.Lock()
	defer cache.Unlock()
	if p, ok := cache.m[pattern]; ok {
		return p
	}
	normalized := lowercaseSchemeAndHost(js.S(pattern))
	tokens := parsePattern(normalized)
	isLiteralOnly := normalized.IndexOfUnit(backslash, 0) == -1
	for i := 0; isLiteralOnly && i < len(tokens); i++ {
		if tokens[i].typ != literal {
			isLiteralOnly = false
		}
	}
	hasTrailingSlash := false
	if n := len(tokens); n > 0 {
		last := tokens[n-1]
		hasTrailingSlash = last.typ == literal && len(last.value) > 0 && last.value[len(last.value)-1] == slash
	}
	if len(cache.order) >= patternCacheLimit {
		delete(cache.m, cache.order[0])
		cache.order = cache.order[1:]
	}
	p := &parsedPattern{tokens: tokens, isLiteralOnly: isLiteralOnly, hasTrailingSlash: hasTrailingSlash, normalizedPattern: normalized}
	cache.m[pattern] = p
	cache.order = append(cache.order, pattern)
	return p
}

func parsePattern(pattern js.String) []*token {
	var tokens []*token
	i, length := 0, len(pattern)
	inBrackets := false
	for i < length {
		code := pattern[i]
		if code == backslash && i+1 < length {
			// Escaped character: handled by the literal branch below.
		} else if code == asterisk && !inBrackets {
			tokens = append(tokens, &token{typ: wildcard})
			i++
			continue
		} else if code == colon && !inBrackets && i+1 < length && isIdentStart(pattern[i+1]) {
			i++
			start := i
			for i < length && isIdentChar(pattern[i]) {
				i++
			}
			name := pattern.Slice(start, i).String()
			var modifier byte
			if i < length {
				if m := pattern[i]; m == questionMark || m == plus || m == asterisk {
					modifier = byte(m)
					i++
				}
			}
			tokens = append(tokens, &token{typ: param, name: name, modifier: modifier})
			continue
		}

		hasEscape := false
		start := i
		for i < length {
			c := pattern[i]
			if c == backslash && i+1 < length {
				hasEscape = true
				i += 2
				continue
			}
			if c == openBracket {
				inBrackets = true
				i++
				continue
			}
			if c == closeBracket {
				inBrackets = false
				i++
				continue
			}
			if c == asterisk && !inBrackets {
				break
			}
			if c == colon && !inBrackets && i+1 < length && isIdentStart(pattern[i+1]) {
				break
			}
			i++
		}
		if hasEscape {
			var value js.String
			for j := start; j < i; j++ {
				if pattern[j] == backslash && j+1 < i {
					j++
				}
				value = append(value, pattern[j])
			}
			tokens = append(tokens, &token{typ: literal, value: value})
		} else {
			tokens = append(tokens, &token{typ: literal, value: pattern.Slice(start, i)})
		}
	}

	var lastLiteral, lastLiteralWithoutSlash js.String
	for j := len(tokens) - 1; j >= 0; j-- {
		t := tokens[j]
		if t.typ == literal {
			lastLiteral = t.value
			if hasOptionalTrailingSlash(tokens, j) {
				lastLiteralWithoutSlash = t.value.Slice(0, len(t.value)-1)
			} else {
				lastLiteralWithoutSlash = nil
			}
		} else {
			t.nextLiteral = lastLiteral
			t.nextLiteralWithoutSlash = lastLiteralWithoutSlash
		}
	}
	return tokens
}

func hasOptionalTrailingSlash(tokens []*token, i int) bool {
	t := tokens[i]
	if t.typ != literal || len(t.value) == 0 || t.value[len(t.value)-1] != slash || i+1 >= len(tokens) {
		return false
	}
	next := tokens[i+1]
	return next.typ == param && (next.modifier == '?' || next.modifier == '*')
}

func findEncodedLiteralEnd(input js.String, position int, lit js.String) int {
	maxLength := min(len(input)-position, len(lit)*3)
	for length := len(lit); length <= maxLength; length++ {
		segment := input.Slice(position, position+length)
		decoded := decode(segment)
		if decoded.Equal(lit) {
			return length
		}
		if len(decoded) > len(lit) && !decoded.Equal(segment) {
			return -1
		}
	}
	return -1
}

func decode(value js.String) js.String {
	if value.IndexOfUnit('%', 0) == -1 {
		return value
	}
	d, err := js.DecodeURIComponent(value)
	if err != nil {
		return value
	}
	return d
}

// matcher is the backtracking matcher's state (module-level in the original).
type matcher struct {
	input          js.String
	tokens         []*token
	tolerateSlash  bool
	params         Params
	remainingSteps int
	failed         map[int]bool
	boundTokens    []*token
	boundStarts    []int
	boundEnds      []int
}

func addParam(params Params, name, captured string) {
	switch existing := params[name].(type) {
	case nil:
		params[name] = captured
	case []string:
		params[name] = append(existing, captured)
	case string:
		params[name] = []string{existing, captured}
	}
}

func (m *matcher) finalizeMatch() bool {
	params := Params{}
	wildcardIndex := 0
	for i, t := range m.boundTokens {
		start, end := m.boundStarts[i], m.boundEnds[i]
		if t.typ == wildcard {
			if start != end {
				params[fmt.Sprint(wildcardIndex)] = decode(m.input.Slice(start, end)).String()
			}
			wildcardIndex++
			continue
		}
		if t.typ != param || start == end {
			continue
		}
		addParam(params, t.name, decode(m.input.Slice(start, end)).String())
	}
	m.params = params
	return true
}

func (m *matcher) bindAndContinue(t *token, tokenIndex, start, end int) bool {
	m.boundTokens = append(m.boundTokens, t)
	m.boundStarts = append(m.boundStarts, start)
	m.boundEnds = append(m.boundEnds, end)
	if m.matchFrom(tokenIndex+1, end) {
		return true
	}
	n := len(m.boundTokens) - 1
	m.boundTokens, m.boundStarts, m.boundEnds = m.boundTokens[:n], m.boundStarts[:n], m.boundEnds[:n]
	return false
}

func (m *matcher) matchLiteral(t *token, tokenIndex, position int) bool {
	value := t.value
	if m.input.StartsWith(value, position) {
		if m.matchFrom(tokenIndex+1, position+len(value)) {
			return true
		}
	} else if m.input.IndexOfUnit('%', position) != -1 {
		if n := findEncodedLiteralEnd(m.input, position, value); n != -1 && m.matchFrom(tokenIndex+1, position+n) {
			return true
		}
	}
	if hasOptionalTrailingSlash(m.tokens, tokenIndex) {
		trimmed := value.Slice(0, len(value)-1)
		if m.input.StartsWith(trimmed, position) && m.matchFrom(tokenIndex+2, position+len(trimmed)) {
			return true
		}
	}
	return false
}

func (m *matcher) matchUntilLiteral(t *token, tokenIndex, position, boundary int, lit js.String, allowEmpty bool) bool {
	searchFrom := position
	for searchFrom <= boundary {
		occ := m.input.IndexOf(lit, searchFrom)
		if occ == -1 || occ > boundary {
			break
		}
		if (allowEmpty || occ != position) && m.bindAndContinue(t, tokenIndex, position, occ) {
			return true
		}
		searchFrom = occ + 1
	}
	return false
}

func scope(t *token, input js.String, position int) (segmentScoped, allowEmpty bool, boundary int) {
	segmentScoped = t.typ == param && t.modifier != '+' && t.modifier != '*'
	allowEmpty = t.typ == wildcard || t.modifier == '?' || t.modifier == '*'
	boundary = len(input)
	if segmentScoped {
		if i := input.IndexOfUnit(slash, position); i != -1 {
			boundary = i
		}
	}
	return
}

func (m *matcher) matchParamOrWildcard(t *token, tokenIndex, position int) bool {
	segmentScoped, allowEmpty, boundary := scope(t, m.input, position)
	if t.nextLiteral == nil {
		if tokenIndex == len(m.tokens)-1 {
			if !allowEmpty && position == boundary {
				return false
			}
			if t.typ == param && !segmentScoped && m.tolerateSlash && boundary > position &&
				m.input[boundary-1] == slash && (allowEmpty || boundary-1 > position) &&
				m.bindAndContinue(t, tokenIndex, position, boundary-1) {
				return true
			}
			return m.bindAndContinue(t, tokenIndex, position, boundary)
		}
		for end := position; end <= boundary; end++ {
			if !allowEmpty && end == position {
				continue
			}
			if m.bindAndContinue(t, tokenIndex, position, end) {
				return true
			}
		}
		return false
	}
	if m.matchUntilLiteral(t, tokenIndex, position, boundary, t.nextLiteral, allowEmpty) {
		return true
	}
	if t.nextLiteralWithoutSlash != nil &&
		m.matchUntilLiteral(t, tokenIndex, position, boundary, t.nextLiteralWithoutSlash, allowEmpty) {
		return true
	}
	return allowEmpty && m.bindAndContinue(t, tokenIndex, position, position)
}

func (m *matcher) matchFrom(tokenIndex, position int) bool {
	if m.remainingSteps == 0 {
		return false
	}
	m.remainingSteps--
	if tokenIndex == len(m.tokens) {
		unconsumed := len(m.input) - position
		if unconsumed == 0 || (m.tolerateSlash && unconsumed == 1 && m.input[position] == slash) {
			return m.finalizeMatch()
		}
		return false
	}
	key := tokenIndex*(len(m.input)+1) + position
	if m.failed != nil && m.failed[key] {
		return false
	}
	t := m.tokens[tokenIndex]
	var matched bool
	if t.typ == literal {
		matched = m.matchLiteral(t, tokenIndex, position)
	} else {
		matched = m.matchParamOrWildcard(t, tokenIndex, position)
	}
	if !matched {
		if m.failed == nil {
			m.failed = map[int]bool{}
		}
		m.failed[key] = true
	}
	return matched
}

// matchTokensLinear binds every token to the first candidate the backtracking matcher
// would try. ok is false when backtracking is needed to decide.
func matchTokensLinear(input js.String, tokens []*token, tolerateSlash bool) (res Result, ok bool) {
	position, wildcardIndex := 0, 0
	hasAlternatives := false
	params := Params{}
	fail := func() (Result, bool) {
		if hasAlternatives {
			return Result{}, false
		}
		return noMatch(), true
	}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		if t.typ == literal {
			value := t.value
			trimAlt := hasOptionalTrailingSlash(tokens, i)
			if input.StartsWith(value, position) {
				if trimAlt {
					hasAlternatives = true
				}
				position += len(value)
				continue
			}
			if input.IndexOfUnit('%', position) != -1 {
				if n := findEncodedLiteralEnd(input, position, value); n != -1 {
					if trimAlt {
						hasAlternatives = true
					}
					position += n
					continue
				}
			}
			if trimAlt {
				trimmed := value.Slice(0, len(value)-1)
				if input.StartsWith(trimmed, position) {
					position += len(trimmed)
					i++
					continue
				}
			}
			return fail()
		}

		segmentScoped, allowEmpty, boundary := scope(t, input, position)
		var end int
		if t.nextLiteral == nil {
			if i == len(tokens)-1 {
				if !allowEmpty && position == boundary {
					return fail()
				}
				end = boundary
				if t.typ == param && !segmentScoped && tolerateSlash && boundary > position &&
					input[boundary-1] == slash && (allowEmpty || boundary-1 > position) {
					end = boundary - 1
					hasAlternatives = true
				}
			} else {
				end = position
				if !allowEmpty {
					end = position + 1
				}
				if end > boundary {
					return fail()
				}
				if end < boundary {
					hasAlternatives = true
				}
			}
		} else {
			occ := input.IndexOf(t.nextLiteral, position)
			if !allowEmpty && occ == position {
				occ = input.IndexOf(t.nextLiteral, position+1)
			}
			if occ == -1 || occ > boundary {
				if t.nextLiteralWithoutSlash != nil {
					return Result{}, false
				}
				if !allowEmpty {
					return fail()
				}
				end = position
			} else {
				end = occ
				hasAlternatives = true
			}
		}

		if t.typ == wildcard {
			if position != end {
				params[fmt.Sprint(wildcardIndex)] = decode(input.Slice(position, end)).String()
			}
			wildcardIndex++
		} else if position != end {
			addParam(params, t.name, decode(input.Slice(position, end)).String())
		}
		position = end
	}
	unconsumed := len(input) - position
	if unconsumed != 0 && !(tolerateSlash && unconsumed == 1 && input[position] == slash) {
		return fail()
	}
	return Result{Matches: true, Params: params}, true
}

func matchTokens(input js.String, tokens []*token, tolerateSlash bool) Result {
	if r, ok := matchTokensLinear(input, tokens, tolerateSlash); ok {
		return r
	}
	m := &matcher{input: input, tokens: tokens, tolerateSlash: tolerateSlash, remainingSteps: maxMatchSteps}
	m.matchFrom(0, 0)
	if m.params == nil {
		return noMatch()
	}
	return Result{Matches: true, Params: m.params}
}

func removeQueryAndFragment(input js.String) js.String {
	if i := input.IndexOfUnit('#', 0); i != -1 {
		input = input.Slice(0, i)
	}
	if i := input.IndexOfUnit('?', 0); i != -1 {
		return input.Slice(0, i)
	}
	return input
}

func removeTrailingSlash(input js.String) js.String {
	if len(input) > 1 && input[len(input)-1] == slash {
		return input.Slice(0, len(input)-1)
	}
	return input
}

// Match matches input (a URL string) against pattern. It returns an error for input longer
// than MaxInputLength code units, where the original throws.
func Match(pattern, input string) (Result, error) {
	raw := js.S(input)
	if len(raw) > MaxInputLength {
		return Result{}, fmt.Errorf(errInputTooLongFmt, MaxInputLength, len(raw))
	}
	in := lowercaseSchemeAndHost(removeQueryAndFragment(raw))
	p := parsePatternOrGetFromCache(pattern)
	if p.isLiteralOnly {
		if in.Equal(p.normalizedPattern) || decode(in).Equal(p.normalizedPattern) {
			return Result{Matches: true, Params: Params{}}, nil
		}
		if !p.hasTrailingSlash {
			stripped := removeTrailingSlash(in)
			if stripped.Equal(p.normalizedPattern) || decode(stripped).Equal(p.normalizedPattern) {
				return Result{Matches: true, Params: Params{}}, nil
			}
		}
		return noMatch(), nil
	}
	return matchTokens(in, p.tokens, !p.hasTrailingSlash), nil
}

// String renders a result for error messages.
func (r Result) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "{matches: %v, params: %v}", r.Matches, map[string]any(r.Params))
	return b.String()
}
