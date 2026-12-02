package graphql

import "mock/internal/js"

// Port of graphql-js 17's Parser (language/parser.js). The parser walks the whole grammar so
// that it accepts and rejects the same documents with the same messages, but it keeps only
// the kind of each definition and, for operations, their type and name.

// Definition is a top-level definition of a document.
type Definition struct {
	// Kind is the graphql-js Kind, e.g. "OperationDefinition", "FragmentDefinition".
	Kind string
	// Operation is "query", "mutation" or "subscription" for an OperationDefinition.
	Operation string
	// Name is the definition's name; "" for an anonymous operation.
	Name string
}

// Document is a parsed GraphQL document.
type Document struct {
	Definitions []Definition
}

// Parse parses a GraphQL document like graphql-js's parse(). The error is a *SyntaxError.
func Parse(source string) (*Document, error) { return parseUnits(js.S(source)) }

func parseUnits(source js.String) (doc *Document, err error) {
	p := &parser{lexer: &lexer{body: source}}
	p.lexer.token = &token{kind: tokSOF}
	p.lexer.lastToken = p.lexer.token
	defer func() {
		if r := recover(); r != nil {
			se, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			doc, err = nil, se
		}
	}()
	return p.parseDocument(), nil
}

type parser struct {
	lexer *lexer
}

// fail aborts parsing with a syntax error; Parse recovers it.
func fail(err error) {
	panic(err)
}

func (p *parser) tok() *token { return p.lexer.token }

func (p *parser) advanceLexer() {
	if _, err := p.lexer.advance(); err != nil {
		fail(err)
	}
}

func (p *parser) lookahead() *token {
	t, err := p.lexer.lookahead()
	if err != nil {
		fail(err)
	}
	return t
}

func (p *parser) peek(kind string) bool { return p.tok().kind == kind }

func tokenDesc(t *token) string {
	s := kindDesc(t.kind)
	if t.hasValue {
		s += ` "` + t.value + `"`
	}
	return s
}

func kindDesc(kind string) string {
	if isPunctuator(kind) {
		return `"` + kind + `"`
	}
	return kind
}

func (p *parser) expectToken(kind string) *token {
	t := p.tok()
	if t.kind == kind {
		p.advanceLexer()
		return t
	}
	fail(syntaxError(t.start, "Expected "+kindDesc(kind)+", found "+tokenDesc(t)+"."))
	return nil
}

func (p *parser) expectOptionalToken(kind string) bool {
	if p.tok().kind == kind {
		p.advanceLexer()
		return true
	}
	return false
}

func (p *parser) expectKeyword(value string) {
	t := p.tok()
	if t.kind == tokName && t.value == value {
		p.advanceLexer()
		return
	}
	fail(syntaxError(t.start, `Expected "`+value+`", found `+tokenDesc(t)+"."))
}

func (p *parser) expectOptionalKeyword(value string) bool {
	t := p.tok()
	if t.kind == tokName && t.value == value {
		p.advanceLexer()
		return true
	}
	return false
}

func (p *parser) unexpected(at *token) *SyntaxError {
	if at == nil {
		at = p.tok()
	}
	return syntaxError(at.start, "Unexpected "+tokenDesc(at)+".")
}

// any, optionalMany, many and delimitedMany return whether anything was parsed (graphql-js
// returns the nodes, or undefined for an absent optional list).
func (p *parser) any(open string, fn func(), close string) {
	p.expectToken(open)
	for !p.expectOptionalToken(close) {
		fn()
	}
}

func (p *parser) optionalMany(open string, fn func(), close string) bool {
	if p.expectOptionalToken(open) {
		for {
			fn()
			if p.expectOptionalToken(close) {
				break
			}
		}
		return true
	}
	return false
}

func (p *parser) many(open string, fn func(), close string) {
	p.expectToken(open)
	for {
		fn()
		if p.expectOptionalToken(close) {
			break
		}
	}
}

func (p *parser) delimitedMany(delimiter string, fn func()) {
	p.expectOptionalToken(delimiter)
	for {
		fn()
		if !p.expectOptionalToken(delimiter) {
			break
		}
	}
}

func (p *parser) parseName() string { return p.expectToken(tokName).value }

