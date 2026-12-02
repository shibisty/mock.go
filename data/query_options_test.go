package data

// Ports of tests/{nullable,pagination-offset,pagination-cursor,sort,delete-many}.test.ts.

import (
	"fmt"
	"strings"
	"testing"
)

func TestNullable(t *testing.T) {
	t.Run("supports null as initial value for nullable properties", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber().nullable())))
		expectEqual(t, create(t, users, M{"id": nil}), M{"id": nil})
	})
	t.Run("supports searching by nullable properties", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("name", zString().nullable())))
		create(t, users, M{"id": 1, "name": nil})
		create(t, users, M{"id": 2, "name": "John"})
		create(t, users, M{"id": 3, "name": "Kate"})
		create(t, users, M{"id": 4, "name": nil})
		notNull := Cond{"name": func(v any) bool { return v != nil }}
		expectEqual(t, first(t, users, Where(Cond{"name": nil})), M{"id": 1, "name": nil})
		expectEqual(t, first(t, users, Where(notNull)), M{"id": 2, "name": "John"})
		expectEqual(t, many(t, users, Where(Cond{"name": nil})), A{M{"id": 1, "name": nil}, M{"id": 4, "name": nil}})
		expectEqual(t, many(t, users, Where(notNull)), A{M{"id": 2, "name": "John"}, M{"id": 3, "name": "Kate"}})
	})
	t.Run("supports updating nullable properties", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber().nullable())))
		create(t, users, M{"id": nil})
		expectEqual(t, update(t, users, Where(Cond{"id": nil}), func(d *Draft) { d.Set("id", 123) }), M{"id": 123})
		expectEqual(t, first(t, users, byID(123)), M{"id": 123})
	})
	t.Run("supports nullable one-to-one relation", func(t *testing.T) {
		countrySchema := zObject(zf("code", zString()))
		users := NewCollection(zObject(zf("id", zNumber()), zf("country", countrySchema.nullable())))
		countries := NewCollection(countrySchema)
		expectEqual(t, create(t, users, M{"id": 1, "country": nil}), M{"id": 1, "country": nil}, "Supports null as initial value for nullable relations")
		expectEqual(t, update(t, users, Where(Cond{"country": nil}), func(d *Draft) {
			d.Set("country", create(t, countries, M{"code": "uk"}))
		}), M{"id": 1, "country": M{"code": "uk"}}, "Supports updating a nullable relation to a value")
		expectEqual(t, update(t, users, Where(Cond{"country": Cond{"code": "uk"}}), func(d *Draft) {
			d.Set("country", nil)
		}), M{"id": 1, "country": nil}, "Supports updating a nullable relation to null")
	})
	t.Run("supports nullable one-to-many relation", func(t *testing.T) {
		postSchema := zObject(zf("title", zString()))
		users := NewCollection(zObject(zf("id", zNumber()), zf("posts", zArray(postSchema).nullable())))
		posts := NewCollection(postSchema)
		expectEqual(t, create(t, users, M{"id": 1, "posts": nil}), M{"id": 1, "posts": nil}, "Supports null as initial value for nullable relations")
		expectEqual(t, update(t, users, Where(Cond{"posts": nil}), func(d *Draft) {
			d.Set("posts", A{create(t, posts, M{"title": "First"})})
		}), M{"id": 1, "posts": A{M{"title": "First"}}}, "Supports updating a nullable relation to a value")
		expectEqual(t, update(t, users, Where(Cond{"posts": Cond{"title": "First"}}), func(d *Draft) {
			d.Set("posts", nil)
		}), M{"id": 1, "posts": nil}, "Supports updating a nullable relation to null")
	})
}

func ids(ns ...int) A {
	out := A{}
	for _, n := range ns {
		out = append(out, M{"id": n})
	}
	return out
}

func tenUsers(t *testing.T, n int) *Collection {
	users := NewCollection(idSchema())
	createMany(t, users, n, func(i int) any { return M{"id": i + 1} })
	return users
}

