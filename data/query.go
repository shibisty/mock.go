package data

import (
	"sort"
	"unicode/utf16"
)

// Predicate tests a value: a record (a *Record) at the top level, the property value in a
// condition.
type Predicate func(value any) bool

// Cond is a condition: property names mapped to expected values, nested conditions
// (Cond, for objects and arrays of objects) or predicates (func(any) bool). A record
// matches when every entry matches; an array matches when every item does.
type Cond map[string]any

// Query is a query over records, built with Where, And and Or.
//
//	users.FindFirst(data.Where(data.Cond{"name": "John"}))
type Query struct {
	pred Predicate
}

// NewQuery returns a query with the given predicate; a query without one matches nothing.
func NewQuery(predicate Predicate) *Query { return &Query{pred: predicate} }

// Where is NewQuery(nil).Where(condition).
func Where(condition any) *Query { return NewQuery(nil).Where(condition) }

// Test reports whether the value matches.
func (q *Query) Test(value any) bool {
	return q != nil && q.pred != nil && q.pred(normalize(value))
}

// Where adds a condition (a Cond, a predicate or a *Query) under AND.
func (q *Query) Where(condition any) *Query {
	return &Query{pred: andPredicates(q.pred, normalizeCondition(condition))}
}

// And adds conditions under AND.
func (q *Query) And(conditions ...any) *Query {
	preds := []Predicate{q.pred}
	for _, c := range conditions {
		preds = append(preds, normalizeCondition(c))
	}
	return &Query{pred: andPredicates(preds...)}
}

// Or adds conditions under OR.
func (q *Query) Or(conditions ...any) *Query {
	preds := []Predicate{q.pred}
	for _, c := range conditions {
		preds = append(preds, normalizeCondition(c))
	}
	return &Query{pred: orPredicates(preds...)}
}

func andPredicates(preds ...Predicate) Predicate {
	return func(v any) bool {
		for _, p := range preds {
			if p != nil && !p(v) {
				return false
			}
		}
		return true
	}
}

func orPredicates(preds ...Predicate) Predicate {
	return func(v any) bool {
		for _, p := range preds {
			if p != nil && p(v) {
				return true
			}
		}
		return false
	}
}

func normalizeCondition(c any) Predicate {
	switch x := c.(type) {
	case *Query:
		if x == nil {
			return nil
		}
		return x.pred
	case Predicate:
		return x
	case func(any) bool:
		return x
	case func(*Record) bool:
		return func(v any) bool {
			r, ok := v.(*Record)
			return ok && x(r)
		}
	case Cond, map[string]any, *Object:
		if !isConditionObject(c) {
			break
		}
		return func(record any) bool { return matchCondition(c, record) }
	}
	panic(&TypeError{Message: "Invalid condition type"})
}

func isConditionObject(c any) bool {
	switch x := c.(type) {
	case Cond:
		return x != nil
	case map[string]any:
		return x != nil
	case *Object:
		return x != nil
	}
	return false
}

type condEntry struct {
	key      string
	selector any
}

// conditionEntries is Object.entries(condition).
func conditionEntries(c any) []condEntry {
	var m map[string]any
	switch x := c.(type) {
	case Cond:
		m = x
	case map[string]any:
		m = x
	case *Object:
		out := make([]condEntry, 0, x.Len())
		for _, k := range x.Keys() {
			out = append(out, condEntry{k, x.Value(k)})
		}
		return out
	case string:
		units := utf16.Encode([]rune(x))
		out := make([]condEntry, len(units))
		for i := range units {
			out[i] = condEntry{keyString(i), string(utf16.Decode(units[i : i+1]))}
		}
		return out
	case nil, Undefined:
		panic(&TypeError{Message: "Cannot convert undefined or null to object"})
	default:
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]condEntry, len(keys))
	for i, k := range keys {
		out[i] = condEntry{k, m[k]}
	}
	return out
}

// matchCondition is the compiled condition of Query's normalize.
func matchCondition(condition, record any) bool {
	if items, ok := arrayItems(record); ok {
		for _, item := range items {
			if !matchCondition(condition, item) {
				return false
			}
		}
		return true
	}
	for _, e := range conditionEntries(condition) {
		actual, ok := prop(record, e.key)
		if !ok {
			return false
		}
		if fn := selectorFunc(e.selector); fn != nil {
			if !fn(actual) {
				return false
			}
			continue
		}
		if items, isArr := arrayItems(actual); isArr {
			for _, item := range items {
				if !matchCondition(e.selector, item) {
					return false
				}
			}
			continue
		}
		if isPlainObject(actual) {
			if !matchCondition(e.selector, actual) {
				return false
			}
			continue
		}
		if !strictEqual(actual, normalize(e.selector)) {
			return false
		}
	}
	return true
}

func selectorFunc(s any) func(any) bool {
	switch x := s.(type) {
	case Predicate:
		return x
	case func(any) bool:
		return x
	case func(*Record) bool:
		return func(v any) bool {
			r, ok := v.(*Record)
			return ok && x(r)
		}
	case *Query:
		return x.Test
	}
	return nil
}

func arrayItems(v any) ([]any, bool) {
	switch x := v.(type) {
	case []any:
		return x, true
	case *Record:
		arr, ok := x.value.([]any)
		return arr, ok
	}
	return nil, false
}
