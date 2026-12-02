package mock_test

import (
	"fmt"
	"io"
	"strings"

	"mock"
)

func Example() {
	srv := mock.NewServer(
		mock.Get("https://api.example.com/user/:id", func(c *mock.Context) *mock.Response {
			return mock.JSON(map[string]string{"id": c.Param("id"), "name": "John"})
		}),
	)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	resp, err := srv.Client().Get("https://api.example.com/user/42")
	if err != nil {
		panic(err)
	}
	body, _ := io.ReadAll(resp.Body)
	fmt.Println(resp.Status, resp.Header.Get("Content-Type"), string(body))
	// Output: 200 OK application/json {"id":"42","name":"John"}
}

func ExampleServer_Use() {
	srv := mock.NewServer(mock.Get("https://api.example.com/status", func(*mock.Context) *mock.Response {
		return mock.Text("ok")
	}))
	_ = srv.Listen()
	defer srv.Close()

	// A runtime override takes priority until ResetHandlers.
	srv.Use(mock.Get("https://api.example.com/status", func(*mock.Context) *mock.Response {
		return mock.Text("maintenance", mock.Init{Status: 503})
	}, mock.Once()))

	for i := 0; i < 2; i++ {
		resp, _ := srv.Client().Get("https://api.example.com/status")
		body, _ := io.ReadAll(resp.Body)
		fmt.Println(resp.StatusCode, string(body))
	}
	// Output:
	// 503 maintenance
	// 200 ok
}

func ExampleGet_generator() {
	srv := mock.NewServer(mock.Get("https://api.example.com/job", func(c *mock.Context, yield func(*mock.Response) bool) *mock.Response {
		for _, state := range []string{"queued", "running"} {
			if !yield(mock.JSON(map[string]string{"state": state})) {
				return nil
			}
		}
		return mock.JSON(map[string]string{"state": "done"})
	}))
	_ = srv.Listen()
	defer srv.Close()

	for i := 0; i < 4; i++ {
		resp, _ := srv.Client().Get("https://api.example.com/job")
		body, _ := io.ReadAll(resp.Body)
		fmt.Println(string(body))
	}
	// Output:
	// {"state":"queued"}
	// {"state":"running"}
	// {"state":"done"}
	// {"state":"done"}
}

func ExampleGraphQL() {
	api := mock.GraphQL("https://api.example.com/graphql")
	srv := mock.NewServer(
		api.Query("GetUser", func(c *mock.Context) *mock.Response {
			id := c.GraphQL.Variables["id"]
			return mock.JSON(map[string]any{"data": map[string]any{"user": map[string]any{"id": id, "name": "John"}}})
		}),
	)
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	body := `{"query":"query GetUser($id: ID!) { user(id: $id) { id name } }","variables":{"id":"42"}}`
	resp, err := srv.Client().Post("https://api.example.com/graphql", "application/json", strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	fmt.Println(string(data))
	// Output: {"data":{"user":{"id":"42","name":"John"}}}
}