func (p *parser) parseDocument() *Document {
	doc := &Document{}
	p.many(tokSOF, func() { doc.Definitions = append(doc.Definitions, p.parseDefinition()) }, tokEOF)
	return doc
}

func (p *parser) parseDefinition() Definition {
	if p.peek(tokBraceL) {
		return p.parseOperationDefinition()
	}
	hasDescription := p.peekDescription()
	keyword := p.tok()
	if hasDescription {
		keyword = p.lookahead()
	}
	if hasDescription && keyword.kind == tokBraceL {
		fail(syntaxError(p.tok().start, "Unexpected description, descriptions are not supported on shorthand queries."))
	}
	if keyword.kind == tokName {
		switch keyword.value {
		case "schema":
			return p.parseSchemaDefinition()
		case "scalar":
			return p.parseNamedDefinition("ScalarTypeDefinition", "scalar", false, false, nil)
		case "type":
			return p.parseNamedDefinition("ObjectTypeDefinition", "type", true, false, p.parseFieldsDefinition)
		case "interface":
			return p.parseNamedDefinition("InterfaceTypeDefinition", "interface", true, false, p.parseFieldsDefinition)
		case "union":
			return p.parseNamedDefinition("UnionTypeDefinition", "union", false, false, p.parseUnionMemberTypes)
		case "enum":
			return p.parseNamedDefinition("EnumTypeDefinition", "enum", false, false, p.parseEnumValuesDefinition)
		case "input":
			return p.parseNamedDefinition("InputObjectTypeDefinition", "input", false, false, p.parseInputFieldsDefinition)
		case "directive":
			return p.parseDirectiveDefinition()
		case "query", "mutation", "subscription":
			return p.parseOperationDefinition()
		case "fragment":
			return p.parseFragmentDefinition()
		}
		if hasDescription {
			fail(syntaxError(p.tok().start, "Unexpected description, only GraphQL definitions support descriptions."))
		}
		if keyword.value == "extend" {
			return p.parseTypeSystemExtension()
		}
	}
	fail(p.unexpected(keyword))
	return Definition{}
}

func (p *parser) parseOperationDefinition() Definition {
	if p.peek(tokBraceL) {
		p.parseSelectionSet()
		return Definition{Kind: "OperationDefinition", Operation: "query"}
	}
	p.parseDescription()
	def := Definition{Kind: "OperationDefinition", Operation: p.parseOperationType()}
	if p.peek(tokName) {
		def.Name = p.parseName()
	}
	p.parseVariableDefinitions()
	p.parseDirectives(false)
	p.parseSelectionSet()
	return def
}

func (p *parser) parseOperationType() string {
	t := p.expectToken(tokName)
	switch t.value {
	case "query", "mutation", "subscription":
		return t.value
	}
	fail(p.unexpected(t))
	return ""
}

func (p *parser) parseVariableDefinitions() {
	p.optionalMany(tokParenL, p.parseVariableDefinition, tokParenR)
}

func (p *parser) parseVariableDefinition() {
	p.parseDescription()
	p.parseVariable()
	p.expectToken(tokColon)
	p.parseTypeReference()
	if p.expectOptionalToken(tokEquals) {
		p.parseValueLiteral(true)
	}
	p.parseDirectives(true)
}

func (p *parser) parseVariable() {
	p.expectToken(tokDollar)
	p.parseName()
}

func (p *parser) parseSelectionSet() {
	p.many(tokBraceL, p.parseSelection, tokBraceR)
}

func (p *parser) parseSelection() {
	if p.peek(tokSpread) {
		p.parseFragment()
	} else {
		p.parseField()
	}
}

func (p *parser) parseField() {
	p.parseName()
	if p.expectOptionalToken(tokColon) {
		p.parseName()
	}
	p.parseArguments(false)
	p.parseDirectives(false)
	if p.peek(tokBraceL) {
		p.parseSelectionSet()
	}
}

func (p *parser) parseArguments(isConst bool) bool {
	return p.optionalMany(tokParenL, func() { p.parseArgument(isConst) }, tokParenR)
}

func (p *parser) parseArgument(isConst bool) {
	p.parseName()
	p.expectToken(tokColon)
	p.parseValueLiteral(isConst)
}

