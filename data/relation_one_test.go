package data

// Port of tests/relations/one-to-one.test.ts.

import (
	"errors"
	"testing"
)

func countrySchema() *zschema { return zObject(zf("code", zString())) }

func oneToOne(t *testing.T) (*Collection, *Collection) {
	users := NewCollection(zObject(zf("id", zNumber()), zf("country", countrySchema())))
	countries := NewCollection(countrySchema())
	ok(t, users.DefineRelations(One("country", countries)))
	return users, countries
}

func expectRelationError(t *testing.T, err error, code RelationErrorCode, message string, path string, owner *Collection, foreign *Collection, opts RelationOptions) {
	t.Helper()
	var re *RelationError
	if !errors.As(err, &re) {
		t.Fatalf("expected a RelationError, got %v", err)
	}
	if re.Code != code || re.Message != message {
		t.Errorf("got %s %q", re.Code, re.Message)
	}
	d := re.Details
	if pathString(stringPath(d.Path)) != path || d.OwnerCollection != owner || len(d.ForeignCollections) != 1 || d.ForeignCollections[0] != foreign || d.Options != opts {
		t.Errorf("details %+v", d)
	}
}

func expectID(t *testing.T, v any, id float64) {
	t.Helper()
	r, isRec := v.(*Record)
	if !isRec || r.Get("id") != id {
		t.Errorf("expected a record with id %v, got %s", id, show(plainOf(v)))
	}
}

func selfUsers(t *testing.T, many bool) *Collection {
	var userSchema *zschema
	if many {
		userSchema = zObject(zf("id", zNumber()),
			zf("children", zLazy(func() *zschema { return zArray(userSchema).optional() })),
			zf("parent", zLazy(func() *zschema { return userSchema.optional() })))
	} else {
		userSchema = zObject(zf("id", zNumber()),
			zf("child", zLazy(func() *zschema { return userSchema.optional() })),
			zf("parent", zLazy(func() *zschema { return userSchema.optional() })))
	}
	users := NewCollection(userSchema)
	if many {
		ok(t, users.DefineRelations(Many("children", users, Role("hierarchy")), One("parent", users, Role("hierarchy"))))
	} else {
		ok(t, users.DefineRelations(One("child", users, Role("hierarchy")), One("parent", users, Role("hierarchy"))))
	}
	return users
}

