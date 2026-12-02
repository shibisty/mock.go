package data

// Ports of tests/{count,create-many,delete,clear,query,query-and,query-or,find-first,
// find-many}.test.ts.

import "testing"

func idSchema() *zschema { return zObject(zf("id", zNumber())) }

func byID(id float64) *Query { return Where(Cond{"id": id}) }

func TestCount(t *testing.T) {
	t.Run("returns 0 for a collection without any records", func(t *testing.T) {
		users := NewCollection(idSchema())
		if users.Count() != 0 {
			t.Error(users.Count())
		}
	})
	t.Run("returns the total number of records", func(t *testing.T) {
		users := NewCollection(idSchema())
		for i := 1; i <= 3; i++ {
			create(t, users, M{"id": i})
			if users.Count() != i {
				t.Error(users.Count())
			}
		}
	})
}

func TestCreateMany(t *testing.T) {
	users := NewCollection(idSchema())
	expectEqual(t, createMany(t, users, 5, func(i int) any { return M{"id": i + 1} }),
		A{M{"id": 1}, M{"id": 2}, M{"id": 3}, M{"id": 4}, M{"id": 5}})
}

func TestDelete(t *testing.T) {
	t.Run("returns undefined if no record matches the query", func(t *testing.T) {
		users := NewCollection(idSchema())
		create(t, users, M{"id": 1})
		expectUndefined(t, check[*Record](t)(users.Delete(byID(3))))
	})
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(idSchema())
		_, err := users.Delete(byID(123), Strict())
		expectError(t, err, `Failed to execute "delete" on collection: no record found matching the query`)
	})
	t.Run("deletes a matching record", func(t *testing.T) {
		users := NewCollection(idSchema())
		for i := 1; i <= 3; i++ {
			create(t, users, M{"id": i})
		}
		expectEqual(t, check[*Record](t)(users.Delete(byID(2))), M{"id": 2})
		expectEqual(t, users.All(), A{M{"id": 1}, M{"id": 3}})
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := NewCollection(idSchema())
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		expectEqual(t, check[*Record](t)(users.Delete(NewQuery(func(u any) bool { return field(u, "id") == 4.0 }))), M{"id": 4})
		expectEqual(t, users.All(), A{M{"id": 1}, M{"id": 2}, M{"id": 3}, M{"id": 5}})
	})
}

func TestClear(t *testing.T) {
	t.Run("does nothing when called on an empty collection", func(t *testing.T) {
		users := NewCollection(idSchema())
		ok(t, users.Clear())
		expectEqual(t, users.All(), A{})
	})
	t.Run("deletes all records in the collection", func(t *testing.T) {
		users := NewCollection(idSchema())
		create(t, users, M{"id": 1})
		ok(t, users.Clear())
		expectEqual(t, users.All(), A{})
		create(t, users, M{"id": 2})
		create(t, users, M{"id": 3})
		ok(t, users.Clear())
		expectEqual(t, users.All(), A{})
	})
}

func TestQuery(t *testing.T) {
	is123 := func(v any) bool { return v == 123.0 }
	id123 := func(v any) bool { return field(v, "id") == 123.0 }
	t.Run("returns true when testing against a matching value", func(t *testing.T) {
		if !NewQuery(is123).Test(123) || !NewQuery(id123).Test(M{"id": 123}) || !NewQuery(nil).Where(Cond{"id": 123}).Test(M{"id": 123}) {
			t.Error("no match")
		}
	})
	t.Run("returns false when testing against a non-matching value", func(t *testing.T) {
		if NewQuery(is123).Test(1) || NewQuery(id123).Test(M{"id": 1}) || NewQuery(nil).Where(Cond{"id": 123}).Test(M{"id": 1}) {
			t.Error("match")
		}
	})
	t.Run("combines predicates under an OR logic", func(t *testing.T) {
		q := NewQuery(id123).Or(Cond{"id": 456})
		if !q.Test(M{"id": 123}) || !q.Test(M{"id": 456}) || q.Test(M{"id": 1}) {
			t.Error("or")
		}
	})
	t.Run("combines predicates under an AND logic", func(t *testing.T) {
		q := NewQuery(nil).Where(Cond{"id": 456}).And(Cond{"name": "John"})
		if !q.Test(M{"id": 456, "name": "John"}) || q.Test(M{"id": 123, "name": "John"}) || q.Test(M{"id": 456, "name": "Kate"}) {
			t.Error("and")
		}
	})
	t.Run("supports a predicate function against an array property", func(t *testing.T) {
		q := NewQuery(nil).Where(Cond{"petNames": func(v any) bool {
			for _, n := range v.([]any) {
				if n == "wolfy" {
					return true
				}
			}
			return false
		}})
		if !q.Test(M{"petNames": A{"wolfy"}}) || q.Test(M{"petNames": A{"rex"}}) || q.Test(M{"petNames": A{}}) {
			t.Error("array predicate")
		}
	})
	t.Run("supports a condition against an array of objects", func(t *testing.T) {
		q := NewQuery(nil).Where(Cond{"posts": Cond{"title": "First"}})
		if !q.Test(M{"posts": A{M{"title": "First"}}}) || q.Test(M{"posts": A{M{"title": "Second"}}}) {
			t.Error("array of objects")
		}
	})
}

