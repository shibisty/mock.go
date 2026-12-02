package postman_test

import (
	"fmt"
	"io"
	"net/http/httptest"

	"mock/postman"
)

// A collection's saved examples, answered as a Postman mock server answers them.
func ExampleNewPostmanMock() {
	c, err := postman.Parse([]byte(`{
		"info": {"name": "Users"},
		"item": [{
			"name": "Get user",
			"request": {"method": "GET", "url": "{{baseUrl}}/users/{{userId}}"},
			"response": [
				{"name": "Found", "code": 200, "body": "{\"id\": \"{{userId}}\"}",
				 "header": [{"key": "Content-Type", "value": "application/json"}]},
				{"name": "Missing", "code": 404, "body": "{\"error\": \"not found\"}"}
			]
		}],
		"variable": [{"key": "baseUrl", "value": "https://api.example.com"}]
	}`))
	if err != nil {
		panic(err)
	}
	m, err := postman.NewPostmanMock(c, postman.MockOptions{})
	if err != nil {
		panic(err)
	}
	for _, code := range []string{"", "404"} {
		req := httptest.NewRequest("GET", "/users/42", nil)
		if code != "" {
			req.Header.Set("x-mock-response-code", code)
		}
		rec := httptest.NewRecorder()
		m.ServeHTTP(rec, req)
		body, _ := io.ReadAll(rec.Body)
		fmt.Println(rec.Code, string(body))
	}
	// Output:
	// 200 {"id": "42"}
	// 404 {"error": "not found"}
}

// An OpenAPI document converted to a collection, as Postman imports it.
func ExampleFromOpenAPI() {
	c, err := postman.FromOpenAPI([]byte(`
openapi: 3.0.0
info: {title: Pets, version: "1"}
servers: [{url: "https://pets.example.com/v1"}]
paths:
  /pets:
    get:
      summary: List pets
      responses:
        "200": {description: The pets}
`), postman.ConvertOptions{Seed: "docs"})
	if err != nil {
		panic(err)
	}
	fmt.Println(c.Name(), c.Variables())
	// Output:
	// Pets [{baseUrl https://pets.example.com/v1}]
}