func TestPaginationOffset(t *testing.T) {
	over2 := Where(Cond{"id": gt(2)})
	t.Run("ignores takes for non-matching queries", func(t *testing.T) {
		users := NewCollection(idSchema())
		expectEqual(t, many(t, users, byID(5000), Take(3)), A{}, "Supports non-matching queries")
	})
	t.Run("returns the take number of results", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Take(3)), ids(1, 2, 3), "Supports match-all queries")
		expectEqual(t, many(t, users, over2, Take(3)), ids(3, 4, 5), "Supports matching queries")
	})
	t.Run("returns the find results as-is if they are fewer than the take value", func(t *testing.T) {
		users := tenUsers(t, 3)
		expectEqual(t, many(t, users, nil, Take(10)), ids(1, 2, 3))
		expectEqual(t, many(t, users, byID(2), Take(10)), ids(2))
	})
	t.Run("skips the provided number of results", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Skip(5), Take(3)), ids(6, 7, 8))
		expectEqual(t, many(t, users, over2, Skip(1), Take(1)), ids(4))
		expectEqual(t, many(t, users, byID(5000), Skip(1), Take(3)), A{})
	})
	t.Run("treats skip as slice if take was not provided", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Skip(7)), ids(8, 9, 10))
		expectEqual(t, many(t, users, over2, Skip(5)), ids(8, 9, 10))
	})
	t.Run("returns an empty array if all the results were skipped", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Skip(10), Take(3)), A{})
		expectEqual(t, many(t, users, over2, Skip(8), Take(1)), A{})
	})
	t.Run("throws if providing an invalid value for skip", func(t *testing.T) {
		users := tenUsers(t, 10)
		_, err := users.FindMany(nil, Skip(-1))
		expectError(t, err, `Failed to query the collection: expected the "skip" pagination option to be a number larger or equal to 0 but got -1`)
	})
	t.Run("supports negative values for take", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Take(-3)), ids(10, 9, 8), "Returns the last n results if skip is not provided")
		expectEqual(t, many(t, users, nil, Skip(3), Take(-3)), ids(7, 6, 5))
		expectEqual(t, many(t, users, over2, Take(-3)), ids(10, 9, 8), "Does not loop the results")
		expectEqual(t, many(t, users, over2, Skip(3), Take(-3)), ids(7, 6, 5))
	})
	t.Run("returns an empty array if take is 0", func(t *testing.T) {
		users := tenUsers(t, 5)
		expectEqual(t, many(t, users, nil, Take(0)), A{})
		expectEqual(t, many(t, users, nil, Skip(2), Take(0)), A{})
	})
	t.Run("paginates over the sorted results", func(t *testing.T) {
		users := tenUsers(t, 5)
		desc := OrderBy("id", Desc)
		expectEqual(t, many(t, users, nil, desc, Take(2)), ids(5, 4))
		expectEqual(t, many(t, users, nil, desc, Skip(2), Take(2)), ids(3, 2))
		expectEqual(t, many(t, users, nil, desc, Take(-2)), ids(2, 1), "Takes the last n sorted results")
	})
}