func nameSchema() *zschema { return zObject(zf("id", zNumber()), zf("name", zString())) }

func gt(n float64) func(any) bool { return func(v any) bool { return num(v) > n } }

func TestQueryAnd(t *testing.T) {
	users := NewCollection(nameSchema())
	create(t, users, M{"id": 1, "name": "John"})
	create(t, users, M{"id": 2, "name": "Alice"})
	create(t, users, M{"id": 3, "name": "Bob"})
	expectEqual(t, first(t, users, Where(Cond{"id": gt(1)}).And(Cond{"name": "Bob"})), M{"id": 3, "name": "Bob"})
	q := NewQuery(nil)
	expectEqual(t, first(t, users, q.And(q.Where(Cond{"id": gt(1)}), q.Where(Cond{"name": "Bob"}))), M{"id": 3, "name": "Bob"})
}

func TestQueryOr(t *testing.T) {
	users := NewCollection(nameSchema())
	create(t, users, M{"id": 1, "name": "John"})
	create(t, users, M{"id": 2, "name": "Alice"})
	create(t, users, M{"id": 3, "name": "Bob"})
	want := A{M{"id": 2, "name": "Alice"}, M{"id": 3, "name": "Bob"}}
	expectEqual(t, many(t, users, Where(Cond{"id": gt(1)}).Or(Cond{"name": "Bob"})), want)
	q := NewQuery(nil)
	expectEqual(t, many(t, users, q.Or(q.Where(Cond{"id": gt(1)}), q.Where(Cond{"name": "Bob"}))), want)
}

func optionalNameSchema() *zschema {
	return zObject(zf("id", zNumber()), zf("name", zString().optional()))
}

func TestFindFirst(t *testing.T) {
	t.Run("returns undefined if no entry matched the query", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		expectUndefined(t, first(t, users, byID(1)))
		create(t, users, M{"id": 5, "name": "John"})
		expectUndefined(t, first(t, users, byID(1)))
	})
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		_, err := users.FindFirst(byID(1), Strict())
		expectError(t, err, `Failed to execute "findFirst" on collection: no record found matching the query`)
	})
	t.Run("returns the first record if called without any arguments", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		user := create(t, users, M{"id": 1})
		expectEqual(t, first(t, users, nil), user)
	})
	t.Run("queries by literal value", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		user := create(t, users, M{"id": 1})
		expectEqual(t, first(t, users, byID(1)), user)
	})
	t.Run("queries by multiple literal values", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		user := create(t, users, M{"id": 1, "name": "John"})
		expectEqual(t, first(t, users, Where(Cond{"id": 1, "name": "John"})), user)
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := NewCollection(idSchema())
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		expectEqual(t, first(t, users, NewQuery(func(u any) bool { return field(u, "id") == 4.0 })), M{"id": 4})
	})
	t.Run("queries by multiple literal values (AND)", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		user := create(t, users, M{"id": 1, "name": "John"})
		create(t, users, M{"id": 2, "name": "John"})
		expectEqual(t, first(t, users, byID(1).And(Cond{"name": "John"})), user)
	})
	t.Run("queries by multiple literal values (OR)", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		firstUser := create(t, users, M{"id": 1})
		secondUser := create(t, users, M{"id": 2, "name": "Alice"})
		expectEqual(t, first(t, users, byID(1).Or(Cond{"name": "Alice"})), firstUser, "Returns the first matching entry")
		expectEqual(t, first(t, users, byID(2).Or(Cond{"name": "Alice"})), secondUser, "Returns the closest matching entry")
	})
	t.Run("queries through nested objects", func(t *testing.T) {
		users := NewCollection(optionalNameSchema().extend(zf("address", zObject(zf("street", zString())))))
		user := create(t, users, M{"id": 1, "address": M{"street": "Main St"}})
		expectEqual(t, first(t, users, Where(Cond{"address": Cond{"street": "Main St"}})), user)
	})
	t.Run("queries through nested arrays", func(t *testing.T) {
		users := NewCollection(optionalNameSchema().extend(zf("settings", zObject(zf("favoriteNumbers", zArray(zNumber()))))))
		create(t, users, M{"id": 1, "settings": M{"favoriteNumbers": A{1, 2, 3}}})
		r := first(t, users, Where(Cond{"settings": Cond{"favoriteNumbers": func(v any) bool { return includes(v, 2.0) }}}))
		if r == nil {
			t.Error("not found")
		}
	})
	t.Run("queries through array models", func(t *testing.T) {
		numberList := NewCollection(zArray(zNumber()))
		create(t, numberList, A{1, 2, 3})
		create(t, numberList, A{4, 5, 6})
		expectEqual(t, first(t, numberList, Where(func(r *Record) bool { return includes(r.Value(), 2.0) })), A{1, 2, 3})
	})
	t.Run("queries by nullable properties", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("organizationId", zNumber().nullable())))
		create(t, users, M{"id": 1, "organizationId": nil})
		create(t, users, M{"id": 2, "organizationId": 5})
		create(t, users, M{"id": 3, "organizationId": nil})
		expectEqual(t, first(t, users, Where(Cond{"organizationId": nil})), M{"id": 1, "organizationId": nil})
		expectEqual(t, first(t, users, Where(Cond{"organizationId": func(v any) bool { return v != nil }})), M{"id": 2, "organizationId": 5})
	})
	t.Run("supports top-level record-based predicate via q.where", func(t *testing.T) {
		users := NewCollection(nameSchema())
		john := create(t, users, M{"id": 1, "name": "John"})
		create(t, users, M{"id": 2, "name": "Kate"})
		expectEqual(t, first(t, users, Where(func(u *Record) bool { return u.Get("id") == 1.0 })), john)
		expectUndefined(t, first(t, users, Where(func(u *Record) bool { return u.Get("id") == 123.0 })))
	})
}

