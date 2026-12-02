package data

// Ports of tests/{update,update-many,create-derived-property}.test.ts.

import (
	"fmt"
	"strings"
	"testing"
)

func setUpper(path string) UpdateFunc {
	return func(d *Draft) { d.Set(path, strings.ToUpper(d.Get(path).(string))) }
}

func TestUpdate(t *testing.T) {
	schema := nameSchema
	t.Run("returns undefined if updating a non-matching record", func(t *testing.T) {
		users := NewCollection(schema())
		create(t, users, M{"id": 1, "name": "John"})
		expectUndefined(t, update(t, users, Where(Cond{"name": "Katelyn"}), func(d *Draft) { d.Set("name", "Kate") }))
		expectUndefined(t, first(t, users, Where(Cond{"name": "Kate"})))
	})
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(schema())
		_, err := users.Update(byID(123), func(d *Draft) { d.Set("name", "Kate") }, Strict())
		expectError(t, err, `Failed to execute "update" on collection: no record found matching the query`)
	})
	t.Run("updates a matching record", func(t *testing.T) {
		users := NewCollection(schema())
		create(t, users, M{"id": 1, "name": "John"})
		updated := update(t, users, Where(Cond{"name": "John"}), func(d *Draft) { d.Set("name", "Johnatan") })
		expectEqual(t, updated, M{"id": 1, "name": "Johnatan"}, "Returns the updated user")
		expectEqual(t, first(t, users, Where(Cond{"name": "Johnatan"})), updated, "Updates the user in the collection")
		expectUndefined(t, first(t, users, Where(Cond{"name": "John"})))
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := NewCollection(idSchema())
		createMany(t, users, 5, func(i int) any { return M{"id": i + 1} })
		expectEqual(t, update(t, users, NewQuery(func(u any) bool { return field(u, "id") == 3.0 }), func(d *Draft) {
			d.Set("id", num(d.Get("id"))+123)
		}), M{"id": 126})
	})
	t.Run("supports a function as the root-level data argument", func(t *testing.T) {
		users := NewCollection(schema())
		create(t, users, M{"id": 1, "name": "John"})
		updated := update(t, users, Where(Cond{"name": "John"}), func(d *Draft) {
			d.Set("name", fmt.Sprintf("%s%v", strings.ToUpper(d.Get("name").(string)), d.Get("id")))
		})
		expectEqual(t, updated, M{"id": 1, "name": "JOHN1"}, "Returns the updated user")
		expectEqual(t, first(t, users, Where(Cond{"name": "JOHN1"})), updated)
	})
	t.Run("supports a function as the next value of a nested key", func(t *testing.T) {
		users := NewCollection(schema().extend(zf("address", zObject(zf("city", zString())))))
		create(t, users, M{"id": 1, "name": "John", "address": M{"city": "New York"}})
		updated := update(t, users, Where(Cond{"name": "John"}), setUpper("address.city"))
		expectEqual(t, updated, M{"id": 1, "name": "John", "address": M{"city": "NEW YORK"}}, "Returns the updated user")
		expectEqual(t, first(t, users, Where(Cond{"address": Cond{"city": "NEW YORK"}})), updated)
	})
	t.Run("supports deleting an item from an array as an update", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("numbers", zArray(zNumber()))))
		create(t, users, M{"id": 1, "numbers": A{1, 2, 3}})
		expectEqual(t, update(t, users, byID(1), func(d *Draft) { d.Splice("numbers", 1, 1) }), M{"id": 1, "numbers": A{1, 3}})
		expectEqual(t, first(t, users, byID(1)), M{"id": 1, "numbers": A{1, 3}})
	})
	t.Run("re-applies the schema on updates", func(t *testing.T) {
		users := NewCollection(schema().extend(zf("email", zEmail().optional())).transform(func(v any) any {
			o := v.(*Object)
			o.Set("email", strings.ToLower(o.Value("name").(string))+"@mail.com")
			return o
		}))
		create(t, users, M{"id": 1, "name": "John"})
		updated := update(t, users, byID(1), func(d *Draft) { d.Set("name", "Johnatan") })
		expectEqual(t, updated, M{"id": 1, "name": "Johnatan", "email": "johnatan@mail.com"})
		expectEqual(t, first(t, users, Where(Cond{"email": "johnatan@mail.com"})), updated)
	})
	t.Run("updates a root-level array", func(t *testing.T) {
		friends := NewCollection(zArray(zObject(zf("name", zString()))))
		list := create(t, friends, A{M{"name": "John"}, M{"name": "Kate"}})
		expectEqual(t, update(t, friends, list, func(d *Draft) { d.Push("", M{"name": "Alice"}) }),
			A{M{"name": "John"}, M{"name": "Kate"}, M{"name": "Alice"}})
		expectEqual(t, friends.All(), A{A{M{"name": "John"}, M{"name": "Kate"}, M{"name": "Alice"}}})
		expectEqual(t, update(t, friends, list, func(d *Draft) { d.Splice("", 1, 1) }),
			A{M{"name": "John"}, M{"name": "Alice"}})
		expectEqual(t, friends.All(), A{A{M{"name": "John"}, M{"name": "Alice"}}})
	})
	t.Run("updates a particular item in a nested array", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("numbers", zArray(zNumber()))))
		user := create(t, users, M{"id": 1, "numbers": A{1, 2, 3}})
		expectEqual(t, update(t, users, user, func(d *Draft) { d.Set("numbers.1", 500) }), M{"id": 1, "numbers": A{1, 500, 3}})
	})
}