func TestPaginationCursor(t *testing.T) {
	over2 := Where(Cond{"id": gt(2)})
	t.Run("returns an empty array if the cursor points at a deleted record", func(t *testing.T) {
		users := tenUsers(t, 5)
		cursor := first(t, users, byID(5))
		check[*Record](t)(users.Delete(cursor))
		expectEqual(t, many(t, users, nil, Cursor(cursor)), A{})
	})
	t.Run("returns all the matching records after the cursor", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Cursor(first(t, users, byID(7)))), ids(7, 8, 9, 10))
	})
	t.Run("returns the take number of results after the cursor", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Cursor(first(t, users, byID(7))), Take(3)), ids(7, 8, 9))
	})
	t.Run("supports skipping the cursor", func(t *testing.T) {
		users := tenUsers(t, 10)
		expectEqual(t, many(t, users, nil, Cursor(first(t, users, byID(7))), Skip(1), Take(3)), ids(8, 9, 10))
	})
	t.Run("supports negative values for take", func(t *testing.T) {
		users := tenUsers(t, 10)
		cursor := first(t, users, byID(10))
		expectEqual(t, many(t, users, nil, Cursor(cursor), Take(-3)), ids(10, 9, 8))
		expectEqual(t, many(t, users, nil, Cursor(cursor), Skip(1), Take(-3)), ids(9, 8, 7), "Supports skipping the cursor")
		expectEqual(t, many(t, users, over2, Cursor(first(t, users, byID(8))), Take(-3)), ids(8, 7, 6))
		expectEqual(t, many(t, users, over2, Cursor(first(t, users, byID(8))), Skip(1), Take(-3)), ids(7, 6, 5))
		expectEqual(t, many(t, users, over2, Cursor(first(t, users, byID(3))), Take(-3)), ids(3))
		expectEqual(t, many(t, users, over2, Cursor(first(t, users, byID(2))), Take(-3)), A{})
	})
	t.Run("paginates over the sorted results", func(t *testing.T) {
		users := tenUsers(t, 5)
		expectEqual(t, many(t, users, nil, OrderBy("id", Desc), Cursor(first(t, users, byID(3))), Take(2)), ids(3, 2))
	})
}

func hasO(v any) bool { s, _ := v.(string); return strings.Contains(s, "o") }

func TestSort(t *testing.T) {
	seed := func(t *testing.T, c *Collection) {
		create(t, c, M{"id": 1, "name": "John"})
		create(t, c, M{"id": 2, "name": "Alice"})
		create(t, c, M{"id": 3, "name": "Bob"})
	}
	withO := Where(Cond{"name": hasO})
	u := func(id int, name string) M { return M{"id": id, "name": name} }
	t.Run("sorts the results by a single key (asc)", func(t *testing.T) {
		users := NewCollection(nameSchema())
		seed(t, users)
		expectEqual(t, many(t, users, nil, OrderBy("name", Asc)), A{u(2, "Alice"), u(3, "Bob"), u(1, "John")})
		expectEqual(t, many(t, users, withO, OrderBy("name", Asc)), A{u(3, "Bob"), u(1, "John")})
	})
	t.Run("sorts the results by a single key (desc)", func(t *testing.T) {
		users := NewCollection(nameSchema())
		seed(t, users)
		expectEqual(t, many(t, users, nil, OrderBy("name", Desc)), A{u(1, "John"), u(3, "Bob"), u(2, "Alice")})
		expectEqual(t, many(t, users, withO, OrderBy("name", Desc)), A{u(1, "John"), u(3, "Bob")})
	})
	t.Run("sorts the results by multiple keys (mixed)", func(t *testing.T) {
		users := NewCollection(nameSchema())
		seed(t, users)
		create(t, users, u(4, "Bob"))
		opts := []Option{OrderBy("name", Asc), OrderBy("id", Desc)}
		expectEqual(t, many(t, users, nil, opts...), A{u(2, "Alice"), u(4, "Bob"), u(3, "Bob"), u(1, "John")})
		expectEqual(t, many(t, users, withO, opts...), A{u(4, "Bob"), u(3, "Bob"), u(1, "John")})
	})
	t.Run("sorts the results by a nested key", func(t *testing.T) {
		users := NewCollection(nameSchema().extend(zf("address", zObject(zf("street", zString())))))
		a := func(id int, name, street string) M { return M{"id": id, "name": name, "address": M{"street": street}} }
		create(t, users, a(1, "John", "C"))
		create(t, users, a(2, "Alice", "A"))
		create(t, users, a(3, "Bob", "B"))
		expectEqual(t, many(t, users, nil, OrderBy("address.street", Asc)), A{a(2, "Alice", "A"), a(3, "Bob", "B"), a(1, "John", "C")})
		expectEqual(t, many(t, users, withO, OrderBy("address.street", Asc)), A{a(3, "Bob", "B"), a(1, "John", "C")})
	})
	t.Run("sorts the results by a list of sort criteria", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("name", zString()), zf("age", zNumber())))
		a := func(id int, name string, age int) M { return M{"id": id, "name": name, "age": age} }
		create(t, users, a(1, "John", 32))
		create(t, users, a(2, "Alice", 24))
		create(t, users, a(3, "Bob", 41))
		create(t, users, a(4, "Alice", 41))
		expectEqual(t, many(t, users, nil, OrderBy("age", Asc), OrderBy("name", Desc)), A{a(2, "Alice", 24), a(1, "John", 32), a(3, "Bob", 41), a(4, "Alice", 41)})
	})
	t.Run("sorts by a relational property", func(t *testing.T) {
		var userSchema, postSchema *zschema
		userSchema = zObject(zf("id", zNumber()), zf("name", zString()), zf("posts", zLazy(func() *zschema { return zArray(postSchema) })))
		postSchema = zObject(zf("id", zNumber()), zf("title", zString()), zf("author", zLazy(func() *zschema { return userSchema.optional() })))
		users := NewCollection(userSchema)
		posts := NewCollection(postSchema)
		ok(t, users.DefineRelations(Many("posts", posts)))
		ok(t, posts.DefineRelations(One("author", users, Unique())))
		post := func(i int) any { return M{"id": i, "title": fmt.Sprintf("Post %d", i)} }
		john := create(t, users, M{"id": 1, "name": "John", "posts": createMany(t, posts, 2, func(i int) any { return post(i + 1) })})
		alice := create(t, users, M{"id": 2, "name": "Alice", "posts": createMany(t, posts, 2, func(i int) any { return post(i + 3) })})
		p := func(i int, author *Record) M { return M{"id": i, "title": fmt.Sprintf("Post %d", i), "author": author} }
		expectEqual(t, many(t, posts, nil, OrderBy("author.name", Asc)), A{p(3, alice), p(4, alice), p(1, john), p(2, john)})
	})
}