func includes(v any, x any) bool {
	items, _ := arrayItems(v)
	for _, e := range items {
		if strictEqual(e, x) {
			return true
		}
	}
	return false
}

func TestFindMany(t *testing.T) {
	t.Run("returns an empty array if no entry matched the query", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		create(t, users, M{"id": 1, "name": "Alice"})
		expectEqual(t, many(t, users, Where(Cond{"name": "John"})), A{})
	})
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		_, err := users.FindMany(Where(Cond{"name": "John"}), Strict())
		expectError(t, err, `Failed to execute "findMany" on collection: no records found matching the query`)
	})
	t.Run("returns all records if called without any arguments", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		a := create(t, users, M{"id": 1})
		b := create(t, users, M{"id": 2})
		expectEqual(t, many(t, users, nil), []*Record{a, b})
	})
	t.Run("returns a single entry matching the query", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		create(t, users, M{"id": 1, "name": "John"})
		create(t, users, M{"id": 2, "name": "Alice"})
		expectEqual(t, many(t, users, Where(Cond{"name": "John"})), A{M{"id": 1, "name": "John"}})
	})
	t.Run("returns all entries matching the query", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		create(t, users, M{"id": 1, "name": "John"})
		create(t, users, M{"id": 2, "name": "Alice"})
		create(t, users, M{"id": 3, "name": "John"})
		expectEqual(t, many(t, users, Where(Cond{"name": "John"})), A{M{"id": 1, "name": "John"}, M{"id": 3, "name": "John"}})
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := NewCollection(idSchema())
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		expectEqual(t, many(t, users, NewQuery(func(u any) bool { return int(num(field(u, "id")))%2 == 0 })), A{M{"id": 2}, M{"id": 4}})
	})
	t.Run("returns all entries matching the query (OR)", func(t *testing.T) {
		users := NewCollection(optionalNameSchema())
		create(t, users, M{"id": 1, "name": "John"})
		create(t, users, M{"id": 2, "name": "Alice"})
		create(t, users, M{"id": 3, "name": "John"})
		expectEqual(t, many(t, users, byID(1).Or(Cond{"id": 3})), A{M{"id": 1, "name": "John"}, M{"id": 3, "name": "John"}})
		expectEqual(t, many(t, users, byID(999).Or(Cond{"id": gt(1)})), A{M{"id": 2, "name": "Alice"}, M{"id": 3, "name": "John"}})
	})
	t.Run("queries by nullable properties", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("organizationId", zNumber().nullable())))
		create(t, users, M{"id": 1, "organizationId": nil})
		create(t, users, M{"id": 2, "organizationId": 5})
		create(t, users, M{"id": 3, "organizationId": nil})
		expectEqual(t, many(t, users, Where(Cond{"organizationId": nil})), A{M{"id": 1, "organizationId": nil}, M{"id": 3, "organizationId": nil}})
		expectEqual(t, many(t, users, Where(Cond{"organizationId": func(v any) bool { return v != nil }})), A{M{"id": 2, "organizationId": 5}})
	})
	t.Run("supports top-level record-based predicate via q.where", func(t *testing.T) {
		users := NewCollection(nameSchema())
		john := create(t, users, M{"id": 1, "name": "John"})
		johnatan := create(t, users, M{"id": 2, "name": "Johnatan"})
		expectEqual(t, many(t, users, Where(func(u *Record) bool {
			s, _ := u.Get("name").(string)
			return len(s) >= 4 && s[:4] == "John"
		})), []*Record{john, johnatan})
		expectEqual(t, many(t, users, Where(func(u *Record) bool { return num(u.Get("id")) > 3 })), A{})
	})
}
