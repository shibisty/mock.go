package o2p

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// loadYAML is js-yaml 4's load(text, { schema: JSON_SCHEMA }): plain scalars resolve to
// null, booleans, integers and floats by its rules, aliases share their value, keys are
// the string form of their value, and duplicate keys are an error.
func loadYAML(text string) (v any, err error) {
	var root yaml.Node
	// js-yaml reads a tab at the start of a block scalar's content as content, where
	// yaml.v3 wants indentation: such tabs are swapped for a placeholder and restored.
	patched := false
	for tries := 0; ; tries++ {
		err := yaml.Unmarshal([]byte(text), &root)
		if err == nil {
			break
		}
		line, ok := tabErrorLine(err)
		if !ok || tries > 1000 {
			return nil, err
		}
		next, ok := replaceTabOnLine(text, line)
		if !ok {
			return nil, err
		}
		text, patched = next, true
	}
	if patched {
		defer func() {
			if err == nil {
				v = restoreTabs(v)
			}
		}()
	}
	if len(root.Content) == 0 {
		return jsrt.Undefined, nil
	}
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(yamlError); ok {
				err = e
				return
			}
			panic(r)
		}
	}()
	b := &yamlBuilder{anchors: map[*yaml.Node]any{}, text: text}
	return b.value(root.Content[0], 0), nil
}

type yamlError struct{ msg string }

func (e yamlError) Error() string { return e.msg }

type yamlBuilder struct {
	anchors map[*yaml.Node]any
	text    string
}

// exception is a YAMLException's toString(): the reason, the position and js-yaml's
// snippet of the lines around it.
func (b *yamlBuilder) exception(reason string, line, column int) string {
	buf := []rune(b.text)
	var lineStarts = []int{0}
	var lineEnds []int
	for i := 0; i < len(buf); i++ {
		switch buf[i] {
		case '\r':
			lineEnds = append(lineEnds, i)
			if i+1 < len(buf) && buf[i+1] == '\n' {
				i++
			}
			lineStarts = append(lineStarts, i+1)
		case '\n', 0:
			lineEnds = append(lineEnds, i)
			lineStarts = append(lineStarts, i+1)
		}
	}
	mLine := line - 1
	position := column - 1
	if mLine < len(lineStarts) {
		position += lineStarts[mLine]
	}
	found := -1
	for i, e := range lineEnds {
		if position <= e {
			found = i
			break
		}
	}
	if found < 0 {
		found = len(lineStarts) - 1
	}
	end := func(i int) int {
		if i < len(lineEnds) {
			return lineEnds[i]
		}
		return len(buf)
	}
	lineNoLen := len(strconv.Itoa(min(mLine+2, len(lineEnds))))
	maxLine := 79 - (1 + lineNoLen + 3)
	getLine := func(start, stop, pos int) (string, int) {
		head, tail := "", ""
		half := maxLine/2 - 1
		if pos-start > half {
			head = " ... "
			start = pos - half + len(head)
		}
		if stop-pos > half {
			tail = " ..."
			stop = pos + half - len(tail)
		}
		if start < 0 {
			start = 0
		}
		if stop > len(buf) {
			stop = len(buf)
		}
		if stop < start {
			stop = start
		}
		return head + strings.ReplaceAll(string(buf[start:stop]), "\t", "→") + tail, pos - start + len(head)
	}
	pad := func(n int) string {
		s := strconv.Itoa(n)
		return strings.Repeat(" ", lineNoLen-len(s)) + s
	}
	result := ""
	for i := 1; i <= 3; i++ {
		if found-i < 0 {
			break
		}
		str, _ := getLine(lineStarts[found-i], end(found-i), position-(lineStarts[found]-lineStarts[found-i]))
		result = " " + pad(mLine-i+1) + " | " + str + "\n" + result
	}
	str, pos := getLine(lineStarts[found], end(found), position)
	result += " " + pad(mLine+1) + " | " + str + "\n"
	result += strings.Repeat("-", 1+lineNoLen+3+pos) + "^" + "\n"
	for i := 1; i <= 2; i++ {
		if found+i >= len(lineEnds) {
			break
		}
		str, _ := getLine(lineStarts[found+i], end(found+i), position-(lineStarts[found]-lineStarts[found+i]))
		result += " " + pad(mLine+i+1) + " | " + str + "\n"
	}
	result = strings.TrimSuffix(result, "\n")
	return "YAMLException: " + reason + " (" + strconv.Itoa(line) + ":" + strconv.Itoa(column) + ")\n\n" + result
}

