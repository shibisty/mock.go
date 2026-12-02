package data

// Ports of tests/relations/{one-to-many,many-to-one,many-to-many,polymorphic}.test.ts and
// tests/regressions/348-nested-relations.test.ts.

import "testing"

// expectIDs checks a list of records by id ([expect.objectContaining({ id })]).
func expectIDs(t *testing.T, v any, want ...float64) {
	t.Helper()
	items, ok := v.([]any)
	if !ok || len(items) != len(want) {
		t.Errorf("expected records %v, got %s", want, show(plainOf(v)))
		return
	}
	for i, id := range want {
		expectID(t, items[i], id)
	}
}

func userPostSchemas() (*zschema, *zschema) {
	var userSchema, postSchema *zschema
	userSchema = zObject(zf("id", zNumber()), zf("posts", zLazy(func() *zschema { return zArray(postSchema) })))
	postSchema = zObject(zf("title", zString()), zf("author", zLazy(func() *zschema { return userSchema.optional() })))
	return userSchema, postSchema
}

// usersPosts makes users with many posts and, with author, posts with one author.
func usersPosts(t *testing.T, postsOpts []RelationOption, author bool, authorOpts ...RelationOption) (*Collection, *Collection) {
	us, ps := userPostSchemas()
	users := NewCollection(us)
	posts := NewCollection(ps)
	ok(t, users.DefineRelations(Many("posts", posts, postsOpts...)))
	if author {
		ok(t, posts.DefineRelations(One("author", users, authorOpts...)))
	}
	return users, posts
}

func titles(c *Collection) A {
	out := A{}
	for _, r := range c.All() {
		out = append(out, r.Get("title"))
	}
	return out
}