func TestDeleteMany(t *testing.T) {
	between := Where(Cond{"id": func(v any) bool { return num(v) > 1 && num(v) < 4 }})
	t.Run("returns an empty array if no record matches the query", func(t *testing.T) {
		users := NewCollection(idSchema())
		create(t, users, M{"id": 1})
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(Where(Cond{"id": gt(1)}))), A{})
	})
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(idSchema())
		_, err := users.DeleteMany(byID(123), Strict())
		expectError(t, err, `Failed to execute "deleteMany" on collection: no records found matching the query`)
	})
	t.Run("deletes all matching records", func(t *testing.T) {
		users := tenUsers(t, 4)
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(between)), ids(2, 3))
		expectEqual(t, users.All(), ids(1, 4))
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := tenUsers(t, 5)
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(NewQuery(func(u any) bool { return int(num(field(u, "id")))%2 == 0 }))), ids(2, 4))
		expectEqual(t, users.All(), ids(1, 3, 5))
	})
	t.Run("sorts the deleted records by given criteria", func(t *testing.T) {
		users := NewCollection(idSchema().extend(zf("name", zString())))
		u := func(id int, name string) M { return M{"id": id, "name": name} }
		create(t, users, u(1, "John"))
		create(t, users, u(2, "Sarah"))
		create(t, users, u(3, "Alice"))
		create(t, users, u(4, "Bob"))
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(between, OrderBy("name", Asc))), A{u(3, "Alice"), u(2, "Sarah")})
		expectEqual(t, users.All(), A{u(1, "John"), u(4, "Bob")})
	})
	t.Run("respects the pagination options", func(t *testing.T) {
		users := tenUsers(t, 5)
		positive := Where(Cond{"id": gt(0)})
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(positive, Take(1))), ids(1))
		expectEqual(t, users.All(), ids(2, 3, 4, 5))
		expectEqual(t, check[[]*Record](t)(users.DeleteMany(positive, OrderBy("id", Desc), Skip(1), Take(2))), ids(4, 3))
		expectEqual(t, users.All(), ids(2, 5))
	})
}
