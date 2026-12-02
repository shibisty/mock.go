// Package graphql parses GraphQL documents the way graphql-js 17 does: the same grammar,
// the same tokens and the same syntax error messages. It keeps only what MSW reads from a
// document: its definitions, with the operation type and name of operation definitions.
package graphql

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"mock/internal/js"
)

// Token kinds, spelled as graphql-js's TokenKind values.
const (
	tokSOF         = "<SOF>"
	tokEOF         = "<EOF>"
	tokBang        = "!"
	tokDollar      = "$"
	tokAmp         = "&"
	tokParenL      = "("
	tokParenR      = ")"
	tokDot         = "."
	tokSpread      = "..."
	tokColon       = ":"
	tokEquals      = "="
	tokAt          = "@"
	tokBracketL    = "["
	tokBracketR    = "]"
	tokBraceL      = "{"
	tokPipe        = "|"
	tokBraceR      = "}"
	tokName        = "Name"
	tokInt         = "Int"
	tokFloat       = "Float"
	tokString      = "String"
	tokBlockString = "BlockString"
	tokComment     = "Comment"
)

func isPunctuator(kind string) bool {
	switch kind {
	case tokBang, tokDollar, tokAmp, tokParenL, tokParenR, tokDot, tokSpread, tokColon, tokEquals,
		tokAt, tokBracketL, tokBracketR, tokBraceL, tokPipe, tokBraceR:
		return true
	}
	return false
}

type token struct {
	kind       string
	start, end int
	value      string
	hasValue   bool
	next       *token
}

// SyntaxError is graphql-js's GraphQLError for a syntax error. Message is error.message.
type SyntaxError struct {
	Message  string
	Position int // UTF-16 offset in the source
}

func (e *SyntaxError) Error() string { return e.Message }

type lexer struct {
	body      js.String
	lastToken *token
	token     *token
}

func syntaxError(position int, description string) *SyntaxError {
	return &SyntaxError{Message: "Syntax Error: " + description, Position: position}
}

func (l *lexer) at(i int) int {
	if i < 0 || i >= len(l.body) {
		return -1 // NaN: matches no character class
	}
	return int(l.body[i])
}

func (l *lexer) slice(from, to int) string {
	if to > len(l.body) {
		to = len(l.body)
	}
	if from > to {
		return ""
	}
	return l.body[from:to].String()
}

func (l *lexer) advance() (*token, error) {
	l.lastToken = l.token
	t, err := l.lookahead()
	if err != nil {
		return nil, err
	}
	l.token = t
	return t, nil
}

func (l *lexer) lookahead() (*token, error) {
	t := l.token
	if t.kind != tokEOF {
		for {
			if t.next != nil {
				t = t.next
			} else {
				n, err := l.readNextToken(t.end)
				if err != nil {
					return nil, err
				}
				t.next = n
				t = n
			}
			if t.kind != tokComment {
				break
			}
		}
	}
	return t, nil
}

func isUnicodeScalar(code int) bool {
	return code >= 0 && code <= 0xd7ff || code >= 0xe000 && code <= 0x10ffff
}

func isLeading(code int) bool  { return code >= 0xd800 && code <= 0xdbff }
func isTrailing(code int) bool { return code >= 0xdc00 && code <= 0xdfff }

func (l *lexer) isSupplementary(pos int) bool {
	return isLeading(l.at(pos)) && isTrailing(l.at(pos+1))
}