func TestOneToMany(t *testing.T) {
	t.Run("supports a one-to-many relation", func(t *testing.T) {
		users, posts := usersPosts(t, nil, false)
		firstUser := create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		secondUser := create(t, users, M{"id": 2, "posts": A{create(t, posts, M{"title": "Second"})}})
		expectEqual(t, firstUser.Get("posts.0"), M{"title": "First"})
		expectEqual(t, secondUser.Get("posts.0"), M{"title": "Second"})
		expectEqual(t, first(t, users, Where(Cond{"posts": Cond{"title": "First"}})), M{"id": 1, "posts": A{M{"title": "First"}}})
		expectEqual(t, first(t, users, Where(Cond{"posts": Cond{"title": "Second"}})), M{"id": 2, "posts": A{M{"title": "Second"}}})
	})
	t.Run("supports a two-way one-to-many relation", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true)
		{
			post := create(t, posts, M{"title": "First"})
			user := create(t, users, M{"id": 1, "posts": A{post}})
			expectEqual(t, post.Get("author"), user)
			found := first(t, posts, Where(Cond{"title": "First"}))
			if found.Get("title") != "First" || found.Get("author.id") != 1.0 {
				t.Errorf("found %s", found)
			}
			if _, isArr := found.Get("author.posts").([]any); !isArr {
				t.Error("author.posts is not an array")
			}
		}
		ok(t, users.Clear())
		ok(t, posts.Clear())
		{
			user := create(t, users, M{"id": 1, "posts": A{}})
			post := create(t, posts, M{"title": "First", "author": user})
			expectEqual(t, user.Get("posts"), A{post})
			found := first(t, users, byID(1))
			if found.Get("posts.0.title") != "First" || !IsRecord(found.Get("posts.0.author")) {
				t.Errorf("found %s", found)
			}
		}
	})
	t.Run("differentiates between ambiguous relations", func(t *testing.T) {
		var userSchema, postSchema *zschema
		userSchema = zObject(zf("id", zNumber()),
			zf("posts", zLazy(func() *zschema { return zArray(postSchema).optional() })),
			zf("reviews", zLazy(func() *zschema { return zArray(postSchema).optional() })))
		postSchema = zObject(zf("title", zString()),
			zf("author", zLazy(func() *zschema { return userSchema.optional() })),
			zf("reviewer", zLazy(func() *zschema { return userSchema.optional() })))
		users := NewCollection(userSchema)
		posts := NewCollection(postSchema)
		ok(t, users.DefineRelations(Many("posts", posts, Role("author")), Many("reviews", posts, Role("reviewer"))))
		ok(t, posts.DefineRelations(One("author", users, Role("author")), One("reviewer", users, Role("reviewer"))))
		post := create(t, posts, M{"title": "First"})
		firstUser := create(t, users, M{"id": 1, "posts": A{post}, "reviews": A{}})
		secondUser := create(t, users, M{"id": 2, "posts": A{}, "reviews": A{post}})
		titleOf := func(v any) any { items, _ := v.([]any); return len(items) == 1 && field(items[0], "title") == "First" }
		if titleOf(firstUser.Get("posts")) != true {
			t.Errorf("firstUser.posts %s", show(plainOf(firstUser.Get("posts"))))
		}
		expectEqual(t, firstUser.Get("reviews"), A{})
		expectEqual(t, secondUser.Get("posts"), A{})
		if titleOf(secondUser.Get("reviews")) != true {
			t.Errorf("secondUser.reviews %s", show(plainOf(secondUser.Get("reviews"))))
		}
	})
	t.Run("updates an inverse relation when the referenced record is created", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true)
		user := create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		create(t, posts, M{"title": "Second", "author": user})
		expectEqual(t, first(t, users, byID(1)), M{"id": 1, "posts": A{M{"title": "First", "author": user}, M{"title": "Second", "author": user}}})
	})
	t.Run("updates a one-to-many relation when the referenced record is updated", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true)
		user := create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		update(t, posts, Where(Cond{"title": "First"}), func(d *Draft) { d.Set("title", "Updated") })
		expectEqual(t, first(t, users, byID(1)), M{"id": 1, "posts": A{M{"title": "Updated", "author": user}}})
	})
	t.Run("updates a one-to-many relation when the relational property is reassigned to a new array", func(t *testing.T) {
		users, posts := usersPosts(t, nil, false)
		firstPost := create(t, posts, M{"title": "First"})
		user := create(t, users, M{"id": 1, "posts": A{firstPost}})
		secondPost := create(t, posts, M{"title": "Second"})
		updated := update(t, users, user, func(d *Draft) { d.Set("posts", append(d.Get("posts").([]any), secondPost)) })
		want := M{"id": 1, "posts": A{M{"title": "First"}, M{"title": "Second"}}}
		expectEqual(t, updated, want)
		expectEqual(t, first(t, users, byID(1)), want)
	})
	t.Run("updates a one-to-many relation when the relational property is mutated via push", func(t *testing.T) {
		users, posts := usersPosts(t, nil, false)
		firstPost := create(t, posts, M{"title": "First"})
		user := create(t, users, M{"id": 1, "posts": A{firstPost}})
		secondPost := create(t, posts, M{"title": "Second"})
		updated := update(t, users, user, func(d *Draft) { d.Push("posts", secondPost) })
		want := M{"id": 1, "posts": A{M{"title": "First"}, M{"title": "Second"}}}
		expectEqual(t, updated, want)
		expectEqual(t, first(t, users, byID(1)), want)
	})
	t.Run("updates a one-to-many relation when the referenced record is dissociated", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true)
		create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		updatedPost := update(t, posts, Where(Cond{"title": "First"}), func(d *Draft) {
			d.Set("author", create(t, users, M{"id": 2, "posts": A{}}))
		})
		want := M{"title": "First", "author": M{"id": 2, "posts": A{updatedPost}}}
		expectEqual(t, updatedPost, want, "Returns updated record")
		expectEqual(t, first(t, posts, Where(Cond{"title": "First"})), want, "Updates the owner record")
		expectEqual(t, first(t, users, byID(1)), M{"id": 1, "posts": A{}}, "Updates the foreign record")
	})
	t.Run("supports nullable one-to-many relations", func(t *testing.T) {
		_, ps := userPostSchemas()
		users := NewCollection(zObject(zf("id", zNumber()), zf("posts", ps.nullable())))
		posts := NewCollection(ps)
		ok(t, users.DefineRelations(Many("posts", posts)))
		user := create(t, users, M{"id": 1, "posts": nil})
		if v, defined := user.Lookup("posts"); !defined || v != nil {
			t.Errorf("posts %v", v)
		}
		expectEqual(t, first(t, users, Where(Cond{"posts": nil})), user)
	})
	t.Run("updates the relation when the owner record is deleted", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true)
		{
			post := create(t, posts, M{"title": "First"})
			user := create(t, users, M{"id": 1, "posts": A{post}})
			check[*Record](t)(posts.Delete(Where(Cond{"title": "First"})))
			expectEqual(t, user.Get("posts"), A{})
			expectEqual(t, posts.All(), A{})
			expectUndefined(t, first(t, posts, Where(Cond{"title": "First"})))
		}
		ok(t, users.Clear())
		ok(t, posts.Clear())
		{
			post := create(t, posts, M{"title": "First"})
			user := create(t, users, M{"id": 1, "posts": A{post}})
			check[*Record](t)(users.Delete(user))
			if _, defined := post.Lookup("author"); defined {
				t.Error("author is defined")
			}
			expectEqual(t, first(t, posts, Where(Cond{"title": "First"})), M{"title": "First", "author": undefined})
		}
	})
	t.Run("cascades foreign record deletion when the owner record is deleted", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true, OnDeleteCascade())
		post := create(t, posts, M{"title": "First"})
		user := create(t, users, M{"id": 1, "posts": A{post}})
		check[*Record](t)(users.Delete(user))
		expectEqual(t, posts.All(), A{})
		expectEqual(t, users.All(), A{})
	})
	t.Run("cascades foreign record deletion when clearing the entire collection", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true, OnDeleteCascade())
		post := create(t, posts, M{"title": "First"})
		create(t, users, M{"id": 1, "posts": A{post}})
		ok(t, users.Clear())
		expectEqual(t, posts.All(), A{})
		expectEqual(t, users.All(), A{})
	})
	t.Run("cascades foreign record deletion for every owner when clearing the entire collection", func(t *testing.T) {
		users, posts := usersPosts(t, nil, true, OnDeleteCascade())
		create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		create(t, users, M{"id": 2, "posts": A{create(t, posts, M{"title": "Second"})}})
		ok(t, users.Clear())
		expectEqual(t, posts.All(), A{})
		expectEqual(t, users.All(), A{})
	})
	t.Run("supports unique one-to-many relations", func(t *testing.T) {
		users, posts := usersPosts(t, []RelationOption{Unique()}, true)
		post := create(t, posts, M{"title": "First"})
		user := create(t, users, M{"id": 1, "posts": A{post}})
		expectEqual(t, user, M{"id": 1, "posts": A{post}})
		expectEqual(t, post.Get("author"), user)
		expectEqual(t, first(t, users, Where(Cond{"posts": Cond{"title": post.Get("title")}})), user)
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": user.Get("id")}})), post)
		updatedPost := update(t, posts, post, func(d *Draft) { d.Set("title", "Updated") })
		expectEqual(t, user, M{"id": 1, "posts": A{updatedPost}})
		expectEqual(t, post.Get("author"), user)
		expectEqual(t, first(t, users, Where(Cond{"posts": Cond{"title": updatedPost.Get("title")}})), user)
		expectEqual(t, first(t, posts, Where(Cond{"author": Cond{"id": user.Get("id")}})), updatedPost)
	})
	t.Run("errors when creating a unique relation with already associated foreign records", func(t *testing.T) {
		{
			users, posts := usersPosts(t, []RelationOption{Unique()}, true)
			post := create(t, posts, M{"title": "First"})
			create(t, users, M{"id": 1, "posts": A{post}})
			_, err := users.Create(M{"id": 2, "posts": A{post}})
			expectError(t, err, `Failed to create a unique relation at "posts": the foreign record is already associated with another owner`)
		}
		{
			users, posts := usersPosts(t, nil, true, Unique())
			user := create(t, users, M{"id": 1, "posts": A{}})
			create(t, posts, M{"title": "First", "author": user})
			_, err := posts.Create(M{"title": "Second", "author": user})
			expectError(t, err, `Failed to create a unique relation at "author": the foreign record is already associated with another owner`)
		}
	})
	t.Run("scopes a nested one-to-many relation update to the targeted record", func(t *testing.T) {
		users, posts := usersPosts(t, nil, false)
		firstUser := create(t, users, M{"id": 1, "posts": A{create(t, posts, M{"title": "First"})}})
		create(t, users, M{"id": 2, "posts": A{create(t, posts, M{"title": "Second"})}})
		update(t, users, firstUser, func(d *Draft) { d.Set("posts.0.title", "Updated") })
		expectEqual(t, titles(posts), A{"Updated", "Second"})
	})
	t.Run("creates a self referencing one-to-many relation", func(t *testing.T) {
		users := selfUsers(t, true)
		child := create(t, users, M{"id": 1})
		parent := create(t, users, M{"id": 2, "children": A{child}})
		expectIDs(t, parent.Get("children"), 1)
		expectUndefined(t, parent.Get("parent"))
		expectEqual(t, child.Get("children"), A{})
		expectID(t, child.Get("parent"), 2)
	})
	t.Run("updates a self referencing one-to-many relation", func(t *testing.T) {
		users := selfUsers(t, true)
		childOne := create(t, users, M{"id": 1})
		childTwo := create(t, users, M{"id": 2})
		parent := create(t, users, M{"id": 3, "children": A{childOne}})
		update(t, users, parent, func(d *Draft) { d.Set("children", A{childTwo}) })
		expectIDs(t, parent.Get("children"), 2)
		expectUndefined(t, childOne.Get("parent"))
		expectID(t, childTwo.Get("parent"), 3)
	})
}

