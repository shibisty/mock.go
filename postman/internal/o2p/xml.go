package o2p

import (
	"strings"

	"mock/internal/jsonv"
	"mock/postman/internal/jsrt"
)

// libV2/xmlSchemaFaker.js and lib/common/js2xml.js (xml-js's js2xml in compact mode).

// xmlFaker is xmlFaker(null, schema, indentCharacter, resolveTo).
func xmlFaker(name string, schema any, indent string, resolveTo string) string {
	s := convertSchemaToXML(name, schema, false, indent, 0, resolveTo)
	return jsrt.Substring(s, 1, jsrt.UTF16Len(s))
}

func repeat(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return strings.Repeat(s, n)
}

func indentContent(content, initial string) string {
	parts := strings.Split(content, "\n")
	for i, p := range parts {
		parts[i] = initial + p
	}
	return strings.Join(parts, "\n")
}

// xmlScalarValue holds the global actualValue the JavaScript leaves behind.
var xmlActualValue any = jsrt.Undefined

func convertSchemaToXML(name string, schemaV any, attribute bool, indentChar string, indent int, resolveTo string) string {
	tagPrefix := ""
	cIndent := repeat(indentChar, indent)
	if jsrt.IsNil(schemaV) {
		return ""
	}
	var schemaExample any = false
	if jsrt.TypeOf(schemaV) == "object" {
		schemaExample = jsrt.Prop(schemaV, "example")
	}
	n := jsrt.Get(schemaV, "xml.name")
	if jsrt.IsUndef(n) {
		if name != "" {
			n = name
		} else {
			n = "element"
		}
	}
	name = jsrt.ToString(n)
	if p := jsrt.Get(schemaV, "xml.prefix"); jsrt.Truthy(p) {
		tagPrefix = jsrt.ToString(p) + ":"
	}
	typ := jsrt.Prop(schemaV, "type")
	switch typ {
	case "integer", "string", "boolean", "number":
		xmlActualValue = "(" + typ.(string) + ")"
		if resolveTo == "example" && !jsrt.IsUndef(schemaExample) {
			xmlActualValue = schemaExample
		}
		if attribute {
			return jsrt.ToString(xmlActualValue)
		}
		ret := "\n" + cIndent + "<" + tagPrefix + name
		if ns := jsrt.Get(schemaV, "xml.namespace"); jsrt.Truthy(ns) {
			ret += " xmlns:" + jsrt.Substring(tagPrefix, 0, max0(jsrt.UTF16Len(tagPrefix)-1)) + "=\"" + jsrt.ToString(ns) + "\""
		}
		return ret + ">" + jsrt.ToString(xmlActualValue) + "</" + tagPrefix + name + ">"
	case "object":
		if resolveTo == "example" {
			if s, ok := schemaExample.(string); ok {
				return "\n" + s
			}
			if jsrt.TypeOf(schemaExample) == "object" {
				en := jsrt.Get(schemaV, "items.xml.name")
				if jsrt.IsUndef(en) {
					en = name
				}
				content := js2xml(exampleObj(en, schemaExample), indentChar)
				return "\n" + indentContent(content, cIndent)
			}
		}
		ret := "\n" + cIndent + "<" + tagPrefix + name
		if ns := jsrt.Get(schemaV, "xml.namespace"); jsrt.Truthy(ns) {
			prefix := ""
			if tagPrefix != "" {
				prefix = ":" + jsrt.Substring(tagPrefix, 0, jsrt.UTF16Len(tagPrefix)-1)
			}
			ret += " xmlns" + prefix + "=\"" + jsrt.ToString(ns) + "\""
		}
		var attributes []string
		children := ""
		props := jsrt.Prop(schemaV, "properties")
		for _, key := range jsrt.Keys(props) {
			value := jsrt.Prop(props, key)
			isAttr := jsrt.Truthy(jsrt.Get(value, "xml.attribute"))
			propVal := convertSchemaToXML(key, value, isAttr, indentChar, indent+1, resolveTo)
			if isAttr {
				attributes = append(attributes, key+"=\""+propVal+"\"")
			} else {
				children += propVal
			}
		}
		if len(attributes) > 0 {
			ret += " " + strings.Join(attributes, " ")
		}
		ret += ">" + children + "\n" + cIndent + "</" + tagPrefix + name + ">"
		return ret
	case "array":
		wrapped := jsrt.Truthy(jsrt.Get(schemaV, "xml.wrapped"))
		extra := 0
		if wrapped {
			extra = 1
		}
		en := jsrt.Get(schemaV, "items.xml.name")
		if jsrt.IsUndef(en) {
			en = name
		}
		elemName := jsrt.ToString(en)
		items := jsrt.CloneDeep(jsrt.Prop(schemaV, "items"))
		if io, ok := items.(*jsonv.Object); ok {
			io.Set("xml", jsrt.Prop(schemaV, "xml"))
		} else if jsrt.IsNil(items) {
			jsrt.Throw("TypeError", "Cannot set properties of undefined (setting 'xml')")
		}
		var contents string
		if resolveTo == "example" {
			if s, ok := schemaExample.(string); ok {
				return "\n" + s
			}
		}
		if resolveTo == "example" && jsrt.TypeOf(schemaExample) == "object" {
			contents = "\n" + indentContent(js2xml(exampleObj(elemName, schemaExample), indentChar), cIndent)
		} else {
			single := convertSchemaToXML(elemName, items, false, indentChar, indent+extra, resolveTo)
			contents = single + single
		}
		if wrapped {
			return "\n" + cIndent + "<" + tagPrefix + name + ">" + contents + "\n" + cIndent + "</" + tagPrefix + name + ">"
		}
		return contents
	}
	return ""
}

