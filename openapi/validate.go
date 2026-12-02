package openapi

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"mock/internal/ajv"
	"mock/internal/js"
	"mock/internal/jsonv"
)

type validationContext int

const (
	contextInput validationContext = iota
	contextOutput
)

// validateAgainstSchema is prism's validateAgainstSchema: Ajv errors as diagnostics, none
// when the schema does not compile.
func validateAgainstSchema(value any, schema *jsonv.Object, coerce bool, ctx validationContext, prefix string, root any) ([]Diagnostic, any) {
	draft := ajv.DraftOf(jsonv.ToString(schema.Value("$schema")))
	errs, out, err := ajv.Validate(schema, value, ajv.Options{Draft: draft, Coerce: coerce, Root: rootWithSchema(root, schema)})
	if err != nil || len(errs) == 0 {
		return nil, out
	}
	return convertAjvErrors(errs, ctx, prefix), out
}

// rootWithSchema lets "#" references reach the document while the schema itself is the
// validation root.
func rootWithSchema(root any, _ *jsonv.Object) any { return root }

func convertAjvErrors(errs []ajv.Error, ctx validationContext, prefix string) []Diagnostic {
	out := make([]Diagnostic, 0, len(errs))
	for _, e := range errs {
		extra := ""
		if e.HasAllowedValues {
			parts := make([]string, len(e.AllowedValues))
			for i, v := range e.AllowedValues {
				if !jsonv.Nullish(v) {
					parts[i] = jsonv.ToString(v)
				}
			}
			extra += ": " + strings.Join(parts, ", ")
		}
		if e.HasAdditional {
			extra += "; found '" + e.AdditionalProperty + "'"
		}
		if e.HasUnevaluated {
			extra += ": '" + e.UnevaluatedProperty + "'"
		}
		var errorPath []string
		for _, seg := range strings.Split(e.InstancePath, "/") {
			if seg != "" {
				errorPath = append(errorPath, seg)
			}
		}
		path := errorPath
		if prefix != "" {
			path = append([]string{prefix}, errorPath...)
		}
		if path == nil {
			path = []string{}
		}
		pathType := ""
		if len(errorPath) > 0 {
			if prefix == "body" {
				pathType = "property "
			} else {
				pathType = "parameter "
			}
		}
		desc := "Response "
		if ctx == contextInput {
			desc = "Request "
		}
		if prefix != "" {
			desc += prefix + " "
		}
		desc += pathType + strings.TrimSpace(strings.Join(errorPath, "."))
		if len(errorPath) > 0 {
			desc += " "
		}
		out = append(out, Diagnostic{Path: path, Code: e.Keyword, Message: desc + e.Message + extra, Severity: SeverityError})
	}
	return out
}

// ---- parameters ----

type deserializer func(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error)

var errDeserialize = errors.New("deserialize")

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// validateParams is prism's validateParams.
func validateParams(target *jsonv.Object, specs []*Param, ctx validationContext, root any, deserializers map[string]deserializer, prefix, defaultStyle string) ([]Diagnostic, error) {
	var warnings []Diagnostic
	for _, s := range specs {
		if s.Deprecated && jsonv.Truthy(target.Value(s.Name)) {
			warnings = append(warnings, Diagnostic{Path: []string{prefix, s.Name}, Code: "deprecated", Message: upperFirst(prefix) + " param " + s.Name + " is deprecated", Severity: SeverityWarning})
		}
	}
	if len(specs) == 0 {
		return warnings, nil
	}
	schema := jsonv.FromPairs(jsonv.Pair{Key: "type", Value: "object"})
	props := jsonv.NewObject()
	byName := jsonv.NewObject() // keyBy lower-case name: later specs win
	for _, s := range specs {
		byName.Set(strings.ToLower(s.Name), s)
	}
	for _, k := range byName.Keys() {
		if s := byName.Value(k).(*Param); s.Schema != nil {
			props.Set(k, s.Schema)
		}
	}
	schema.Set("properties", props)
	var required []any
	for _, s := range specs {
		if s.Required {
			required = append(required, strings.ToLower(s.Name))
		}
	}
	if required == nil {
		required = []any{}
	}
	schema.Set("required", required)

	lowered := jsonv.NewObject()
	for _, k := range target.Keys() {
		lowered.Set(strings.ToLower(k), target.Value(k))
	}
	values := jsonv.NewObject()
	for _, k := range byName.Keys() {
		el := byName.Value(k).(*Param)
		style := el.Style
		if style == "" {
			style = defaultStyle
		}
		d := deserializers[style]
		if d == nil {
			continue
		}
		var propSchema *jsonv.Object
		if ps, ok := props.Value(k).(*jsonv.Object); ok {
			propSchema = ps
		}
		explode := el.Explode != nil && *el.Explode
		v, err := d(k, lowered, propSchema, explode)
		if err != nil {
			return nil, err
		}
		if jsonv.Truthy(v) {
			values.Set(k, v)
		}
	}
	diags, _ := validateAgainstSchema(values, schema, true, ctx, prefix, root)
	if len(diags) > 0 {
		return append(diags, warnings...), nil
	}
	return warnings, nil
}

func schemaType(s *jsonv.Object) any {
	if s == nil {
		return jsonv.Undefined{}
	}
	return s.Value("type")
}

func paramString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = jsonv.ToString(e)
		}
		return strings.Join(parts, ","), true
	}
	if jsonv.IsUndefined(v) {
		return "", false
	}
	return jsonv.ToString(v), true
}

func lastValue(v any) any {
	if a, ok := v.([]any); ok {
		if len(a) == 0 {
			return jsonv.Undefined{}
		}
		return a[len(a)-1]
	}
	return v
}

func splitToAny(s, sep string) []any {
	parts := strings.Split(s, sep)
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out
}

// objectFromKeyValList is createObjectFromKeyValList.
func objectFromKeyValList(items []string) *jsonv.Object {
	o := jsonv.NewObject()
	for i, it := range items {
		if i%2 == 0 {
			o.Set(it, jsonv.Undefined{})
		} else {
			o.Set(items[i-1], it)
		}
	}
	return o
}

func implodeObject(value, pairSep string) *jsonv.Object {
	o := jsonv.NewObject()
	for _, pair := range strings.Split(value, pairSep) {
		k, v, ok := strings.Cut(pair, "=")
		if ok {
			if j := strings.IndexByte(v, '='); j >= 0 {
				v = v[:j]
			}
			o.Set(k, v)
		} else {
			o.Set(k, jsonv.Undefined{})
		}
	}
	return o
}