func TestManyToOne(t *testing.T) {
	setup := func(t *testing.T) (*Collection, *Collection) {
		users := NewCollection(zObject(zf("id", zNumber())))
		posts := NewCollection(zObject(zf("title", zString()), zf("author", zObject(zf("id", zNumber())).optional())))
		ok(t, posts.DefineRelations(One("author", users)))
		return users, posts
	}
	t.Run("supports many-to-one relations", func(t *testing.T) {
		users, posts := setup(t)
		user := create(t, users, M{"id": 1})
		firstPost := create(t, posts, M{"title": "First", "author": user})
		secondPost := create(t, posts, M{"title": "Second", "author": user})
		expectEqual(t, firstPost.Get("author"), user)
		expectEqual(t, secondPost.Get("author"), user)
		expectEqual(t, first(t, posts, Where(Cond{"title": "First"})), M{"title": "First", "author": M{"id": 1}})
		expectEqual(t, first(t, posts, Where(Cond{"title": "Second"})), M{"title": "Second", "author": M{"id": 1}})
	})
	t.Run("scopes a many-to-one relation update to the targeted record", func(t *testing.T) {
		users, posts := setup(t)
		userOne := create(t, users, M{"id": 1})
		userTwo := create(t, users, M{"id": 2})
		firstPost := create(t, posts, M{"title": "First", "author": userOne})
		create(t, posts, M{"title": "Second", "author": userTwo})
		update(t, posts, firstPost, func(d *Draft) { d.Set("author", userTwo) })
		update(t, posts, firstPost, func(d *Draft) { d.Set("author", userOne) })
		expectEqual(t, posts.All(), A{M{"title": "First", "author": M{"id": 1}}, M{"title": "Second", "author": M{"id": 2}}})
	})
	t.Run("updates a many-to-one relation to a foreign record already associated with another owner", func(t *testing.T) {
		languageSchema := zObject(zf("code", zString()))
		languages := NewCollection(languageSchema)
		users := NewCollection(zObject(zf("name", zString()), zf("language", languageSchema)))
		ok(t, users.DefineRelations(One("language", languages)))
		langPt := create(t, languages, M{"code": "pt"})
		langEn := create(t, languages, M{"code": "en"})
		userOne := create(t, users, M{"name": "John", "language": langPt})
		create(t, users, M{"name": "Kate", "language": langEn})
		update(t, users, userOne, func(d *Draft) { d.Set("language", langEn) })
		expectEqual(t, users.All(), A{M{"name": "John", "language": M{"code": "en"}}, M{"name": "Kate", "language": M{"code": "en"}}})
	})
	t.Run("scopes nested updates to the updated owner's foreign record", func(t *testing.T) {
		countries := NewCollection(countrySchema())
		users := NewCollection(zObject(zf("name", zString()), zf("country", countrySchema())))
		ok(t, users.DefineRelations(One("country", countries)))
		us := create(t, countries, M{"code": "us"})
		ca := create(t, countries, M{"code": "ca"})
		userOne := create(t, users, M{"name": "John", "country": us})
		create(t, users, M{"name": "Kate", "country": ca})
		update(t, users, userOne, func(d *Draft) { d.Set("country.code", "uk") })
		expectEqual(t, countries.All(), A{M{"code": "uk"}, M{"code": "ca"}})
	})
	t.Run("creates a self referencing many-to-one relation", func(t *testing.T) {
		users := selfUsers(t, true)
		parent := create(t, users, M{"id": 2})
		child := create(t, users, M{"id": 1, "parent": parent})
		expectIDs(t, parent.Get("children"), 1)
		expectUndefined(t, parent.Get("parent"))
		expectEqual(t, child.Get("children"), A{})
		expectID(t, child.Get("parent"), 2)
	})
	t.Run("updates a self referencing many-to-one relation", func(t *testing.T) {
		users := selfUsers(t, true)
		parentOne := create(t, users, M{"id": 1})
		parentTwo := create(t, users, M{"id": 2})
		child := create(t, users, M{"id": 3, "parent": parentOne})
		update(t, users, child, func(d *Draft) { d.Set("parent", parentTwo) })
		expectID(t, child.Get("parent"), 2)
		expectEqual(t, parentOne.Get("children"), A{})
		expectIDs(t, parentTwo.Get("children"), 3)
	})
}

