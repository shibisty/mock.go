package openai_test

import (
	"encoding/json"
	"fmt"
	"net/http"

	"mock"
	"mock/openapi"
	"mock/presets/openai"
)

func Example() {
	m, err := openai.New(openapi.Options{})
	if err != nil {
		panic(err)
	}
	srv := mock.NewServer(openai.Handlers(m)...) // https://api.openai.com/v1
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	req, _ := http.NewRequest("GET", "https://api.openai.com/v1/models", nil)
	req.Header.Set("Authorization", "Bearer sk-test")
	resp, err := srv.Client().Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var list struct{ Object string }
	_ = json.NewDecoder(resp.Body).Decode(&list)
	fmt.Println(resp.StatusCode, list.Object)
	// Output: 200 list
}