func deserializeSimple(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error) {
	value := params.Value(name)
	switch schemaType(schema) {
	case "array":
		s, ok := value.(string)
		if !ok {
			if jsonv.IsUndefined(value) {
				return nil, &namedError{name: "TypeError", message: "Cannot read properties of undefined (reading 'split')"}
			}
			return value, nil
		}
		if s == "" {
			return []any{}, nil
		}
		return splitToAny(s, ","), nil
	case "object":
		s, ok := value.(string)
		if !ok {
			if jsonv.IsUndefined(value) {
				return nil, &namedError{name: "TypeError", message: "Cannot read properties of undefined (reading 'split')"}
			}
			return value, nil
		}
		if explode {
			return implodeObject(s, ","), nil
		}
		return objectFromKeyValList(strings.Split(s, ",")), nil
	}
	return value, nil
}

func deserializeLabel(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error) {
	s, _ := params.Value(name).(string)
	if !strings.HasPrefix(s, ".") {
		return nil, errors.New(`Label serialization style requires parameter to be prefixed with "."`)
	}
	value := s[1:]
	switch schemaType(schema) {
	case "array":
		if value == "" {
			return []any{}, nil
		}
		sep := ","
		if explode {
			sep = "."
		}
		return splitToAny(value, sep), nil
	case "object":
		if explode {
			return implodeObject(value, ","), nil
		}
		return objectFromKeyValList(strings.Split(value, ",")), nil
	}
	return value, nil
}

func deserializeMatrix(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error) {
	s, _ := params.Value(name).(string)
	if !strings.HasPrefix(s, ";") {
		return nil, errors.New(`Matrix serialization style requires parameter to be prefixed with ";"`)
	}
	value := s[1:]
	primitive := func(v string) (string, error) {
		prefix := name + "="
		if !strings.HasPrefix(v, prefix) {
			return "", errors.New("Matrix serialization style requires parameter to be prefixed with name")
		}
		return v[len(prefix):], nil
	}
	switch schemaType(schema) {
	case "array":
		if explode {
			if value == "" {
				return []any{}, nil
			}
			var out []any
			for _, part := range strings.Split(value, ";") {
				p, err := primitive(part)
				if err != nil {
					return nil, err
				}
				out = append(out, p)
			}
			return out, nil
		}
		raw, err := primitive(value)
		if err != nil {
			return nil, err
		}
		if raw == "" {
			return []any{}, nil
		}
		return splitToAny(raw, ","), nil
	case "object":
		if explode {
			return implodeObject(value, ";"), nil
		}
		raw, err := primitive(value)
		if err != nil {
			return nil, err
		}
		return objectFromKeyValList(strings.Split(raw, ",")), nil
	}
	return primitive(value)
}

func deserializeForm(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error) {
	typ := schemaType(schema)
	values := params.Value(name)
	if !(typ == "object" && explode) && !jsonv.Truthy(values) {
		return jsonv.Undefined{}, nil
	}
	switch typ {
	case "array":
		if explode {
			if a, ok := values.([]any); ok {
				return a, nil
			}
			return []any{values}, nil
		}
		s, _ := lastValue(values).(string)
		return splitToAny(s, ","), nil
	case "object":
		if explode {
			o := jsonv.NewObject()
			props, _ := schema.Value("properties").(*jsonv.Object)
			for _, k := range params.Keys() {
				if props.Has(k) {
					o.Set(k, params.Value(k))
				}
			}
			return o, nil
		}
		s, _ := lastValue(values).(string)
		return objectFromKeyValList(strings.Split(s, ",")), nil
	}
	return values, nil
}

func delimited(sep string) deserializer {
	return func(name string, params *jsonv.Object, schema *jsonv.Object, explode bool) (any, error) {
		values := params.Value(name)
		if schemaType(schema) != "array" {
			return nil, errors.New("Space/pipe/comma.. delimited style is only applicable to array parameter")
		}
		if explode {
			if a, ok := values.([]any); ok {
				return a, nil
			}
			return []any{values}, nil
		}
		v := lastValue(values)
		s, _ := v.(string)
		if !jsonv.Truthy(v) {
			return "", nil
		}
		return splitToAny(s, sep), nil
	}
}

func deserializeDeepObject(name string, params *jsonv.Object, schema *jsonv.Object, _ bool) (any, error) {
	resolve := func(path []string) string {
		s := name
		for _, p := range path {
			s += "[" + p + "]"
		}
		return s
	}
	var construct func(path []string, def any) any
	construct = func(path []string, def any) any {
		d, _ := def.(*jsonv.Object)
		switch d.Value("type") {
		case "object":
			props, _ := d.Value("properties").(*jsonv.Object)
			o := jsonv.NewObject()
			for _, k := range props.Keys() {
				o.Set(k, construct(append(path[:len(path):len(path)], k), props.Value(k)))
			}
			return o
		case "array":
			items := d.Value("items")
			if !jsonv.Truthy(items) {
				items = jsonv.NewObject()
			}
			p := regexp.QuoteMeta(resolve(path))
			re := regexp.MustCompile("^" + p + `\[([0-9]+)\]`)
			idx := jsonv.NewObject()
			for _, k := range params.Keys() {
				if m := re.FindStringSubmatch(k); m != nil {
					idx.Set(m[1], nil)
				}
			}
			var out []any
			for _, i := range idx.Keys() {
				out = append(out, construct(append(path[:len(path):len(path)], i), items))
			}
			if out == nil {
				out = []any{}
			}
			return out
		}
		return params.Value(resolve(path))
	}
	if schema == nil {
		return params.Value(name), nil
	}
	return construct(nil, schema), nil
}

var (
	headerDeserializers = map[string]deserializer{styleSimple: deserializeSimple}
	queryDeserializers  = map[string]deserializer{
		styleForm: deserializeForm, styleSpaceDelimited: delimited("%20"), stylePipeDelimited: delimited("|"),
		styleCommaDelimited: delimited(","), styleDeepObject: deserializeDeepObject, styleSimple: deserializeForm, styleUnspecified: deserializeForm,
	}
	pathDeserializers = map[string]deserializer{styleSimple: deserializeSimple, styleLabel: deserializeLabel, styleMatrix: deserializeMatrix}
)

