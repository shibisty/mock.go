// Package fixture reads the reference recordings in testdata/: calls and exchanges recorded
// from MSW and @msw/url, and Prism's test harness with Prism's recorded answers.
//
// The recordings are JSON Lines written by scripts/fixtures. Values JSON cannot carry are
// single-key objects whose key starts with "$" (see scripts/fixtures/shared/encode.ts);
// Decode turns them into the Go types of this file.
package fixture

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"sort"
)

// Undefined is JavaScript's undefined.
type Undefined struct{}

// RegExp is a JavaScript regular expression literal.
type RegExp struct {
	Source string
	Flags  string
}

// URL is a WHATWG URL, kept as its serialized href.
type URL string

// Header is one header name and value, in the order the recording saw them.
type Header [2]string

// Headers is a Fetch API Headers object, in iteration order (lower-case names, sorted).
type Headers []Header

// Pair is one entry of a Map.
type Pair struct {
	Key   any
	Value any
}

// Map is a JavaScript Map, in insertion order.
type Map []Pair

// Set is a JavaScript Set, in insertion order.
type Set []any

// Function stands for a JavaScript function argument; only its name is recorded.
type Function struct {
	Name string
}

// Error is a thrown or returned JavaScript Error.
type Error struct {
	Name    string
	Message string
}

// File is a File or Blob. A Blob has no name (Named is false).
type File struct {
	Name  string
	Named bool
	Type  string
	Body  any // string, []byte or Opaque
}

// FormField is one entry of a FormData; Value is a string or a File.
type FormField struct {
	Name  string
	Value any
}

// FormData is a FormData object, in insertion order.
type FormData []FormField

// Opaque stands for a value the recorder could not or did not capture: a body read after it
// was consumed, a symbol, an object nested too deep, an unsupported class.
type Opaque struct {
	Kind  string
	Value any
}

// Object is a plain JavaScript object with its keys in order.
type Object struct {
	Keys   []string
	Values map[string]any
}

// Get returns the value of key and whether the object has it.
func (o *Object) Get(key string) (any, bool) {
	v, ok := o.Values[key]
	return v, ok
}

// Request is a Fetch API Request.
type Request struct {
	Method  string
	URL     string
	Headers Headers
	// Body is nil (no body), a string (UTF-8 text), []byte, or Opaque.
	Body any
}

// Response is a Fetch API Response.
type Response struct {
	Status     int
	StatusText string
	Type       string
	Headers    Headers
	// Body is nil (no body), a string (UTF-8 text), []byte, or Opaque.
	Body any
}

// Decode parses one JSON value of a recording.
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	v, err := decodeToken(dec, tok, false)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("fixture: trailing data after value")
	}
	return v, nil
}

// decodeToken reads the value that starts with tok, keeping object key order. A raw object
// is the payload of "$object" and is never read as a special value itself.
func decodeToken(dec *json.Decoder, tok json.Token, raw bool) (any, error) {
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '[':
			list := []any{}
			for dec.More() {
				next, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := decodeToken(dec, next, false)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return list, nil
		case '{':
			obj := &Object{Values: map[string]any{}}
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key := keyTok.(string)
				next, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := decodeToken(dec, next, !raw && len(obj.Keys) == 0 && key == "$object")
				if err != nil {
					return nil, err
				}
				if _, dup := obj.Values[key]; !dup {
					obj.Keys = append(obj.Keys, key)
				}
				obj.Values[key] = v
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			if raw {
				return obj, nil
			}
			return special(obj)
		}
		return nil, fmt.Errorf("fixture: unexpected delimiter %v", t)
	case json.Number:
		return t.Float64()
	default: // string, bool, nil
		return t, nil
	}
}