func TestOneToOne(t *testing.T) {
	t.Run("supports a one-to-one relation", func(t *testing.T) {
		users, countries := oneToOne(t)
		user := create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		expectEqual(t, user.Get("country"), M{"code": "us"})
		expectEqual(t, first(t, users, Where(Cond{"country": Cond{"code": "us"}})), user)
	})
	t.Run("supports one-to-one relations in array models", func(t *testing.T) {
		lists := NewCollection(zArray(zObject(zf("id", zNumber()), zf("country", countrySchema()))))
		countries := NewCollection(countrySchema())
		ok(t, lists.DefineRelations(One("country", countries)))
		list := create(t, lists, A{M{"id": 1, "country": create(t, countries, M{"code": "us"})}})
		expectEqual(t, list, A{M{"id": 1, "country": M{"code": "us"}}})
		expectEqual(t, first(t, lists, Where(Cond{"country": Cond{"code": "us"}})), list)
	})
	t.Run("updates a one-to-one relation with another record", func(t *testing.T) {
		users, countries := oneToOne(t)
		create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		updated := update(t, users, byID(1), func(d *Draft) { d.Set("country", create(t, countries, M{"code": "ca"})) })
		expectEqual(t, updated, M{"id": 1, "country": M{"code": "ca"}})
		expectEqual(t, first(t, users, Where(Cond{"country": Cond{"code": "ca"}})), updated)
		expectUndefined(t, first(t, users, Where(Cond{"country": Cond{"code": "us"}})))
	})
	t.Run("updates relational value when the referenced record is updated", func(t *testing.T) {
		users, countries := oneToOne(t)
		create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		updated := update(t, countries, Where(Cond{"code": "us"}), func(d *Draft) { d.Set("code", "ca") })
		expectEqual(t, updated, M{"code": "ca"})
		expectEqual(t, first(t, users, Where(Cond{"country": Cond{"code": "ca"}})), M{"id": 1, "country": M{"code": "ca"}})
		expectUndefined(t, first(t, users, Where(Cond{"country": Cond{"code": "us"}})))
	})
	t.Run("supports nested one-to-one relations", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("address", zObject(zf("country", countrySchema())))))
		countries := NewCollection(countrySchema())
		ok(t, users.DefineRelations(One("address.country", countries)))
		user := create(t, users, M{"id": 1, "address": M{"country": create(t, countries, M{"code": "us"})}})
		expectEqual(t, user.Get("address.country"), M{"code": "us"})
		expectEqual(t, first(t, users, Where(Cond{"address": Cond{"country": Cond{"code": "us"}}})), user)
	})
	t.Run("supports nullable one-to-one relations", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("country", countrySchema().nullable())))
		countries := NewCollection(countrySchema())
		ok(t, users.DefineRelations(One("country", countries)))
		user := create(t, users, M{"id": 1, "country": nil})
		if v, defined := user.Lookup("country"); !defined || v != nil {
			t.Errorf("country %v", v)
		}
		expectEqual(t, first(t, users, Where(Cond{"country": nil})), user)
	})
	t.Run("updates the relation when the referenced record is deleted", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("country", countrySchema().optional())))
		countries := NewCollection(countrySchema())
		ok(t, users.DefineRelations(One("country", countries)))
		user := create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		check[*Record](t)(countries.Delete(Where(Cond{"code": "us"})))
		if _, defined := user.Lookup("country"); defined {
			t.Error("country is defined")
		}
		expectUndefined(t, first(t, users, Where(Cond{"country": Cond{"code": "us"}})))
	})
	t.Run("applies relation to records created before the relation is defined", func(t *testing.T) {
		users := NewCollection(zObject(zf("id", zNumber()), zf("country", countrySchema().optional())))
		countries := NewCollection(countrySchema())
		user := create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		ok(t, users.DefineRelations(One("country", countries)))
		expectEqual(t, user.Get("country"), M{"code": "us"})
		if !IsRecord(user.Get("country")) {
			t.Error("country is not a record")
		}
		update(t, countries, Where(Cond{"code": "us"}), func(d *Draft) { d.Set("code", "uk") })
		expectEqual(t, user.Get("country"), M{"code": "uk"})
		expectEqual(t, first(t, users, Where(Cond{"country": Cond{"code": "uk"}})), M{"id": 1, "country": M{"code": "uk"}})
	})

	userSchema := func() *zschema { return zObject(zf("id", zNumber())) }
	postSchema := func() *zschema { return zObject(zf("title", zString()), zf("author", userSchema())) }
	oneWay := func(t *testing.T) (*Collection, *Collection) {
		users := NewCollection(userSchema())
		posts := NewCollection(postSchema())
		ok(t, posts.DefineRelations(One("author", users, Unique())))
		return users, posts
	}
	t.Run("supports creating unique one-way one-to-one relations", func(t *testing.T) {
		users, posts := oneWay(t)
		user := create(t, users, M{"id": 1})
		post := create(t, posts, M{"title": "First", "author": user})
		expectEqual(t, post.Get("author"), user)
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": user.Get("id")}})), post)
		updatedUser := update(t, users, user, func(d *Draft) { d.Set("id", 2) })
		expectEqual(t, post.Get("author"), updatedUser)
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": updatedUser.Get("id")}})), post)
		anotherUser := create(t, users, M{"id": 5})
		expectEqual(t, update(t, posts, post, func(d *Draft) { d.Set("author", anotherUser) }), M{"title": "First", "author": anotherUser}, "Updates the unique relational property")
	})
	t.Run("supports updating unique one-way one-to-one relations", func(t *testing.T) {
		users, posts := oneWay(t)
		user := create(t, users, M{"id": 1})
		post := create(t, posts, M{"title": "First", "author": user})
		expectEqual(t, post.Get("author"), user)
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": user.Get("id")}})), post)
		anotherUser := create(t, users, M{"id": 5})
		expectEqual(t, update(t, posts, post, func(d *Draft) { d.Set("author", anotherUser) }), M{"title": "First", "author": anotherUser})
	})
	t.Run("errors when creating a unique one-way relation referencing a taken foreign record", func(t *testing.T) {
		users, posts := oneWay(t)
		user := create(t, users, M{"id": 1})
		create(t, posts, M{"title": "First", "author": user})
		_, err := posts.Create(M{"title": "Second", "author": user})
		expectRelationError(t, err, ForbiddenUniqueCreate, `Failed to create a unique relation at "author": the foreign record is already associated with another owner`, "author", posts, users, RelationOptions{Unique: true})
	})
	t.Run("errors when updating a unique one-way relation referencing a taken foreign record", func(t *testing.T) {
		users, posts := oneWay(t)
		firstUser := create(t, users, M{"id": 1})
		secondUser := create(t, users, M{"id": 2})
		create(t, posts, M{"title": "First", "author": firstUser})
		create(t, posts, M{"title": "Second", "author": secondUser})
		_, err := posts.Update(Where(Cond{"title": "Second"}), func(d *Draft) { d.Set("author", firstUser) })
		expectRelationError(t, err, ForbiddenUniqueUpdate, `Failed to update a unique relation at "author": the foreign record is already associated with another owner`, "author", posts, users, RelationOptions{Unique: true})
	})

	twoWay := func(t *testing.T, optionalPost bool) (*Collection, *Collection) {
		var userSchema, postSchema *zschema
		userSchema = zObject(zf("id", zNumber()), zf("favoritePost", zLazy(func() *zschema {
			if optionalPost {
				return postSchema.optional()
			}
			return postSchema
		})))
		postSchema = zObject(zf("title", zString()), zf("author", zLazy(func() *zschema { return userSchema.optional() })))
		users := NewCollection(userSchema)
		posts := NewCollection(postSchema)
		ok(t, users.DefineRelations(One("favoritePost", posts, Unique())))
		ok(t, posts.DefineRelations(One("author", users, Unique())))
		return users, posts
	}
	t.Run("supports creating unique two-way one-to-one relations", func(t *testing.T) {
		users, posts := twoWay(t, false)
		user := create(t, users, M{"id": 1, "favoritePost": create(t, posts, M{"title": "First"})})
		expectEqual(t, user.Get("favoritePost"), M{"title": "First", "author": user})
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": 1}})), M{"title": "First", "author": user})
	})
	t.Run("errors when creating a unique two-way relation referencing a taken foreign record", func(t *testing.T) {
		users, posts := twoWay(t, true)
		user := create(t, users, M{"id": 1, "favoritePost": create(t, posts, M{"title": "First"})})
		_, err := users.Create(M{"id": 2, "favoritePost": user.Get("favoritePost")})
		expectRelationError(t, err, ForbiddenUniqueCreate, `Failed to create a unique relation at "favoritePost": the foreign record is already associated with another owner`, "favoritePost", users, posts, RelationOptions{Unique: true})
		_, err = posts.Create(M{"title": "Second", "author": user})
		expectRelationError(t, err, ForbiddenUniqueCreate, `Failed to create a unique relation at "author": the foreign record is already associated with another owner`, "author", posts, users, RelationOptions{Unique: true})
	})
	t.Run("errors when updating a unique two-way relation referencing a taken foreign record", func(t *testing.T) {
		users, posts := twoWay(t, false)
		firstUser := create(t, users, M{"id": 1, "favoritePost": create(t, posts, M{"title": "First"})})
		secondUser := create(t, users, M{"id": 2, "favoritePost": create(t, posts, M{"title": "Second"})})
		_, err := users.Update(secondUser, func(d *Draft) { d.Set("favoritePost", firstUser.Get("favoritePost")) })
		expectRelationError(t, err, ForbiddenUniqueUpdate, `Failed to update a unique relation at "favoritePost": the foreign record is already associated with another owner`, "favoritePost", users, posts, RelationOptions{Unique: true})
		_, err = posts.Update(Where(Cond{"author": Cond{"id": 2}}), func(d *Draft) { d.Set("author", firstUser) })
		expectRelationError(t, err, ForbiddenUniqueUpdate, `Failed to update a unique relation at "author": the foreign record is already associated with another owner`, "author", posts, users, RelationOptions{Unique: true})
	})
	t.Run("scopes a one-to-one relation update to the targeted record", func(t *testing.T) {
		users, countries := oneToOne(t)
		create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		create(t, users, M{"id": 2, "country": create(t, countries, M{"code": "ca"})})
		update(t, users, byID(1), func(d *Draft) { d.Set("country", create(t, countries, M{"code": "uk"})) })
		expectEqual(t, users.All(), A{M{"id": 1, "country": M{"code": "uk"}}, M{"id": 2, "country": M{"code": "ca"}}})
	})
	t.Run("scopes a nested one-to-one relation update to the targeted record", func(t *testing.T) {
		users, countries := oneToOne(t)
		create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		create(t, users, M{"id": 2, "country": create(t, countries, M{"code": "ca"})})
		update(t, users, byID(1), func(d *Draft) { d.Set("country.code", "uk") })
		expectEqual(t, countries.All(), A{M{"code": "uk"}, M{"code": "ca"}})
	})
	t.Run("removes relation listeners when the owner record is deleted", func(t *testing.T) {
		users, countries := oneToOne(t)
		total := func() int {
			return countries.Hooks.ListenerCount("create") + countries.Hooks.ListenerCount("delete") +
				users.Hooks.ListenerCount("update") + users.Hooks.ListenerCount("delete")
		}
		baseline := total()
		user := create(t, users, M{"id": 1, "country": create(t, countries, M{"code": "us"})})
		if total() <= baseline {
			t.Error("Attaches relation listeners when the owner record is created")
		}
		check[*Record](t)(users.Delete(user))
		if total() != baseline {
			t.Errorf("Detaches relation listeners when the owner record is deleted: %d, want %d", total(), baseline)
		}
	})
	t.Run("creates a self referencing one-to-one relation", func(t *testing.T) {
		users := selfUsers(t, false)
		parent := create(t, users, M{"id": 2})
		child := create(t, users, M{"id": 1, "parent": parent})
		expectID(t, parent.Get("child"), 1)
		expectUndefined(t, parent.Get("parent"))
		expectUndefined(t, child.Get("child"))
		expectID(t, child.Get("parent"), 2)
	})
	t.Run("updates a self referencing one-to-one relation", func(t *testing.T) {
		users := selfUsers(t, false)
		parentOne := create(t, users, M{"id": 1})
		parentTwo := create(t, users, M{"id": 2})
		child := create(t, users, M{"id": 3, "parent": parentOne})
		update(t, users, child, func(d *Draft) { d.Set("parent", parentTwo) })
		expectID(t, child.Get("parent"), 2)
		expectUndefined(t, parentOne.Get("child"))
		expectID(t, parentTwo.Get("child"), 3)
	})
	t.Run("resolves a cyclic self referencing one-to-one relation", func(t *testing.T) {
		users := selfUsers(t, false)
		alice := create(t, users, M{"id": 1})
		bob := create(t, users, M{"id": 2, "parent": alice})
		update(t, users, alice, func(d *Draft) { d.Set("parent", bob) })
		expectID(t, alice.Get("parent"), 2)
		expectID(t, bob.Get("parent"), 1)
		expectID(t, alice.Get("parent.parent"), 1)
	})
}