func (p *parser) parseFragment() {
	p.expectToken(tokSpread)
	hasTypeCondition := p.expectOptionalKeyword("on")
	if !hasTypeCondition && p.peek(tokName) {
		p.parseFragmentName()
		p.parseDirectives(false)
		return
	}
	if hasTypeCondition {
		p.parseNamedType()
	}
	p.parseDirectives(false)
	p.parseSelectionSet()
}

func (p *parser) parseFragmentDefinition() Definition {
	p.parseDescription()
	p.expectKeyword("fragment")
	def := Definition{Kind: "FragmentDefinition", Name: p.parseFragmentName()}
	p.expectKeyword("on")
	p.parseNamedType()
	p.parseDirectives(false)
	p.parseSelectionSet()
	return def
}

func (p *parser) parseFragmentName() string {
	if p.tok().value == "on" {
		fail(p.unexpected(nil))
	}
	return p.parseName()
}

func (p *parser) parseValueLiteral(isConst bool) {
	t := p.tok()
	switch t.kind {
	case tokBracketL:
		p.any(tokBracketL, func() { p.parseValueLiteral(isConst) }, tokBracketR)
	case tokBraceL:
		p.any(tokBraceL, func() {
			p.parseName()
			p.expectToken(tokColon)
			p.parseValueLiteral(isConst)
		}, tokBraceR)
	case tokInt, tokFloat, tokName, tokString, tokBlockString:
		p.advanceLexer()
	case tokDollar:
		if isConst {
			p.expectToken(tokDollar)
			if p.tok().kind == tokName {
				fail(syntaxError(t.start, `Unexpected variable "$`+p.tok().value+`" in constant value.`))
			}
			fail(p.unexpected(t))
		}
		p.parseVariable()
	default:
		fail(p.unexpected(nil))
	}
}

func (p *parser) parseDirectives(isConst bool) bool {
	found := false
	for p.peek(tokAt) {
		p.expectToken(tokAt)
		p.parseName()
		p.parseArguments(isConst)
		found = true
	}
	return found
}

func (p *parser) parseTypeReference() {
	if p.expectOptionalToken(tokBracketL) {
		p.parseTypeReference()
		p.expectToken(tokBracketR)
	} else {
		p.parseNamedType()
	}
	p.expectOptionalToken(tokBang)
}

func (p *parser) parseNamedType() { p.parseName() }

func (p *parser) peekDescription() bool { return p.peek(tokString) || p.peek(tokBlockString) }

func (p *parser) parseDescription() {
	if p.peekDescription() {
		p.advanceLexer()
	}
}

func (p *parser) parseSchemaDefinition() Definition {
	p.parseDescription()
	p.expectKeyword("schema")
	p.parseDirectives(true)
	p.many(tokBraceL, p.parseOperationTypeDefinition, tokBraceR)
	return Definition{Kind: "SchemaDefinition"}
}

func (p *parser) parseOperationTypeDefinition() {
	p.parseOperationType()
	p.expectToken(tokColon)
	p.parseNamedType()
}

// parseNamedDefinition parses the type definitions that share the shape
// description? keyword Name implements? directives body.
func (p *parser) parseNamedDefinition(kind, keyword string, interfaces, _ bool, body func() bool) Definition {
	p.parseDescription()
	p.expectKeyword(keyword)
	def := Definition{Kind: kind, Name: p.parseName()}
	if interfaces {
		p.parseImplementsInterfaces()
	}
	p.parseDirectives(true)
	if body != nil {
		body()
	}
	return def
}

func (p *parser) parseImplementsInterfaces() bool {
	if p.expectOptionalKeyword("implements") {
		p.delimitedMany(tokAmp, p.parseNamedType)
		return true
	}
	return false
}

func (p *parser) parseFieldsDefinition() bool {
	return p.optionalMany(tokBraceL, p.parseFieldDefinition, tokBraceR)
}

func (p *parser) parseFieldDefinition() {
	p.parseDescription()
	p.parseName()
	p.parseArgumentDefs()
	p.expectToken(tokColon)
	p.parseTypeReference()
	p.parseDirectives(true)
}

func (p *parser) parseArgumentDefs() {
	p.optionalMany(tokParenL, p.parseInputValueDef, tokParenR)
}