// special turns a "$" object into its Go type; other objects are returned unchanged.
func special(obj *Object) (any, error) {
	if len(obj.Keys) != 1 || len(obj.Keys[0]) == 0 || obj.Keys[0][0] != '$' {
		return obj, nil
	}
	key := obj.Keys[0]
	v := obj.Values[key]
	switch key {
	case "$undefined":
		return Undefined{}, nil
	case "$number":
		switch v {
		case "NaN":
			return math.NaN(), nil
		case "Infinity":
			return math.Inf(1), nil
		case "-Infinity":
			return math.Inf(-1), nil
		case "-0":
			return math.Copysign(0, -1), nil
		}
		return nil, fmt.Errorf("fixture: bad $number %v", v)
	case "$bigint":
		s, _ := v.(string)
		n, ok := new(big.Int).SetString(s, 10)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $bigint %q", s)
		}
		return n, nil
	case "$url":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $url %v", v)
		}
		return URL(s), nil
	case "$regexp":
		parts, ok := v.([]any)
		if !ok || len(parts) != 2 {
			return nil, fmt.Errorf("fixture: bad $regexp %v", v)
		}
		src, _ := parts[0].(string)
		flags, _ := parts[1].(string)
		return RegExp{Source: src, Flags: flags}, nil
	case "$headers":
		return headers(v)
	case "$map":
		entries, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $map %v", v)
		}
		m := Map{}
		for _, e := range entries {
			kv, ok := e.([]any)
			if !ok || len(kv) != 2 {
				return nil, fmt.Errorf("fixture: bad $map entry %v", e)
			}
			m = append(m, Pair{Key: kv[0], Value: kv[1]})
		}
		return m, nil
	case "$set":
		items, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $set %v", v)
		}
		return Set(items), nil
	case "$function":
		name, _ := v.(string)
		return Function{Name: name}, nil
	case "$error":
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $error %v", v)
		}
		return Error{Name: str(o, "name"), Message: str(o, "message")}, nil
	case "$bytes":
		s, _ := v.(string)
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("fixture: bad $bytes: %w", err)
		}
		return b, nil
	case "$object":
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $object %v", v)
		}
		return o, nil
	case "$request":
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $request %v", v)
		}
		h, err := headers(o.Values["headers"])
		if err != nil {
			return nil, err
		}
		return &Request{Method: str(o, "method"), URL: str(o, "url"), Headers: h, Body: o.Values["body"]}, nil
	case "$response":
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $response %v", v)
		}
		h, err := headers(o.Values["headers"])
		if err != nil {
			return nil, err
		}
		status, _ := o.Values["status"].(float64)
		return &Response{
			Status:     int(status),
			StatusText: str(o, "statusText"),
			Type:       str(o, "type"),
			Headers:    h,
			Body:       o.Values["body"],
		}, nil
	case "$file":
		o, ok := v.(*Object)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $file %v", v)
		}
		_, named := o.Values["name"]
		return File{Name: str(o, "name"), Named: named, Type: str(o, "type"), Body: o.Values["body"]}, nil
	case "$formdata":
		entries, ok := v.([]any)
		if !ok {
			return nil, fmt.Errorf("fixture: bad $formdata %v", v)
		}
		fd := FormData{}
		for _, e := range entries {
			kv, ok := e.([]any)
			if !ok || len(kv) != 2 {
				return nil, fmt.Errorf("fixture: bad $formdata entry %v", e)
			}
			name, _ := kv[0].(string)
			fd = append(fd, FormField{Name: name, Value: kv[1]})
		}
		return fd, nil
	case "$pending", "$consumed", "$unreadable", "$deep", "$unsupported", "$symbol":
		return Opaque{Kind: key[1:], Value: v}, nil
	}
	return nil, fmt.Errorf("fixture: unknown special value %s", key)
}

func headers(v any) (Headers, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("fixture: bad headers %v", v)
	}
	h := make(Headers, 0, len(list))
	for _, e := range list {
		kv, ok := e.([]any)
		if !ok || len(kv) != 2 {
			return nil, fmt.Errorf("fixture: bad header %v", e)
		}
		name, ok1 := kv[0].(string)
		value, ok2 := kv[1].(string)
		if !ok1 || !ok2 {
			return nil, fmt.Errorf("fixture: bad header %v", e)
		}
		h = append(h, Header{name, value})
	}
	return h, nil
}

func str(o *Object, key string) string {
	s, _ := o.Values[key].(string)
	return s
}

// Get returns the values of every header called name (case-insensitive), in order.
func (h Headers) Get(name string) []string {
	var out []string
	for _, kv := range h {
		if equalFold(kv[0], name) {
			out = append(out, kv[1])
		}
	}
	return out
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		x, y := a[i], b[i]
		if 'A' <= x && x <= 'Z' {
			x += 'a' - 'A'
		}
		if 'A' <= y && y <= 'Z' {
			y += 'a' - 'A'
		}
		if x != y {
			return false
		}
	}
	return true
}

// SortedKeys returns the object's keys sorted, for order-insensitive comparisons.
func (o *Object) SortedKeys() []string {
	keys := append([]string(nil), o.Keys...)
	sort.Strings(keys)
	return keys
}