func isDigit(c int) bool     { return c >= '0' && c <= '9' }
func isLetter(c int) bool    { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isNameStart(c int) bool { return isLetter(c) || c == '_' }
func isNameCont(c int) bool  { return isLetter(c) || isDigit(c) || c == '_' }

// printCodePointAt is graphql-js's printCodePointAt.
func (l *lexer) printCodePointAt(pos int) string {
	if pos >= len(l.body) {
		return tokEOF
	}
	code := l.at(pos)
	if isLeading(code) && isTrailing(l.at(pos+1)) {
		code = int(utf16.DecodeRune(rune(code), rune(l.at(pos+1))))
	}
	if code >= 0x20 && code <= 0x7e {
		if code == '"' {
			return `'"'`
		}
		return `"` + string(rune(code)) + `"`
	}
	return fmt.Sprintf("U+%04X", code)
}

func tok(kind string, start, end int) *token { return &token{kind: kind, start: start, end: end} }

func tokV(kind string, start, end int, value string) *token {
	return &token{kind: kind, start: start, end: end, value: value, hasValue: true}
}

func (l *lexer) readNextToken(start int) (*token, error) {
	n := len(l.body)
	pos := start
	for pos < n {
		code := l.at(pos)
		switch code {
		case 0xfeff, '\t', ' ', ',', '\n':
			pos++
			continue
		case '\r':
			if l.at(pos+1) == '\n' {
				pos += 2
			} else {
				pos++
			}
			continue
		case '#':
			return l.readComment(pos), nil
		case '!':
			return tok(tokBang, pos, pos+1), nil
		case '$':
			return tok(tokDollar, pos, pos+1), nil
		case '&':
			return tok(tokAmp, pos, pos+1), nil
		case '(':
			return tok(tokParenL, pos, pos+1), nil
		case ')':
			return tok(tokParenR, pos, pos+1), nil
		case '.':
			next := l.at(pos + 1)
			if next == '.' && l.at(pos+2) == '.' {
				return tok(tokSpread, pos, pos+3), nil
			}
			if next == '.' {
				return nil, syntaxError(pos, `Unexpected "..", did you mean "..."?`)
			} else if isDigit(next) {
				end, err := l.readDigits(pos+1, next)
				if err != nil {
					return nil, err
				}
				return nil, syntaxError(pos, `Invalid number, expected digit before ".", did you mean "0.`+l.slice(pos+1, end)+`"?`)
			}
		case ':':
			return tok(tokColon, pos, pos+1), nil
		case '=':
			return tok(tokEquals, pos, pos+1), nil
		case '@':
			return tok(tokAt, pos, pos+1), nil
		case '[':
			return tok(tokBracketL, pos, pos+1), nil
		case ']':
			return tok(tokBracketR, pos, pos+1), nil
		case '{':
			return tok(tokBraceL, pos, pos+1), nil
		case '|':
			return tok(tokPipe, pos, pos+1), nil
		case '}':
			return tok(tokBraceR, pos, pos+1), nil
		case '"':
			if l.at(pos+1) == '"' && l.at(pos+2) == '"' {
				return l.readBlockString(pos)
			}
			return l.readString(pos)
		}
		if isDigit(code) || code == '-' {
			return l.readNumber(pos, code)
		}
		if isNameStart(code) {
			return l.readName(pos), nil
		}
		switch {
		case code == '\'':
			return nil, syntaxError(pos, `Unexpected single quote character ('), did you mean to use a double quote (")?`)
		case isUnicodeScalar(code) || l.isSupplementary(pos):
			return nil, syntaxError(pos, "Unexpected character: "+l.printCodePointAt(pos)+".")
		}
		return nil, syntaxError(pos, "Invalid character: "+l.printCodePointAt(pos)+".")
	}
	return tok(tokEOF, n, n), nil
}

func (l *lexer) readComment(start int) *token {
	pos := start + 1
	for pos < len(l.body) {
		code := l.at(pos)
		if code == '\n' || code == '\r' {
			break
		}
		if isUnicodeScalar(code) {
			pos++
		} else if l.isSupplementary(pos) {
			pos += 2
		} else {
			break
		}
	}
	return tokV(tokComment, start, pos, l.slice(start+1, pos))
}

func (l *lexer) readNumber(start, code int) (*token, error) {
	pos := start
	isFloat := false
	var err error
	if code == '-' {
		pos++
		code = l.at(pos)
	}
	if code == '0' {
		pos++
		code = l.at(pos)
		if isDigit(code) {
			return nil, syntaxError(pos, "Invalid number, unexpected digit after 0: "+l.printCodePointAt(pos)+".")
		}
	} else {
		if pos, err = l.readDigits(pos, code); err != nil {
			return nil, err
		}
		code = l.at(pos)
	}
	if code == '.' {
		isFloat = true
		pos++
		if pos, err = l.readDigits(pos, l.at(pos)); err != nil {
			return nil, err
		}
		code = l.at(pos)
	}
	if code == 'E' || code == 'e' {
		isFloat = true
		pos++
		code = l.at(pos)
		if code == '+' || code == '-' {
			pos++
			code = l.at(pos)
		}
		if pos, err = l.readDigits(pos, code); err != nil {
			return nil, err
		}
		code = l.at(pos)
	}
	if code == '.' || isNameStart(code) {
		return nil, syntaxError(pos, "Invalid number, expected digit but got: "+l.printCodePointAt(pos)+".")
	}
	kind := tokInt
	if isFloat {
		kind = tokFloat
	}
	return tokV(kind, start, pos, l.slice(start, pos)), nil
}

func (l *lexer) readDigits(start, first int) (int, error) {
	if !isDigit(first) {
		return 0, syntaxError(start, "Invalid number, expected digit but got: "+l.printCodePointAt(start)+".")
	}
	pos := start + 1
	for isDigit(l.at(pos)) {
		pos++
	}
	return pos, nil
}

func (l *lexer) readString(start int) (*token, error) {
	pos := start + 1
	chunk := pos
	var value strings.Builder
	for pos < len(l.body) {
		code := l.at(pos)
		if code == '"' {
			value.WriteString(l.slice(chunk, pos))
			return tokV(tokString, start, pos+1, value.String()), nil
		}
		if code == '\\' {
			value.WriteString(l.slice(chunk, pos))
			var s string
			var size int
			var err error
			if l.at(pos+1) == 'u' {
				if l.at(pos+2) == '{' {
					s, size, err = l.escapedUnicodeVariable(pos)
				} else {
					s, size, err = l.escapedUnicodeFixed(pos)
				}
			} else {
				s, size, err = l.escapedCharacter(pos)
			}
			if err != nil {
				return nil, err
			}
			value.WriteString(s)
			pos += size
			chunk = pos
			continue
		}
		if code == '\n' || code == '\r' {
			break
		}
		if isUnicodeScalar(code) {
			pos++
		} else if l.isSupplementary(pos) {
			pos += 2
		} else {
			return nil, syntaxError(pos, "Invalid character within String: "+l.printCodePointAt(pos)+".")
		}
	}
	return nil, syntaxError(pos, "Unterminated string.")
}

func hexDigit(code int) int {
	switch {
	case code >= '0' && code <= '9':
		return code - '0'
	case code >= 'A' && code <= 'F':
		return code - 'A' + 10
	case code >= 'a' && code <= 'f':
		return code - 'a' + 10
	}
	return -1
}

func (l *lexer) escapedUnicodeVariable(pos int) (string, int, error) {
	point := int32(0)
	size := 3
	for size < 12 {
		code := l.at(pos + size)
		size++
		if code == '}' {
			if size < 5 || !isUnicodeScalar(int(point)) {
				break
			}
			return string(rune(point)), size, nil
		}
		point = point<<4 | int32(hexDigit(code))
		if point < 0 {
			break
		}
	}
	return "", 0, syntaxError(pos, `Invalid Unicode escape sequence: "`+l.slice(pos, pos+size)+`".`)
}

func (l *lexer) hex16(pos int) int {
	return hexDigit(l.at(pos))<<12 | hexDigit(l.at(pos+1))<<8 | hexDigit(l.at(pos+2))<<4 | hexDigit(l.at(pos+3))
}

func (l *lexer) escapedUnicodeFixed(pos int) (string, int, error) {
	code := l.hex16(pos + 2)
	if isUnicodeScalar(code) {
		return string(rune(code)), 6, nil
	}
	if isLeading(code) && l.at(pos+6) == '\\' && l.at(pos+7) == 'u' {
		trailing := l.hex16(pos + 8)
		if isTrailing(trailing) {
			return string(utf16.DecodeRune(rune(code), rune(trailing))), 12, nil
		}
	}
	return "", 0, syntaxError(pos, `Invalid Unicode escape sequence: "`+l.slice(pos, pos+6)+`".`)
}

func (l *lexer) escapedCharacter(pos int) (string, int, error) {
	switch l.at(pos + 1) {
	case '"':
		return `"`, 2, nil
	case '\\':
		return `\`, 2, nil
	case '/':
		return "/", 2, nil
	case 'b':
		return "\b", 2, nil
	case 'f':
		return "\f", 2, nil
	case 'n':
		return "\n", 2, nil
	case 'r':
		return "\r", 2, nil
	case 't':
		return "\t", 2, nil
	}
	return "", 0, syntaxError(pos, `Invalid character escape sequence: "`+l.slice(pos, pos+2)+`".`)
}

func (l *lexer) readBlockString(start int) (*token, error) {
	pos := start + 3
	chunk := pos
	current := ""
	var lines []string
	for pos < len(l.body) {
		code := l.at(pos)
		if code == '"' && l.at(pos+1) == '"' && l.at(pos+2) == '"' {
			current += l.slice(chunk, pos)
			lines = append(lines, current)
			return tokV(tokBlockString, start, pos+3, strings.Join(dedentBlockStringLines(lines), "\n")), nil
		}
		if code == '\\' && l.at(pos+1) == '"' && l.at(pos+2) == '"' && l.at(pos+3) == '"' {
			current += l.slice(chunk, pos)
			chunk = pos + 1
			pos += 4
			continue
		}
		if code == '\n' || code == '\r' {
			current += l.slice(chunk, pos)
			lines = append(lines, current)
			if code == '\r' && l.at(pos+1) == '\n' {
				pos += 2
			} else {
				pos++
			}
			current = ""
			chunk = pos
			continue
		}
		if isUnicodeScalar(code) {
			pos++
		} else if l.isSupplementary(pos) {
			pos += 2
		} else {
			return nil, syntaxError(pos, "Invalid character within String: "+l.printCodePointAt(pos)+".")
		}
	}
	return nil, syntaxError(pos, "Unterminated string.")
}

func dedentBlockStringLines(lines []string) []string {
	common := int(^uint(0) >> 1)
	first, last := -1, -1
	for i, line := range lines {
		u := js.S(line)
		indent := 0
		for indent < len(u) && (u[indent] == ' ' || u[indent] == '\t') {
			indent++
		}
		if indent == len(u) {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
		if i != 0 && indent < common {
			common = indent
		}
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		u := js.S(line)
		if i == 0 || common >= len(u) {
			if i != 0 {
				out[i] = ""
			} else {
				out[i] = line
			}
			continue
		}
		out[i] = u[common:].String()
	}
	if first < 0 {
		first = 0
	}
	return out[first : last+1]
}

func (l *lexer) readName(start int) *token {
	pos := start + 1
	for pos < len(l.body) && isNameCont(l.at(pos)) {
		pos++
	}
	return tokV(tokName, start, pos, l.slice(start, pos))
}
