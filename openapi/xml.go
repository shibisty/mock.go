package openapi

import (
	"math"
	"strconv"
	"strings"

	"mock/internal/jsonv"
)

// buildXML is fast-xml-builder's XMLBuilder({}).build(v) (the options Prism uses: no
// attributes, no formatting, entities escaped in text).
func buildXML(v *jsonv.Object) string {
	return xmlObject(xmlEntries(v))
}

func xmlEntries(v any) []jsonv.Pair {
	switch x := v.(type) {
	case *jsonv.Object:
		return x.Entries()
	case []any:
		out := make([]jsonv.Pair, len(x))
		for i, e := range x {
			out[i] = jsonv.Pair{Key: strconv.Itoa(i), Value: e}
		}
		return out
	}
	return nil
}

var xmlEntities = strings.NewReplacer("&", "&amp;", ">", "&gt;", "<", "&lt;", "'", "&apos;", `"`, "&quot;")

func xmlValueString(v any) string {
	if f, ok := v.(float64); ok && f == 0 && math.Signbit(f) {
		return "-0"
	}
	if s, ok := v.(string); ok {
		return xmlEntities.Replace(s)
	}
	return jsonv.ToString(v)
}

func xmlTextNode(v any, key string) string {
	if key != "" && key[0] == '?' {
		return "<" + key + "?>"
	}
	t := xmlValueString(v)
	if t == "" {
		return "<" + key + "></" + key + ">"
	}
	return "<" + key + ">" + t + "</" + key + ">"
}

func xmlObject(entries []jsonv.Pair) string {
	var b strings.Builder
	for _, e := range entries {
		key := e.Key
		switch x := e.Value.(type) {
		case jsonv.Undefined:
		case nil:
			if key != "" && key[0] == '?' {
				b.WriteString("<" + key + "?>")
			} else {
				b.WriteString("<" + key + "/>")
			}
		case []any:
			for _, item := range x {
				switch it := item.(type) {
				case jsonv.Undefined:
				case nil:
					if key != "" && key[0] == '?' {
						b.WriteString("<" + key + "?>")
					} else {
						b.WriteString("<" + key + "/>")
					}
				case *jsonv.Object, []any:
					b.WriteString(xmlNode(it, key))
				default:
					b.WriteString(xmlTextNode(it, key))
				}
			}
		case *jsonv.Object:
			b.WriteString(xmlNode(x, key))
		default:
			if key == "#text" {
				b.WriteString(xmlValueString(x))
			} else {
				b.WriteString(xmlTextNode(x, key))
			}
		}
	}
	return b.String()
}

// xmlNode is processTextOrObjNode.
func xmlNode(v any, key string) string {
	val := xmlObject(xmlEntries(v))
	if key != "" && key[0] == '?' {
		return "<" + key + "?>"
	}
	if o, ok := v.(*jsonv.Object); ok && o.Len() == 1 {
		if t, has := o.Get("#text"); has && !jsonv.IsUndefined(t) {
			return xmlTextNode(t, key)
		}
	}
	if val == "" {
		return "<" + key + "></" + key + ">"
	}
	return "<" + key + ">" + val + "</" + key + ">"
}