func TestManyToMany(t *testing.T) {
	setup := func(t *testing.T) (*Collection, *Collection) {
		var userSchema, postSchema *zschema
		userSchema = zObject(zf("id", zNumber()), zf("posts", zLazy(func() *zschema { return zArray(postSchema) })))
		postSchema = zObject(zf("title", zString()), zf("authors", zLazy(func() *zschema { return zArray(userSchema).optional() })))
		users := NewCollection(userSchema)
		posts := NewCollection(postSchema)
		ok(t, users.DefineRelations(Many("posts", posts)))
		ok(t, posts.DefineRelations(Many("authors", users)))
		return users, posts
	}
	t.Run("supports a many-to-many relation", func(t *testing.T) {
		users, posts := setup(t)
		firstPost := create(t, posts, M{"title": "First"})
		secondPost := create(t, posts, M{"title": "Second"})
		firstUser := create(t, users, M{"id": 1, "posts": A{firstPost, secondPost}})
		secondUser := create(t, users, M{"id": 2, "posts": A{firstPost, secondPost}})
		want := A{M{"title": "First", "authors": A{firstUser, secondUser}}, M{"title": "Second", "authors": A{firstUser, secondUser}}}
		expectEqual(t, firstUser.Get("posts"), want)
		expectEqual(t, secondUser.Get("posts"), want)
	})
	t.Run("respects updates of foreign records", func(t *testing.T) {
		users, posts := setup(t)
		firstPost := create(t, posts, M{"title": "First"})
		secondPost := create(t, posts, M{"title": "Second"})
		firstUser := create(t, users, M{"id": 1, "posts": A{firstPost, secondPost}})
		secondUser := create(t, users, M{"id": 2, "posts": A{firstPost, secondPost}})
		update(t, posts, Where(Cond{"title": "First"}), func(d *Draft) { d.Set("title", "Updated") })
		want := M{"title": "Updated", "authors": A{firstUser, secondUser}}
		expectEqual(t, firstUser.Get("posts.0"), want, "Updates references to foreign records")
		expectEqual(t, secondUser.Get("posts.0"), want, "Updates references to foreign records")
		updatedSecondUser := update(t, users, byID(2), func(d *Draft) { d.Set("id", 20) })
		expectEqual(t, firstPost.Get("authors"), A{firstUser, updatedSecondUser})
		expectEqual(t, secondPost.Get("authors"), A{firstUser, updatedSecondUser})
	})
	t.Run("scopes a nested many-to-many relation update to the targeted record", func(t *testing.T) {
		users, posts := setup(t)
		firstPost := create(t, posts, M{"title": "First"})
		secondPost := create(t, posts, M{"title": "Second"})
		firstUser := create(t, users, M{"id": 1, "posts": A{firstPost}})
		create(t, users, M{"id": 2, "posts": A{secondPost}})
		update(t, users, firstUser, func(d *Draft) { d.Set("posts.0.title", "Updated") })
		expectEqual(t, titles(posts), A{"Updated", "Second"})
	})
	hierarchy := func(t *testing.T) *Collection {
		var userSchema *zschema
		userSchema = zObject(zf("id", zNumber()),
			zf("children", zLazy(func() *zschema { return zArray(userSchema).optional() })),
			zf("parents", zLazy(func() *zschema { return zArray(userSchema).optional() })))
		users := NewCollection(userSchema)
		ok(t, users.DefineRelations(Many("children", users, Role("hierarchy")), Many("parents", users, Role("hierarchy"))))
		return users
	}
	t.Run("creates a self referencing many-to-many relation", func(t *testing.T) {
		users := hierarchy(t)
		{
			childOne := create(t, users, M{"id": 1})
			parentOne := create(t, users, M{"id": 2, "children": A{childOne}})
			expectIDs(t, parentOne.Get("children"), 1)
			expectEqual(t, parentOne.Get("parents"), A{})
			expectEqual(t, childOne.Get("children"), A{})
			expectIDs(t, childOne.Get("parents"), 2)
		}
		{
			parentTwo := create(t, users, M{"id": 3})
			childTwo := create(t, users, M{"id": 4, "parents": A{parentTwo}})
			expectIDs(t, parentTwo.Get("children"), 4)
			expectEqual(t, parentTwo.Get("parents"), A{})
			expectEqual(t, childTwo.Get("children"), A{})
			expectIDs(t, childTwo.Get("parents"), 3)
		}
	})
	t.Run("updates a self referencing many-to-many relation", func(t *testing.T) {
		users := hierarchy(t)
		childOne := create(t, users, M{"id": 1})
		childTwo := create(t, users, M{"id": 2})
		parent := create(t, users, M{"id": 3, "children": A{childOne}})
		update(t, users, parent, func(d *Draft) { d.Set("children", A{childTwo}) })
		expectIDs(t, parent.Get("children"), 2)
		expectEqual(t, parent.Get("parents"), A{})
		expectEqual(t, childOne.Get("parents"), A{})
		expectIDs(t, childTwo.Get("parents"), 3)
	})
	t.Run("resolves a cyclic self referencing many-to-many relation", func(t *testing.T) {
		users := hierarchy(t)
		alice := create(t, users, M{"id": 1})
		bob := create(t, users, M{"id": 2, "parents": A{alice}})
		update(t, users, alice, func(d *Draft) { d.Set("parents", A{bob}) })
		expectIDs(t, alice.Get("parents"), 2)
		expectIDs(t, alice.Get("children"), 2)
		expectIDs(t, bob.Get("parents"), 1)
		expectIDs(t, bob.Get("children"), 1)
	})
	followers := func(t *testing.T) (*Collection, *Collection, *Record, *Record) {
		var userSchema *zschema
		userSchema = zObject(zf("id", zNumber()), zf("followedBy", zLazy(func() *zschema { return zArray(userSchema) })))
		articleSchema := zObject(zf("id", zNumber()), zf("favouritedBy", zArray(userSchema)))
		users := NewCollection(userSchema)
		articles := NewCollection(articleSchema)
		ok(t, users.DefineRelations(Many("followedBy", users)))
		ok(t, articles.DefineRelations(Many("favouritedBy", users)))
		john := create(t, users, M{"id": 1, "followedBy": A{}})
		jane := create(t, users, M{"id": 2, "followedBy": A{}})
		update(t, users, john, func(d *Draft) { d.Push("followedBy", jane) })
		update(t, users, jane, func(d *Draft) { d.Push("followedBy", john) })
		return users, articles, john, jane
	}
	t.Run("removes a foreign record that has a cyclic self referencing relation", func(t *testing.T) {
		_, articles, john, jane := followers(t)
		article := create(t, articles, M{"id": 1, "favouritedBy": A{jane}})
		update(t, articles, article, func(d *Draft) { d.Splice("favouritedBy", 0, 1) })
		expectEqual(t, article.Get("favouritedBy"), A{})
		expectIDs(t, john.Get("followedBy"), 2)
		expectIDs(t, jane.Get("followedBy"), 1)
	})
	t.Run("replaces foreign records that have a cyclic self referencing relation", func(t *testing.T) {
		_, articles, john, jane := followers(t)
		article := create(t, articles, M{"id": 1, "favouritedBy": A{jane}})
		update(t, articles, article, func(d *Draft) { d.Set("favouritedBy", A{john}) })
		expectIDs(t, article.Get("favouritedBy"), 1)
		expectIDs(t, john.Get("followedBy"), 2)
		expectIDs(t, jane.Get("followedBy"), 1)
	})
}