// ---- path parameters (uri-template-lite's match) ----

var templateExprRe = regexp.MustCompile(`\{([#&+./;?]?)((?:[-\w%.]+(\*|:\d+)?(?:,|$))+)\}`)

// pathParams is new URI.Template(template).match(path).
func pathParams(path, template string) *jsonv.Object {
	type capture struct {
		name     string
		sep      string
		explode  bool
		maxLen   string
		multiple bool
	}
	var caps []capture
	var re strings.Builder
	re.WriteString("^")
	lengths := map[string]string{}
	pos := 0
	rest := template
	parse := regexp.MustCompile(`\{([#&+./;?]?)((?:[-\w%.]+(?:\*|:\d+)?(?:,|\}))+)`)
	for rest != "" {
		loc := parse.FindStringSubmatchIndex(rest)
		if loc == nil || loc[0] != 0 {
			// one literal character, then up to the next "{"
			end := strings.IndexByte(rest[1:], '{')
			lit := rest
			if end >= 0 {
				lit = rest[:end+1]
			}
			re.WriteString(escapeTemplateRe(lit))
			rest = rest[len(lit):]
			continue
		}
		op := rest[loc[2]:loc[3]]
		vals := strings.TrimSuffix(rest[loc[4]:loc[5]], "}")
		rest = rest[loc[1]:]
		sep := map[string]string{"": ",", "+": ",", "#": ",", "?": "&"}[op]
		if sep == "" {
			sep = op
		}
		named := sep == ";" || sep == "&"
		for i, raw := range strings.Split(vals, ",") {
			parts := regexp.MustCompile(`[*:]`).Split(raw, -1)
			name := parts[0]
			mod1, hasMod := "", len(parts) > 1
			if hasMod {
				mod1 = parts[1]
			}
			prefix := lengths[name]
			if prefix == "" {
				prefix = "("
			}
			r := prefix + ".*?)"
			pos++
			if mod1 != "" {
				r = "((?:%..|.){1," + mod1 + "})"
				lengths[name] = `(\` + strconv.Itoa(pos)
			}
			c := capture{name: name, sep: sep, multiple: hasMod && mod1 == ""}
			if named {
				c.sep = sep + name + "="
			}
			caps = append(caps, c)
			lead := sep
			if i == 0 {
				lead = op
				if op == "+" {
					lead = ""
				}
			}
			piece := escapeTemplateRe(lead)
			switch {
			case named:
				piece += escapeTemplateRe(name) + "(?:=" + r + ")?"
			case sep == "&":
				piece += escapeTemplateRe(name+"=") + r
			default:
				piece += r
			}
			if hasMod && mod1 == "" {
				piece = "(?:" + piece + ")?"
			}
			re.WriteString(piece)
		}
	}
	re.WriteString("$")
	compiled, err := regexp.Compile(strings.ReplaceAll(re.String(), `(\`, `(`))
	if err != nil {
		return nil
	}
	m := compiled.FindStringSubmatch(path)
	if m == nil {
		return nil
	}
	out := jsonv.NewObject()
	for i, c := range caps {
		raw := ""
		if i+1 < len(m) {
			raw = m[i+1]
		}
		parts := strings.Split(raw, c.sep)
		vals := make([]any, len(parts))
		for j, p := range parts {
			d, err := js.DecodeURIComponent(js.S(p))
			if err != nil {
				vals[j] = p
			} else {
				vals[j] = d.String()
			}
		}
		if c.multiple {
			out.Set(c.name, vals)
		} else if len(vals) > 1 {
			out.Set(c.name, vals)
		} else {
			out.Set(c.name, vals[0])
		}
	}
	return out
}

var templateEscapeRe = regexp.MustCompile(`[$-/?\[-^{|}]`)

func escapeTemplateRe(s string) string {
	return templateEscapeRe.ReplaceAllStringFunc(s, func(m string) string { return `\` + m })
}

// ---- input ----

func sequenceDiagnostics(lists ...[]Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, l := range lists {
		out = append(out, l...)
	}
	return out
}

func validateInput(op *Operation, req *request) []Diagnostic {
	d, err := validateInputE(op, req)
	if err != nil {
		return nil
	}
	return d
}

func validateInputE(op *Operation, req *request) ([]Diagnostic, error) {
	body := validateInputBody(op, req)
	headers, err := validateParams(req.headers, op.Request.Headers, contextInput, op.root, headerDeserializers, "header", styleSimple)
	if err != nil {
		return nil, err
	}
	query, err := validateParams(req.query, op.Request.Query, contextInput, op.root, queryDeserializers, "query", styleForm)
	if err != nil {
		return nil, err
	}
	pp := pathParams(req.path, op.Path)
	if pp == nil {
		pp = jsonv.NewObject()
	}
	path, err := validateParams(pp, op.Request.Path, contextInput, op.root, pathDeserializers, "path", styleSimple)
	if err != nil {
		return nil, err
	}
	return sequenceDiagnostics(body, headers, query, path), nil
}

// mimeEssence is Node's MIMEType: the essence and the boundary parameter.
func mimeEssence(header string) (essence, boundary string, ok bool) {
	typ, params, _ := strings.Cut(header, ";")
	typ = strings.TrimSpace(typ)
	t, sub, found := strings.Cut(typ, "/")
	if !found || t == "" || sub == "" || !ctTokenRe.MatchString(t) || !ctTokenRe.MatchString(sub) {
		return "", "", false
	}
	for _, p := range strings.Split(params, ";") {
		k, v, found := strings.Cut(strings.TrimSpace(p), "=")
		if found && strings.EqualFold(strings.TrimSpace(k), "boundary") && boundary == "" {
			v = strings.TrimSpace(v)
			if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
				v = v[1 : len(v)-1]
			}
			boundary = v
		}
	}
	return strings.ToLower(typ), boundary, true
}

func validateInputBody(op *Operation, req *request) []Diagnostic {
	rb := op.Request.Body
	body := req.body
	if rb != nil && rb.Required && !jsonv.Truthy(body) {
		return []Diagnostic{{Code: "required", Message: "Body parameter is required", Severity: SeverityError}}
	}
	ct, hasCT := req.header("content-type")
	var mediaType, boundary string
	hasMedia := false
	if hasCT && ct != "" {
		if e, b, ok := mimeEssence(ct); ok {
			mediaType, boundary, hasMedia = e, b, true
		}
	}
	cl, _ := req.header("content-length")
	contentLength := 0
	if n, err := strconv.Atoi(strings.TrimSpace(leadingInt(cl))); err == nil {
		contentLength = n
	}
	if contentLength != 0 {
		msg := "No supported content types, but request included a non-empty body"
		supported := false
		if rb != nil {
			if !hasMedia || rb.Contents == nil {
				supported = true
			} else {
				for _, c := range rb.Contents {
					if c.MediaType == "" || wildcardMediaTypeMatch(mediaType, c.MediaType) {
						supported = true
					}
				}
			}
			if !supported && len(rb.Contents) > 0 {
				names := make([]string, len(rb.Contents))
				for i, c := range rb.Contents {
					names[i] = c.MediaType
				}
				msg = "Supported content types: " + strings.Join(names, ",")
			}
		}
		if !supported {
			return []Diagnostic{{Message: msg, Code: 415, Severity: SeverityError}}
		}
	}
	if rb == nil || body == nil {
		return nil
	}
	var mt *string
	if hasMedia {
		mt = &mediaType
	}
	return validateBody(body, rb.Contents, contextInput, mt, boundary, op.root)
}

func leadingInt(s string) string {
	s = strings.TrimLeft(s, " \t\n\r")
	end := 0
	if end < len(s) && (s[end] == '-' || s[end] == '+') {
		end++
	}
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[:end]
}

func findContentByMediaTypeOrFirst(specs []*Content, mediaType string) *Content {
	for _, c := range specs {
		if wildcardMediaTypeMatch(mediaType, c.MediaType) {
			return c
		}
	}
	if len(specs) > 0 {
		return specs[0]
	}
	return nil
}

// validateBody is prism's body validator.
func validateBody(target any, specs []*Content, ctx validationContext, mediaType *string, boundary string, root any) []Diagnostic {
	var content *Content
	mt := "random"
	if mediaType != nil {
		content = findContentByMediaTypeOrFirst(specs, *mediaType)
		mt = *mediaType
	}
	if content == nil {
		mt = "random"
		if len(specs) > 0 {
			content = specs[0]
		} else {
			content = &Content{}
		}
	}
	if content.Schema == nil {
		return nil
	}
	schema := normalizeSchema(content.Schema, ctx)
	if schema == nil {
		return nil
	}
	if typeIs(mt, "application/x-www-form-urlencoded", "multipart/form-data") == "" {
		diags, _ := validateAgainstSchema(target, schema, false, ctx, "body", root)
		return diags
	}
	s, ok := target.(string)
	if !ok {
		return []Diagnostic{{Message: "Target is not a string", Code: "422", Severity: SeverityError}}
	}
	return deserializeAndValidate(content, schema, s, ctx, "body", boundary)
}

func deserializeAndValidate(content *Content, schema *jsonv.Object, target string, ctx validationContext, prefix, boundary string) []Diagnostic {
	var params *jsonv.Object
	if content.MediaType == "multipart/form-data" {
		if boundary == "" {
			return []Diagnostic{{Message: "Boundary parameter for multipart/form-data is not defined or generated in the request header. Try removing manually defined content-type from your request header if it exists.", Code: 415, Severity: SeverityError}}
		}
		params = parseMultipart([]byte(target), boundary)
	} else {
		params = splitURIParams(target)
	}
	var diags []Diagnostic
	for _, enc := range content.Encodings {
		allow := enc.AllowReserved != nil && *enc.AllowReserved
		v := jsonv.ToString(params.Value(enc.Property))
		if !allow && reservedCharsRe.MatchString(v) {
			diags = append(diags, Diagnostic{Path: []string{prefix, enc.Property}, Message: "Reserved characters used in request body", Severity: SeverityError})
		}
	}
	if len(diags) > 0 {
		return diags
	}
	decoded := decodeURIEntities(params, content.MediaType)
	deser, d := deserializeFormBody(schema, content.Encodings, decoded)
	if d != nil {
		return d
	}
	out, _ := validateAgainstSchema(deser, schema, true, ctx, prefix, nil)
	return out
}

var reservedCharsRe = regexp.MustCompile(`[/?#\[\]@!$&'()*+,;=]`)

func splitURIParams(target string) *jsonv.Object {
	o := jsonv.NewObject()
	for _, pair := range strings.Split(target, "&") {
		k, v, _ := strings.Cut(pair, "=")
		o.Set(k, v)
	}
	return o
}

func decodeURIEntities(target *jsonv.Object, mediaType string) *jsonv.Object {
	out := jsonv.NewObject()
	urlencoded := typeIs(mediaType, "application/x-www-form-urlencoded") != ""
	dec := func(s string) (string, bool) {
		d, err := js.DecodeURIComponent(js.S(s))
		if err != nil {
			return s, false
		}
		return d.String(), true
	}
	for _, k := range target.Keys() {
		v := jsonv.ToString(target.Value(k))
		if urlencoded {
			v = strings.ReplaceAll(v, "+", "%20")
		}
		dk, _ := dec(k)
		if dv, ok := dec(v); ok {
			out.Set(dk, dv)
		} else {
			out.Set(dk, v)
		}
	}
	return out
}

func deserializeFormBody(schema *jsonv.Object, encodings []*Encoding, decoded *jsonv.Object) (any, []Diagnostic) {
	props, ok := schema.Value("properties").(*jsonv.Object)
	if !ok {
		return decoded, nil
	}
	out := jsonv.NewObject()
	for _, prop := range props.Keys() {
		out.Set(prop, decoded.Value(prop))
		var enc *Encoding
		for _, e := range encodings {
			if e.Property == prop {
				enc = e
				break
			}
		}
		if enc == nil || enc.Style == "" {
			continue
		}
		d := queryDeserializers[enc.Style]
		ps, isObj := props.Value(prop).(*jsonv.Object)
		if d == nil || !isObj {
			continue
		}
		explode := enc.Explode == nil || *enc.Explode
		if enc.Explode == nil && enc.Style != styleForm {
			explode = false
		}
		v, err := d(prop, decoded, ps, explode)
		if err != nil {
			continue
		}
		if arr, isArr := v.([]any); isArr {
			if items, ok := ps.Value("items").(*jsonv.Object); ok && items.Value("type") == "object" {
				parsed, rest := parseBrokenJSONArray(arr)
				if rest != "" {
					return nil, []Diagnostic{{Message: "Cannot deserialize JSON object array in form data request body. Make sure the array is in JSON", Code: 415, Severity: SeverityError}}
				}
				v = parsed
			}
		}
		out.Set(prop, v)
	}
	return out, nil
}

func parseBrokenJSONArray(items []any) ([]any, string) {
	parsed := []any{}
	cur := ""
	for _, it := range items {
		if cur != "" {
			cur += ","
		}
		cur += jsonv.ToString(it)
		if v, err := jsonv.Parse(cur); err == nil {
			parsed = append(parsed, v)
			cur = ""
		}
	}
	return parsed, cur
}

// parseMultipart is parse-multipart-data 1.5.0's parse, keeping each part's name and data.
func parseMultipart(body []byte, boundary string) *jsonv.Object {
	out := jsonv.NewObject()
	const (
		stInit = iota
		stHeaders
		stData
		stSeparator
	)
	lastline := ""
	disposition := ""
	state := stInit
	var buffer []byte
	var headers []string
	for i, b := range body {
		var prev byte
		if i > 0 {
			prev = body[i-1]
		}
		newLine := b == 0x0a && prev == 0x0d
		newLineChar := b == 0x0a || b == 0x0d
		if !newLineChar {
			lastline += string(rune(b))
		}
		switch {
		case state == stInit && newLine:
			if "--"+boundary == lastline {
				state = stHeaders
			}
			lastline = ""
		case state == stHeaders && newLine:
			if lastline != "" {
				headers = append(headers, lastline)
			} else {
				for _, h := range headers {
					if strings.HasPrefix(strings.ToLower(h), "content-disposition:") {
						disposition = h
					}
				}
				state = stData
				buffer = nil
			}
			lastline = ""
		case state == stData:
			if len(lastline) > len(boundary)+4 {
				lastline = ""
			}
			if "--"+boundary == lastline {
				j := len(buffer) - len(lastline)
				var part []byte
				if j-1 > 0 {
					part = buffer[:j-1]
				}
				parts := strings.Split(disposition, ";")
				if len(parts) > 1 {
					_, name, _ := strings.Cut(parts[1], "=")
					name = strings.ReplaceAll(strings.SplitN(name, "=", 2)[0], `"`, "")
					out.Set(name, string(part))
				}
				buffer = nil
				headers = nil
				lastline = ""
				state = stSeparator
				disposition = ""
			} else {
				buffer = append(buffer, b)
			}
			if newLine {
				lastline = ""
			}
		case state == stSeparator:
			if newLine {
				state = stHeaders
			}
		}
	}
	return out
}

// ---- output ----

var codeXRe = regexp.MustCompile(`X`)

func findOperationResponse(responses []*Response, status int) *Response {
	s := strconv.Itoa(status)
	var specific, def []*Response
	for _, r := range responses {
		if r.Code == "default" {
			def = append(def, r)
			continue
		}
		re, err := regexp.Compile("^" + codeXRe.ReplaceAllString(r.Code, `\d`) + "$")
		if err == nil && re.MatchString(s) {
			specific = append(specific, r)
		}
	}
	// stable sort by the number of X placeholders, defaults last
	for i := 1; i < len(specific); i++ {
		for j := i; j > 0 && strings.Count(specific[j].Code, "X") < strings.Count(specific[j-1].Code, "X"); j-- {
			specific[j], specific[j-1] = specific[j-1], specific[j]
		}
	}
	all := append(specific, def...)
	if len(all) == 0 {
		return nil
	}
	return all[0]
}

func validateOutput(op *Operation, res *mockResponse) []Diagnostic {
	r := findOperationResponse(op.Responses, res.status)
	if r == nil {
		codes := make([]string, len(op.Responses))
		for i, x := range op.Responses {
			codes[i] = x.Code
		}
		sev := SeverityWarning
		if res.status >= 200 && res.status < 300 {
			sev = SeverityError
		}
		return []Diagnostic{{Message: "Unable to match the returned status code with those defined in the document: " + strings.Join(codes, ","), Severity: sev}}
	}
	headers := jsonv.NewObject()
	var mediaType *string
	for _, h := range res.headers {
		name := h[0].(string)
		headers.Set(name, h[1])
		if strings.EqualFold(name, "content-type") && mediaType == nil {
			if s, ok := h[1].(string); ok {
				mediaType = &s
			}
		}
	}
	var mt []Diagnostic
	if len(r.Contents) > 0 {
		mt = validateMediaType(r.Contents, mediaType)
	}
	body := validateBody(res.body, r.Contents, contextOutput, mediaType, "", op.root)
	hd, err := validateParams(headers, r.Headers, contextOutput, op.root, headerDeserializers, "header", styleSimple)
	if err != nil {
		hd = nil
	}
	return sequenceDiagnostics(mt, body, hd)
}

func validateMediaType(contents []*Content, mediaType *string) []Diagnostic {
	fail := func() []Diagnostic {
		names := make([]string, len(contents))
		for i, c := range contents {
			names[i] = c.MediaType
		}
		s := ""
		if len(contents) > 1 {
			s = "s"
		}
		got := ""
		if mediaType != nil {
			got = *mediaType
		}
		return []Diagnostic{{Message: `The received media type "` + got + `" does not match the one` + s + ` specified in the current response: ` + strings.Join(names, ", "), Severity: SeverityError}}
	}
	if mediaType == nil {
		return fail()
	}
	parsed, err := parseContentType(*mediaType)
	if err != nil {
		return fail()
	}
	for _, c := range contents {
		cp, err := parseContentType(c.MediaType)
		if err != nil {
			continue
		}
		if !wildcardMediaTypeMatch(parsed.Type, cp.Type) {
			continue
		}
		match := true
		for k, v := range cp.Parameters {
			if parsed.Parameters[k] != v {
				match = false
			}
		}
		if match {
			return nil
		}
	}
	return fail()
}

// ---- schema normalization: allOf merging and readOnly/writeOnly stripping ----

func normalizeSchema(schema *jsonv.Object, ctx validationContext) *jsonv.Object {
	s := mergeAllOf(schema)
	key := "readOnly"
	if ctx == contextOutput {
		key = "writeOnly"
	}
	return stripProperties(s, key)
}

// stripProperties is prism's buildSchemaFilter: properties flagged readOnly (requests) or
// writeOnly (responses) are removed, together with their required entries.
func stripProperties(schema *jsonv.Object, flag string) *jsonv.Object {
	var filter func(s *jsonv.Object) *jsonv.Object
	filterProps := func(props *jsonv.Object) *jsonv.Object {
		out := jsonv.NewObject()
		for _, k := range props.Keys() {
			p := props.Value(k)
			po, isObj := p.(*jsonv.Object)
			if !isObj {
				out.Set(k, p)
				continue
			}
			if f := filter(po); f != nil {
				out.Set(k, f)
			}
		}
		return out
	}
	requiredFor := func(updated, original *jsonv.Object) (any, bool) {
		if _, ok := updated.Value("required").([]any); !ok {
			return nil, false
		}
		up, _ := updated.Value("properties").(*jsonv.Object)
		op, _ := original.Value("properties").(*jsonv.Object)
		removed := map[string]bool{}
		for _, k := range op.Keys() {
			if !up.Has(k) {
				removed[k] = true
			}
		}
		req, _ := original.Value("required").([]any)
		out := []any{}
		for _, r := range req {
			if !removed[jsonv.ToString(r)] {
				out = append(out, r)
			}
		}
		return out, true
	}
	single := func(s *jsonv.Object) *jsonv.Object {
		items := s.Value("items")
		if io, ok := items.(*jsonv.Object); ok {
			if props, ok := io.Value("properties").(*jsonv.Object); ok {
				c := s.Clone()
				ni := io.Clone()
				ni.Set("properties", filterProps(props))
				c.Set("items", ni)
				return c
			}
		}
		if props, ok := s.Value("properties").(*jsonv.Object); ok {
			c := s.Clone()
			c.Set("properties", filterProps(props))
			return c
		}
		if _, isTuple := items.([]any); isTuple {
			if ai, ok := s.Value("additionalItems").(*jsonv.Object); ok {
				if props, ok := ai.Value("properties").(*jsonv.Object); ok {
					c := s.Clone()
					na := ai.Clone()
					na.Set("properties", filterProps(props))
					c.Set("additionalItems", na)
					return c
				}
			}
		}
		return s
	}
	singleRequired := func(updated, original *jsonv.Object) *jsonv.Object {
		pick := func(s *jsonv.Object) (*jsonv.Object, string) {
			if _, isTuple := s.Value("items").([]any); isTuple {
				if ai, ok := s.Value("additionalItems").(*jsonv.Object); ok {
					return ai, "additionalItems"
				}
			}
			if io, ok := s.Value("items").(*jsonv.Object); ok {
				return io, "items"
			}
			return s, ""
		}
		u, where := pick(updated)
		o, _ := pick(original)
		req, ok := requiredFor(u, o)
		if !ok {
			return updated
		}
		if where == "" {
			c := updated.Clone()
			c.Set("required", req)
			return c
		}
		c := updated.Clone()
		inner := u.Clone()
		inner.Set("required", req)
		c.Set(where, inner)
		return c
	}
	filter = func(s *jsonv.Object) *jsonv.Object {
		if s.Value(flag) == true {
			return nil
		}
		updated := s
		if tuple, isTuple := s.Value("items").([]any); isTuple {
			items := make([]any, len(tuple))
			for i, it := range tuple {
				io, ok := it.(*jsonv.Object)
				if !ok {
					items[i] = it
					continue
				}
				c := io.Clone()
				if props, ok := io.Value("properties").(*jsonv.Object); ok {
					c.Set("properties", filterProps(props))
				} else {
					c.Set("properties", jsonv.NewObject())
				}
				items[i] = c
			}
			updated = s.Clone()
			updated.Set("items", items)
			updated = single(updated)
			// required of each tuple item
			orig := tuple
			nt := updated.Value("items").([]any)
			for i := range nt {
				ui, ok1 := nt[i].(*jsonv.Object)
				oi, ok2 := orig[i].(*jsonv.Object)
				if !ok1 || !ok2 {
					continue
				}
				req, ok := requiredFor(ui, oi)
				if !ok {
					req = []any{}
				}
				c := ui.Clone()
				c.Set("required", req)
				nt[i] = c
			}
			return singleRequired(updated, s)
		}
		updated = single(s)
		return singleRequired(updated, s)
	}
	return filter(schema)
}

// mergeAllOf is @stoplight/json-schema-merge-allof 0.7.8 with Prism's options (deep,
// ignoreAdditionalProperties, the default resolvers). A schema it cannot merge (conflicting
// values, keywords without a resolver) is used as it is, as Prism does.
func mergeAllOf(schema *jsonv.Object) (out *jsonv.Object) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(mergeConflict); !ok {
				panic(r)
			}
			out = schema
		}
	}()
	merged := mergeSchemaList(flattenAllOf(schema))
	if o, ok := merged.(*jsonv.Object); ok {
		return o
	}
	return schema
}

type mergeConflict struct{}

var annotationProps = []string{"title", "description"}

// flattenAllOf is getAllOf + flattenDeep.
func flattenAllOf(v any) []any {
	o, ok := v.(*jsonv.Object)
	if !ok {
		return []any{v}
	}
	list, isArr := o.Value("allOf").([]any)
	if !isArr {
		return []any{o}
	}
	copy := o.Clone()
	copy.Delete("allOf")
	out := []any{copy}
	for _, e := range list {
		if e == nil {
			continue
		}
		out = append(out, flattenAllOf(e)...)
	}
	if copy.Has("title") || copy.Has("description") {
		ann := jsonv.NewObject()
		for _, k := range annotationProps {
			if v, ok := copy.Get(k); ok {
				ann.Set(k, v)
			}
		}
		out = append(out, ann)
	}
	return out
}

var implicitTypes = []struct {
	typ   string
	props []string
}{
	{"object", []string{"properties", "patternProperties", "additionalProperties", "required"}},
	{"array", []string{"items", "additionalItems", "contains", "uniqueItems", "minContains", "maxContains"}},
	{"number", []string{"multipleOf", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"}},
	{"integer", []string{"multipleOf", "minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum"}},
	{"string", []string{"pattern", "minLength", "maxLength"}},
}

func mergeInferType(s *jsonv.Object) []string {
	if t, ok := s.Get("type"); ok {
		if str, isStr := t.(string); isStr {
			return []string{str}
		}
		return nil
	}
	var out []string
	for _, it := range implicitTypes {
		for _, p := range it.props {
			if s.Has(p) {
				out = append(out, it.typ)
				break
			}
		}
	}
	return out
}

func uniqueKeys(schemas []*jsonv.Object) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range schemas {
		for _, k := range s.Keys() {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

func uniqValues(values []any) []any {
	var out []any
	for _, v := range values {
		dup := false
		for _, o := range out {
			if jsonv.Equal(o, v) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, v)
		}
	}
	return out
}

func isPropertyRelated(k string) bool {
	return k == "properties" || k == "patternProperties" || k == "additionalProperties"
}

func isItemsRelated(k string) bool { return k == "items" || k == "additionalItems" }

var schemaGroupProps = map[string]bool{"properties": true, "patternProperties": true, "definitions": true, "dependencies": true}
var schemaProps = map[string]bool{"additionalProperties": true, "additionalItems": true, "contains": true, "propertyNames": true, "not": true, "items": true}

// mergeSchemaList is mergeSchemas(schemas): nil for no schemas.
func mergeSchemaList(list []any) any {
	var schemas []any
	for _, s := range list {
		if !jsonv.IsUndefined(s) {
			schemas = append(schemas, s)
		}
	}
	if len(schemas) == 0 {
		return jsonv.Undefined{}
	}
	allTrue := true
	for _, s := range schemas {
		if s == false {
			return false
		}
		if s != true {
			allTrue = false
		}
	}
	if allTrue {
		return true
	}
	var objs []*jsonv.Object
	for _, s := range schemas {
		o, ok := s.(*jsonv.Object)
		if !ok {
			continue
		}
		if ref, has := o.Get("$ref"); has {
			objs = append(objs, jsonv.FromPairs(jsonv.Pair{Key: "$ref", Value: ref}))
		} else {
			objs = append(objs, o.Clone())
		}
	}
	var types [][]string
	for _, o := range objs {
		if t := mergeInferType(o); t != nil {
			types = append(types, t)
		}
	}
	if len(types) > 1 {
		for _, t := range types[1:] {
			common := false
			for _, a := range types[0] {
				for _, b := range t {
					if a == b {
						common = true
					}
				}
			}
			if !common {
				panic(mergeConflict{})
			}
		}
	}
	keys := uniqueKeys(objs)
	for _, k := range keys {
		if k == "allOf" {
			var flat []any
			for _, o := range objs {
				flat = append(flat, flattenAllOf(o)...)
			}
			return mergeSchemaList(flat)
		}
	}
	merged := jsonv.NewObject()
	var propertyKeys, itemKeys []string
	for _, k := range keys {
		switch {
		case isPropertyRelated(k):
			propertyKeys = append(propertyKeys, k)
		case isItemsRelated(k):
			itemKeys = append(itemKeys, k)
		default:
			mergeKeyword(merged, objs, k)
		}
	}
	if len(propertyKeys) > 0 {
		mergePropertiesGroup(merged, objs)
	}
	if len(itemKeys) > 0 {
		mergeItemsGroup(merged, objs)
	}
	return merged
}

func valuesOf(objs []*jsonv.Object, key string) []any {
	var out []any
	for _, o := range objs {
		if v, ok := o.Get(key); ok && !jsonv.IsUndefined(v) {
			out = append(out, v)
		}
	}
	return out
}

func mergeKeyword(merged *jsonv.Object, objs []*jsonv.Object, key string) {
	values := valuesOf(objs, key)
	compacted := values
	if key != "title" && key != "description" {
		compacted = uniqValues(values)
	}
	if len(compacted) == 1 && (key == "anyOf" || key == "oneOf") {
		list, _ := compacted[0].([]any)
		out := make([]any, len(list))
		for i, s := range list {
			out[i] = mergeSchemaList([]any{s})
		}
		merged.Set(key, out)
		return
	}
	if len(compacted) == 1 && !schemaGroupProps[key] && !schemaProps[key] {
		merged.Set(key, compacted[0])
		return
	}
	nums := func() []float64 {
		out := make([]float64, len(compacted))
		for i, v := range compacted {
			out[i] = jsonv.ToNumber(v)
		}
		return out
	}
	var result any = jsonv.Undefined{}
	switch key {
	case "$id", "$ref", "$schema":
		result = compacted[0]
	case "default", "description", "title":
		result = compacted[len(compacted)-1]
	case "additionalItems", "additionalProperties", "contains", "propertyNames":
		result = mergeSchemaList(compacted)
	case "not":
		result = jsonv.FromPairs(jsonv.Pair{Key: "anyOf", Value: compacted})
	case "maximum", "exclusiveMaximum", "maxItems", "maxLength", "maxProperties":
		m := math.Inf(1)
		for _, n := range nums() {
			m = math.Min(m, n)
		}
		result = m
	case "minimum", "exclusiveMinimum", "minItems", "minLength", "minProperties":
		m := math.Inf(-1)
		for _, n := range nums() {
			m = math.Max(m, n)
		}
		result = m
	case "uniqueItems":
		any := false
		for _, v := range compacted {
			if v == true {
				any = true
			}
		}
		result = any
	case "required":
		result = sortedStrings(compacted)
	case "examples":
		var flat []any
		for _, v := range compacted {
			if a, ok := v.([]any); ok {
				flat = append(flat, a...)
			} else {
				flat = append(flat, v)
			}
		}
		result = uniqValues(flat)
	case "type":
		result = mergeTypes(compacted)
	case "enum":
		result = mergeEnums(compacted)
	case "dependencies", "definitions":
		result = mergeDependencies(compacted)
	default:
		panic(mergeConflict{}) // no resolver for the keyword (or anyOf/oneOf/pattern/multipleOf combinations)
	}
	if jsonv.IsUndefined(result) {
		panic(mergeConflict{})
	}
	merged.Set(key, result)
}

func sortedStrings(values []any) []any {
	var all []string
	var flat func(v any)
	flat = func(v any) {
		if a, ok := v.([]any); ok {
			for _, e := range a {
				flat(e)
			}
			return
		}
		all = append(all, jsonv.ToString(v))
	}
	for _, v := range values {
		flat(v)
	}
	seen := map[string]bool{}
	var uniq []string
	for _, s := range all {
		if !seen[s] {
			seen[s] = true
			uniq = append(uniq, s)
		}
	}
	for i := 1; i < len(uniq); i++ {
		for j := i; j > 0 && uniq[j] < uniq[j-1]; j-- {
			uniq[j], uniq[j-1] = uniq[j-1], uniq[j]
		}
	}
	out := make([]any, len(uniq))
	for i, s := range uniq {
		out[i] = s
	}
	return out
}

func mergeTypes(compacted []any) any {
	anyArray := false
	for _, v := range compacted {
		if _, ok := v.([]any); ok {
			anyArray = true
		}
	}
	if !anyArray {
		return jsonv.Undefined{}
	}
	var common []any
	first := true
	for _, v := range compacted {
		list, ok := v.([]any)
		if !ok {
			list = []any{v}
		}
		if first {
			common = uniqValues(list)
			first = false
			continue
		}
		var next []any
		for _, c := range common {
			for _, l := range list {
				if jsonv.Equal(c, l) {
					next = append(next, c)
					break
				}
			}
		}
		common = next
	}
	switch {
	case len(common) == 1:
		return common[0]
	case len(common) > 1:
		return common
	}
	return jsonv.Undefined{}
}

func mergeEnums(compacted []any) any {
	var common []any
	for i, v := range compacted {
		list, _ := v.([]any)
		if i == 0 {
			common = uniqValues(list)
			continue
		}
		var next []any
		for _, c := range common {
			for _, l := range list {
				if jsonv.Equal(c, l) {
					next = append(next, c)
					break
				}
			}
		}
		common = next
	}
	if len(common) == 0 {
		return jsonv.Undefined{}
	}
	sortAny(common)
	return common
}

// sortAny is lodash sortBy with the identity: numbers and strings ascending, others kept.
func sortAny(a []any) {
	less := func(x, y any) bool {
		xf, xn := x.(float64)
		yf, yn := y.(float64)
		if xn && yn {
			return xf < yf
		}
		xs, xok := x.(string)
		ys, yok := y.(string)
		if xok && yok {
			return xs < ys
		}
		return false
	}
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && less(a[j], a[j-1]); j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func mergeDependencies(compacted []any) any {
	var objs []*jsonv.Object
	for _, c := range compacted {
		if o, ok := c.(*jsonv.Object); ok {
			objs = append(objs, o)
		}
	}
	out := jsonv.NewObject()
	for _, key := range uniqueKeys(objs) {
		inner := uniqValues(valuesOf(objs, key))
		var arrays, schemas []any
		for _, v := range inner {
			if _, ok := v.([]any); ok {
				arrays = append(arrays, v)
			} else {
				schemas = append(schemas, v)
			}
		}
		if len(arrays) > 0 {
			if len(arrays) == len(inner) {
				out.Set(key, sortedStrings(inner))
			} else {
				for _, a := range arrays {
					schemas = append(schemas, jsonv.FromPairs(jsonv.Pair{Key: "required", Value: a}))
				}
				out.Set(key, mergeSchemaList(schemas))
			}
			continue
		}
		out.Set(key, mergeSchemaList(inner))
	}
	return out
}

// mergeSchemaGroup merges the schemas under each key of a group (properties, ...).
func mergeSchemaGroup(groups []any) *jsonv.Object {
	var objs []*jsonv.Object
	for _, g := range groups {
		if o, ok := g.(*jsonv.Object); ok {
			objs = append(objs, o)
		}
	}
	out := jsonv.NewObject()
	for _, k := range uniqueKeys(objs) {
		out.Set(k, mergeSchemaList(uniqValues(valuesOf(objs, k))))
	}
	return out
}

func isEmptySchemaValue(v any) bool {
	if jsonv.IsUndefined(v) {
		return true
	}
	o, ok := v.(*jsonv.Object)
	return ok && o.Len() == 0
}

func mergePropertiesGroup(merged *jsonv.Object, objs []*jsonv.Object) {
	var compacted []*jsonv.Object
	for _, o := range objs {
		p := jsonv.NewObject()
		for _, k := range []string{"properties", "patternProperties", "additionalProperties"} {
			if v, ok := o.Get(k); ok && !jsonv.IsUndefined(v) {
				p.Set(k, v)
			}
		}
		dup := false
		for _, c := range compacted {
			if jsonv.Equal(c, p) {
				dup = true
			}
		}
		if !dup {
			compacted = append(compacted, p)
		}
	}
	ap := mergeSchemaList(valuesOf(compacted, "additionalProperties"))
	pp := mergeSchemaGroup(valuesOf(compacted, "patternProperties"))
	props := mergeSchemaGroup(valuesOf(compacted, "properties"))
	if ap == false {
		for _, k := range append([]string(nil), props.Keys()...) {
			if props.Value(k) == false {
				props.Delete(k)
			}
		}
	}
	for _, kv := range []jsonv.Pair{{Key: "additionalProperties", Value: ap}, {Key: "patternProperties", Value: pp}, {Key: "properties", Value: props}} {
		if !isEmptySchemaValue(kv.Value) {
			merged.Set(kv.Key, kv.Value)
		}
	}
}

func mergeItemsGroup(merged *jsonv.Object, objs []*jsonv.Object) {
	var compacted []*jsonv.Object
	for _, o := range objs {
		p := jsonv.NewObject()
		for _, k := range []string{"items", "additionalItems"} {
			if v, ok := o.Get(k); ok && !jsonv.IsUndefined(v) {
				p.Set(k, v)
			}
		}
		dup := false
		for _, c := range compacted {
			if jsonv.Equal(c, p) {
				dup = true
			}
		}
		if !dup {
			compacted = append(compacted, p)
		}
	}
	items := valuesOf(compacted, "items")
	allSchemas, allArrays, someArrays := true, true, false
	for _, it := range items {
		if _, isArr := it.([]any); isArr {
			allSchemas = false
			someArrays = true
		} else {
			allArrays = false
		}
	}
	var mergedItems any
	if allSchemas {
		mergedItems = mergeSchemaList(items)
	} else {
		panic(mergeConflict{}) // tuple merging is not needed for Prism's documents
	}
	var last any = jsonv.Undefined{}
	if len(items) > 0 && allArrays || someArrays {
		last = mergeSchemaList(valuesOf(compacted, "additionalItems"))
	}
	if !isEmptySchemaValue(mergedItems) {
		merged.Set("items", mergedItems)
	}
	if !isEmptySchemaValue(last) {
		merged.Set("additionalItems", last)
	}
}