func (p *parser) parseInputValueDef() {
	p.parseDescription()
	p.parseName()
	p.expectToken(tokColon)
	p.parseTypeReference()
	if p.expectOptionalToken(tokEquals) {
		p.parseValueLiteral(true)
	}
	p.parseDirectives(true)
}

func (p *parser) parseUnionMemberTypes() bool {
	if p.expectOptionalToken(tokEquals) {
		p.delimitedMany(tokPipe, p.parseNamedType)
		return true
	}
	return false
}

func (p *parser) parseEnumValuesDefinition() bool {
	return p.optionalMany(tokBraceL, p.parseEnumValueDefinition, tokBraceR)
}

func (p *parser) parseEnumValueDefinition() {
	p.parseDescription()
	if v := p.tok().value; v == "true" || v == "false" || v == "null" {
		fail(syntaxError(p.tok().start, tokenDesc(p.tok())+" is reserved and cannot be used for an enum value."))
	}
	p.parseName()
	p.parseDirectives(true)
}

func (p *parser) parseInputFieldsDefinition() bool {
	return p.optionalMany(tokBraceL, p.parseInputValueDef, tokBraceR)
}

func (p *parser) parseTypeSystemExtension() Definition {
	keyword := p.lookahead()
	if keyword.kind == tokName {
		ext := func(kind, word string, parts ...func() bool) Definition {
			p.expectKeyword("extend")
			p.expectKeyword(word)
			def := Definition{Kind: kind}
			if word == "directive" {
				p.expectToken(tokAt)
			}
			if word != "schema" {
				def.Name = p.parseName()
			}
			any := false
			for _, part := range parts {
				if part() {
					any = true
				}
			}
			if !any {
				fail(p.unexpected(nil))
			}
			return def
		}
		directives := func() bool { return p.parseDirectives(true) }
		switch keyword.value {
		case "schema":
			return ext("SchemaExtension", "schema", directives, func() bool {
				return p.optionalMany(tokBraceL, p.parseOperationTypeDefinition, tokBraceR)
			})
		case "scalar":
			return ext("ScalarTypeExtension", "scalar", directives)
		case "type":
			return ext("ObjectTypeExtension", "type", p.parseImplementsInterfaces, directives, p.parseFieldsDefinition)
		case "interface":
			return ext("InterfaceTypeExtension", "interface", p.parseImplementsInterfaces, directives, p.parseFieldsDefinition)
		case "union":
			return ext("UnionTypeExtension", "union", directives, p.parseUnionMemberTypes)
		case "enum":
			return ext("EnumTypeExtension", "enum", directives, p.parseEnumValuesDefinition)
		case "input":
			return ext("InputObjectTypeExtension", "input", directives, p.parseInputFieldsDefinition)
		case "directive":
			return ext("DirectiveExtension", "directive", directives)
		}
	}
	fail(p.unexpected(keyword))
	return Definition{}
}

var directiveLocations = map[string]bool{
	"QUERY": true, "MUTATION": true, "SUBSCRIPTION": true, "FIELD": true,
	"FRAGMENT_DEFINITION": true, "FRAGMENT_SPREAD": true, "INLINE_FRAGMENT": true,
	"VARIABLE_DEFINITION": true, "FRAGMENT_VARIABLE_DEFINITION": true, "SCHEMA": true,
	"SCALAR": true, "OBJECT": true, "FIELD_DEFINITION": true, "ARGUMENT_DEFINITION": true,
	"INTERFACE": true, "UNION": true, "ENUM": true, "ENUM_VALUE": true, "INPUT_OBJECT": true,
	"INPUT_FIELD_DEFINITION": true, "DIRECTIVE_DEFINITION": true,
}

func (p *parser) parseDirectiveDefinition() Definition {
	p.parseDescription()
	p.expectKeyword("directive")
	p.expectToken(tokAt)
	def := Definition{Kind: "DirectiveDefinition", Name: p.parseName()}
	p.parseArgumentDefs()
	p.parseDirectives(true)
	p.expectOptionalKeyword("repeatable")
	p.expectKeyword("on")
	p.delimitedMany(tokPipe, func() {
		start := p.tok()
		if !directiveLocations[p.parseName()] {
			fail(p.unexpected(start))
		}
	})
	return def
}