func TestPolymorphic(t *testing.T) {
	var imageSchema, videoSchema, postSchema *zschema
	imageSchema = zObject(zf("src", zString()), zf("post", zLazy(func() *zschema { return postSchema.optional() })))
	videoSchema = zObject(zf("url", zString()), zf("post", zLazy(func() *zschema { return postSchema.optional() })))
	postSchema = zObject(zf("title", zString()), zf("attachments", zLazy(func() *zschema { return zArray(zUnion(imageSchema, videoSchema)) })))
	posts := NewCollection(postSchema)
	images := NewCollection(imageSchema)
	videos := NewCollection(videoSchema)
	ok(t, posts.DefineRelations(Many("attachments", []*Collection{images, videos})))
	ok(t, images.DefineRelations(One("post", posts)))
	ok(t, videos.DefineRelations(One("post", posts)))
	post := create(t, posts, M{"title": "First", "attachments": A{
		create(t, images, M{"src": "image1.png"}),
		create(t, videos, M{"url": "video1.mp4"}),
	}})
	expectEqual(t, post.Get("attachments"), A{M{"src": "image1.png", "post": post}, M{"url": "video1.mp4", "post": post}})
	expectEqual(t, first(t, images, Where(Cond{"post": Cond{"title": "First"}})), M{"src": "image1.png", "post": post})
	expectEqual(t, first(t, videos, Where(Cond{"post": Cond{"title": "First"}})), M{"url": "video1.mp4", "post": post})
}

func TestRegression348NestedRelations(t *testing.T) {
	contactSchema := zObject(zf("email", zEmail()))
	userSchema := zObject(zf("id", zNumber()), zf("contact", contactSchema))
	postSchema := zObject(zf("title", zString()), zf("author", userSchema))
	contacts := NewCollection(contactSchema)
	users := NewCollection(userSchema)
	posts := NewCollection(postSchema)
	ok(t, users.DefineRelations(One("contact", contacts)))
	ok(t, posts.DefineRelations(One("author", users)))
	contact := create(t, contacts, M{"email": "john@example.com"})
	expectEqual(t, contact, M{"email": "john@example.com"})
	user := create(t, users, M{"id": 1, "contact": contact})
	expectEqual(t, user, M{"id": 1, "contact": M{"email": "john@example.com"}})
	post := create(t, posts, M{"title": "First", "author": user})
	expectEqual(t, post, M{"title": "First", "author": M{"id": 1, "contact": M{"email": "john@example.com"}}})
}