func startsWithJohn(v any) bool { s, _ := v.(string); return strings.HasPrefix(s, "John") }

func TestUpdateMany(t *testing.T) {
	johns := Where(Cond{"name": startsWithJohn})
	u := func(id int, name string) M { return M{"id": id, "name": name} }
	seed := func(t *testing.T) *Collection {
		users := NewCollection(nameSchema())
		create(t, users, u(1, "John"))
		create(t, users, u(2, "Alice"))
		create(t, users, u(3, "Johnatan"))
		return users
	}
	t.Run("errors on empty results in a strict mode", func(t *testing.T) {
		users := NewCollection(nameSchema())
		_, err := users.UpdateMany(byID(123), func(d *Draft) { d.Set("name", "Kate") }, Strict())
		expectError(t, err, `Failed to execute "updateMany" on collection: no records found matching the query`)
	})
	t.Run("updates all records matching the query", func(t *testing.T) {
		users := seed(t)
		expectEqual(t, updateMany(t, users, johns, setUpper("name")), A{u(1, "JOHN"), u(3, "JOHNATAN")}, "Returns the updated records")
		expectEqual(t, users.All(), A{u(1, "JOHN"), u(2, "Alice"), u(3, "JOHNATAN")}, "Updates records in the store")
	})
	t.Run("supports a query instance as the predicate", func(t *testing.T) {
		users := tenUsers(t, 5)
		expectEqual(t, updateMany(t, users, NewQuery(func(u any) bool { return int(num(field(u, "id")))%2 == 0 }), func(d *Draft) {
			d.Set("id", num(d.Get("id"))+123)
		}), ids(125, 127))
	})
	t.Run("supports a function as the root-level data argument", func(t *testing.T) {
		users := seed(t)
		fn := func(d *Draft) {
			d.Set("name", fmt.Sprintf("%s%v", strings.ToUpper(d.Get("name").(string)), d.Get("id")))
		}
		expectEqual(t, updateMany(t, users, johns, fn), A{u(1, "JOHN1"), u(3, "JOHNATAN3")})
		expectEqual(t, users.All(), A{u(1, "JOHN1"), u(2, "Alice"), u(3, "JOHNATAN3")})
	})
	t.Run("supports updating nested arrays", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("numbers", zArray(zNumber()))))
		create(t, users, M{"id": 1, "numbers": A{}})
		create(t, users, M{"id": 2, "numbers": A{}})
		want := A{M{"id": 1, "numbers": A{1}}, M{"id": 2, "numbers": A{1}}}
		expectEqual(t, updateMany(t, users, Where(Cond{"numbers": func(v any) bool { return len(v.([]any)) == 0 }}), func(d *Draft) { d.Push("numbers", 1) }), want)
		expectEqual(t, many(t, users, Where(Cond{"numbers": func(v any) bool { return includes(v, 1.0) }})), want)
	})
	t.Run("orders updated records by the given criteria", func(t *testing.T) {
		users := seed(t)
		expectEqual(t, updateMany(t, users, johns, setUpper("name"), OrderBy("id", Desc)), A{u(3, "JOHNATAN"), u(1, "JOHN")})
		expectEqual(t, users.All(), A{u(1, "JOHN"), u(2, "Alice"), u(3, "JOHNATAN")})
	})
	t.Run("re-applies the schema on updates", func(t *testing.T) {
		users := NewCollection(nameSchema().extend(zf("email", zEmail().optional())).transform(func(v any) any {
			o := v.(*Object)
			o.Set("email", strings.ToLower(o.Value("name").(string))+"@mail.com")
			return o
		}))
		create(t, users, u(1, "John"))
		create(t, users, u(2, "Alice"))
		create(t, users, u(3, "Johnatan"))
		e := func(id int, name string) M {
			return M{"id": id, "name": name, "email": strings.ToLower(name) + "@mail.com"}
		}
		expectEqual(t, updateMany(t, users, johns, func(d *Draft) { d.Set("name", "Joey") }), A{e(1, "Joey"), e(3, "Joey")})
		expectEqual(t, users.All(), A{e(1, "Joey"), e(2, "Alice"), e(3, "Joey")})
	})
	t.Run("respects the pagination options", func(t *testing.T) {
		users := NewCollection(nameSchema())
		createMany(t, users, 4, func(i int) any { return u(i+1, "John") })
		expectEqual(t, updateMany(t, users, Where(Cond{"name": "John"}), func(d *Draft) { d.Set("name", "Kate") }, OrderBy("id", Desc), Skip(1), Take(2)),
			A{u(3, "Kate"), u(2, "Kate")})
		expectEqual(t, users.All(), A{u(1, "John"), u(2, "Kate"), u(3, "Kate"), u(4, "John")})
	})
}

func TestCreateDerivedProperty(t *testing.T) {
	users := NewCollection(zObject(zf("firstName", zString()), zf("lastName", zString()), zf("email", zEmail().optional())).transform(func(v any) any {
		o := v.(*Object)
		o.Set("email", strings.ToLower(o.Value("firstName").(string))+"."+strings.ToLower(o.Value("lastName").(string))+"@email.com")
		return o
	}))
	expectEqual(t, create(t, users, M{"firstName": "John", "lastName": "Doe"}), M{"firstName": "John", "lastName": "Doe", "email": "john.doe@email.com"})
}