func (b *yamlBuilder) value(n *yaml.Node, depth int) any {
	if depth > 10000 {
		panic(yamlError{"nesting too deep"})
	}
	if v, ok := b.anchors[n]; ok {
		return v
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil
		}
		return b.value(n.Content[0], depth+1)
	case yaml.AliasNode:
		return b.value(n.Alias, depth+1)
	case yaml.MappingNode:
		if n.Tag != "" && n.Tag != "!!map" && n.Style&yaml.TaggedStyle != 0 {
			panic(yamlError{"unknown tag !<" + n.Tag + ">"})
		}
		obj := jsonv.NewObject()
		if n.Anchor != "" {
			b.anchors[n] = obj
		}
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			for k.Kind == yaml.AliasNode {
				k = k.Alias
			}
			var key string
			if k.Kind == yaml.ScalarNode {
				key = jsonv.ToString(b.scalar(k))
			} else {
				kv := b.value(k, depth+1)
				if jsrt.IsPlainObject(kv) {
					key = "[object Object]"
				} else {
					key = jsonv.ToString(kv)
				}
			}
			if seen[key] {
				panic(yamlError{b.exception("duplicated mapping key", k.Line, k.Column)})
			}
			seen[key] = true
			obj.Set(key, b.value(n.Content[i+1], depth+1))
		}
		return obj
	case yaml.SequenceNode:
		arr := make([]any, len(n.Content))
		if n.Anchor != "" {
			// a sequence that contains its own alias cannot be built: js-yaml shares it
			b.anchors[n] = arr
		}
		for i, c := range n.Content {
			arr[i] = b.value(c, depth+1)
		}
		if n.Anchor != "" {
			b.anchors[n] = arr
		}
		return arr
	case yaml.ScalarNode:
		v := b.scalar(n)
		if n.Anchor != "" {
			b.anchors[n] = v
		}
		return v
	}
	return nil
}

