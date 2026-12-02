package data_test

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"

	"mock"
	"mock/data"
)

// A stateful REST mock: what POST creates, GET returns.
func Example() {
	schema, _ := data.JSONSchema(`{
		"type": "object",
		"required": ["id", "title"],
		"properties": {"id": {"type": "integer"}, "title": {"type": "string"}}
	}`)
	posts := data.NewCollection(schema)
	var mu sync.Mutex // handlers run concurrently; collections are not safe for that

	srv := mock.NewServer(
		mock.Post("https://api.example.com/posts", func(c *mock.Context) *mock.Response {
			var body map[string]any
			if err := json.NewDecoder(c.Request.Body).Decode(&body); err != nil {
				return mock.JSON(map[string]string{"error": "invalid JSON"}, mock.Init{Status: 400})
			}
			mu.Lock()
			defer mu.Unlock()
			body["id"] = posts.Count() + 1
			post, err := posts.Create(body)
			if err != nil {
				return mock.JSON(map[string]string{"error": err.Error()}, mock.Init{Status: 422})
			}
			return mock.JSON(post, mock.Init{Status: 201})
		}),
		mock.Get("https://api.example.com/posts/:id", func(c *mock.Context) *mock.Response {
			mu.Lock()
			defer mu.Unlock()
			var id float64
			fmt.Sscan(c.Param("id"), &id)
			post, _ := posts.FindFirst(data.Where(data.Cond{"id": id}))
			if post == nil {
				return mock.JSON(map[string]string{"error": "not found"}, mock.Init{Status: 404})
			}
			return mock.JSON(post)
		}),
	)
	_ = srv.Listen()
	defer srv.Close()

	resp, _ := srv.Client().Post("https://api.example.com/posts", "application/json", strings.NewReader(`{"title":"Hello"}`))
	body, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.StatusCode, string(body))

	resp, _ = srv.Client().Get("https://api.example.com/posts/1")
	body, _ = io.ReadAll(resp.Body)
	fmt.Println(resp.StatusCode, string(body))
	// Output:
	// 201 {"id":1,"title":"Hello"}
	// 200 {"id":1,"title":"Hello"}
}

func ExampleCollection_DefineRelations() {
	users := data.NewCollection(nil)
	posts := data.NewCollection(nil)
	_ = users.DefineRelations(data.Many("posts", posts))
	_ = posts.DefineRelations(data.One("author", users))

	first, _ := posts.Create(map[string]any{"title": "First"})
	john, _ := users.Create(map[string]any{"name": "John", "posts": []any{first}})

	// The inverse relation is kept up to date.
	author := first.Get("author").(*data.Record)
	fmt.Println(author.Get("name"), author.PrimaryKey() == john.PrimaryKey())

	_, _ = posts.Update(first, func(d *data.Draft) { d.Set("title", "Updated") })
	fmt.Println(john.Get("posts.0.title"))
	// Output:
	// John true
	// Updated
}