// js2xml is js2xml(js, indentChar) in compact mode.
func js2xml(v any, indent string) string {
	if jsrt.TypeOf(v) != "object" {
		return jsrt.ToString(v)
	}
	var out string
	if err := jsrt.Catch(func() { out = writeElementsCompact(v, indent, 0, true) }); err != nil {
		return "<js2xmlError>Failed to generate XML data from provided Example.</js2xmlError>"
	}
	return out
}

func writeIndentation(spaces string, depth int, firstLine bool) string {
	s := ""
	if !firstLine && spaces != "" {
		s = "\n"
	}
	return s + repeat(spaces, depth)
}

func writeText(v any) string {
	t := jsrt.ToString(v)
	t = strings.ReplaceAll(t, "&amp;", "&")
	t = strings.ReplaceAll(t, "&", "&amp;")
	t = strings.ReplaceAll(t, "<", "&lt;")
	return strings.ReplaceAll(t, ">", "&gt;")
}

func writeAttributes(attrs any) string {
	var b strings.Builder
	for _, k := range jsrt.Keys(attrs) {
		v := jsrt.Prop(attrs, k)
		if jsrt.IsNil(v) {
			continue
		}
		a := jsrt.ToString(v)
		a = strings.ReplaceAll(a, "\"", "&quot;")
		a = strings.ReplaceAll(a, "<", "&lt;")
		a = strings.ReplaceAll(a, "&&", "&amp;&amp;")
		b.WriteString(" " + k + "=\"" + a + "\"")
	}
	return b.String()
}

func hasContentCompact(element any, anyContent bool) bool {
	for _, k := range jsrt.Keys(element) {
		switch k {
		case "_attributes":
			continue
		case "_text", "_cdata", "_instruction":
			if anyContent {
				return true
			}
			continue
		}
		return true
	}
	return false
}

func writeElementCompact(element any, name string, spaces string, depth int, indent bool) string {
	if jsrt.IsNil(element) || element == "" {
		return "<" + name + "/>"
	}
	var b strings.Builder
	if name != "" {
		b.WriteString("<" + name)
		if jsrt.TypeOf(element) != "object" {
			b.WriteString(">" + writeText(element) + "</" + name + ">")
			return b.String()
		}
		if a := jsrt.Prop(element, "_attributes"); jsrt.Truthy(a) {
			b.WriteString(writeAttributes(a))
		}
		closing := hasContentCompact(element, true) || jsrt.Get(element, "_attributes.xml:space") == "preserve"
		if !closing {
			b.WriteString("/>")
			return b.String()
		}
		b.WriteString(">")
	}
	b.WriteString(writeElementsCompact(element, spaces, depth+1, false))
	if name != "" {
		if indent {
			b.WriteString(writeIndentation(spaces, depth, false))
		}
		b.WriteString("</" + name + ">")
	}
	return b.String()
}

func writeElementsCompact(element any, spaces string, depth int, firstLine bool) string {
	var xml []string
	for _, key := range jsrt.Keys(element) {
		v := jsrt.Prop(element, key)
		nodes, ok := v.([]any)
		if !ok {
			nodes = []any{v}
		}
		for _, node := range nodes {
			switch key {
			case "_declaration":
				xml = append(xml, "<?xml"+writeAttributes(jsrt.Prop(node, "_attributes"))+"?>")
			case "_instruction":
				var s string
				keys := jsrt.Keys(node)
				k := "undefined"
				if len(keys) > 0 {
					k = keys[0]
				}
				iv := jsrt.Prop(node, k)
				if jsrt.TypeOf(iv) == "object" {
					s = "<?" + k + writeAttributes(jsrt.Prop(iv, "_attributes")) + "?>"
				} else {
					val := ""
					if jsrt.Truthy(iv) {
						val = " " + jsrt.ToString(iv)
					}
					s = "<?" + k + val + "?>"
				}
				xml = append(xml, s)
			case "_attributes":
			case "_text":
				xml = append(xml, writeText(node))
			case "_cdata":
				xml = append(xml, "<![CDATA["+strings.Replace(jsrt.ToString(node), "]]>", "]]]]><![CDATA[>", 1)+"]]>")
			case "_doctype":
				xml = append(xml, writeIndentation(spaces, depth, firstLine)+"<!DOCTYPE "+jsrt.ToString(node)+">")
			case "_comment":
				xml = append(xml, writeIndentation(spaces, depth, firstLine)+"<!--"+jsrt.ToString(node)+"-->")
			default:
				xml = append(xml, writeIndentation(spaces, depth, firstLine)+writeElementCompact(node, key, spaces, depth, hasContentCompact(node, false)))
			}
			firstLine = firstLine && len(xml) == 0
		}
	}
	return strings.Join(xml, "")
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}