var (
	yamlFloatRe   = regexp.MustCompile(`^(?:[-+]?(?:[0-9]+)(?:\.[0-9]*)?(?:[eE][-+]?[0-9]+)?|\.[0-9]+(?:[eE][-+]?[0-9]+)?|[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
	yamlSpecialRe = regexp.MustCompile(`^(?:[-+]?\.(?:inf|Inf|INF)|\.(?:nan|NaN|NAN))$`)
)

func (b *yamlBuilder) scalar(n *yaml.Node) any {
	v := n.Value
	if n.Style&yaml.TaggedStyle != 0 {
		switch n.Tag {
		case "!!str", "tag:yaml.org,2002:str":
			return v
		case "!!null":
			if r, ok := resolveNull(v); ok {
				return r
			}
		case "!!bool":
			if r, ok := resolveBool(v); ok {
				return r
			}
		case "!!int":
			if r, ok := resolveInt(v); ok {
				return r
			}
		case "!!float":
			if r, ok := resolveFloat(v); ok {
				return r
			}
		case "!":
			return v
		default:
			panic(yamlError{"unknown tag !<" + n.Tag + ">"})
		}
		panic(yamlError{"cannot resolve a node with !<" + n.Tag + "> explicit tag"})
	}
	if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
		return v
	}
	if r, ok := resolveNull(v); ok {
		return r
	}
	if r, ok := resolveBool(v); ok {
		return r
	}
	if r, ok := resolveInt(v); ok {
		return r
	}
	if r, ok := resolveFloat(v); ok {
		return r
	}
	return v
}

func resolveNull(v string) (any, bool) {
	switch v {
	case "", "~", "null", "Null", "NULL":
		return nil, true
	}
	return nil, false
}

func resolveBool(v string) (any, bool) {
	switch v {
	case "true", "True", "TRUE":
		return true, true
	case "false", "False", "FALSE":
		return false, true
	}
	return nil, false
}

func isDigitIn(c byte, base int) bool {
	switch base {
	case 2:
		return c == '0' || c == '1'
	case 8:
		return c >= '0' && c <= '7'
	case 16:
		return c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	}
	return c >= '0' && c <= '9'
}

func resolveInt(data string) (any, bool) {
	n := len(data)
	if n == 0 {
		return nil, false
	}
	i := 0
	if data[0] == '-' || data[0] == '+' {
		i++
	}
	if i < n && data[i] == '0' {
		if i+1 == n {
			return parseYAMLInt(data), true
		}
		i++
		base := 0
		switch data[i] {
		case 'b':
			base = 2
		case 'x':
			base = 16
		case 'o':
			base = 8
		}
		if base != 0 {
			i++
			has := false
			for ; i < n; i++ {
				if !isDigitIn(data[i], base) {
					return nil, false
				}
				has = true
			}
			if !has {
				return nil, false
			}
			f := parseYAMLInt(data)
			if math.IsInf(f, 0) || math.IsNaN(f) {
				return nil, false
			}
			return f, true
		}
	}
	has := false
	for ; i < n; i++ {
		if data[i] < '0' || data[i] > '9' {
			return nil, false
		}
		has = true
	}
	if !has {
		return nil, false
	}
	f := parseYAMLInt(data)
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return nil, false
	}
	return f, true
}

func parseYAMLInt(data string) float64 {
	sign := 1.0
	value := data
	if value[0] == '-' || value[0] == '+' {
		if value[0] == '-' {
			sign = -1
		}
		value = value[1:]
	}
	if value == "0" {
		return 0
	}
	parse := func(s string, base int) float64 {
		if base == 10 {
			f, err := strconv.ParseFloat(s, 64)
			if err != nil && !errors.Is(err, strconv.ErrRange) {
				return math.NaN()
			}
			return f
		}
		f := 0.0
		for _, c := range s {
			d, _ := strconv.ParseInt(string(c), base, 8)
			f = float64(f*float64(base)) + float64(d) // no FMA on arm64
		}
		return f
	}
	if strings.HasPrefix(value, "0b") {
		return sign * parse(value[2:], 2)
	}
	if strings.HasPrefix(value, "0x") {
		return sign * parse(value[2:], 16)
	}
	if strings.HasPrefix(value, "0o") {
		return sign * parse(value[2:], 8)
	}
	return sign * parse(value, 10)
}

func resolveFloat(data string) (any, bool) {
	if !yamlFloatRe.MatchString(data) {
		return nil, false
	}
	f := jsrt.ParseFloat(data)
	if math.IsInf(f, 0) || math.IsNaN(f) {
		if !yamlSpecialRe.MatchString(data) {
			return nil, false
		}
	}
	value := strings.ToLower(data)
	sign := 1.0
	if value[0] == '-' {
		sign = -1
	}
	if value[0] == '+' || value[0] == '-' {
		value = value[1:]
	}
	switch value {
	case ".inf":
		return sign * math.Inf(1), true
	case ".nan":
		return math.NaN(), true
	}
	return sign * jsrt.ParseFloat(value), true
}

const tabPlaceholder = "\uE000tab\uE000"

var tabErrRe = regexp.MustCompile(`^yaml: line (\d+): found a tab character where an indentation space is expected`)

func tabErrorLine(err error) (int, bool) {
	m := tabErrRe.FindStringSubmatch(err.Error())
	if m == nil {
		return 0, false
	}
	n, _ := strconv.Atoi(m[1])
	return n, true
}

func replaceTabOnLine(text string, line int) (string, bool) {
	lines := strings.Split(text, "\n")
	for _, n := range []int{line, line + 1, line - 1} {
		if n < 1 || n > len(lines) {
			continue
		}
		l := lines[n-1]
		i := strings.IndexByte(l, '\t')
		if i < 0 || strings.TrimLeft(l[:i], " ") != "" {
			continue
		}
		lines[n-1] = l[:i] + tabPlaceholder + l[i+1:]
		return strings.Join(lines, "\n"), true
	}
	return "", false
}

func restoreTabs(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, tabPlaceholder, "\t")
	case []any:
		for i, e := range x {
			x[i] = restoreTabs(e)
		}
	case *jsonv.Object:
		for _, k := range append([]string(nil), x.Keys()...) {
			val := restoreTabs(x.Value(k))
			if nk := strings.ReplaceAll(k, tabPlaceholder, "\t"); nk != k {
				x.Delete(k)
				x.Set(nk, val)
			} else {
				x.Set(k, val)
			}
		}
	}
	return v
}
