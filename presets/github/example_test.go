package github_test

import (
	"encoding/json"
	"fmt"
	"net/http"

	"mock"
	"mock/presets/github"
)

func Example() {
	fixtures, err := github.Fixtures("get-repository")
	if err != nil {
		panic(err)
	}
	m := github.NewMock(fixtures, nil)
	srv := mock.NewServer(m.Handlers()...) // https://api.github.com
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	// The recorded request: its headers must match.
	req, _ := http.NewRequest("GET", "https://api.github.com/repos/octokit-fixture-org/hello-world", nil)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("Authorization", "token 0000000000000000000000000000000000000001")
	resp, err := srv.Client().Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var repo struct {
		FullName string `json:"full_name"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&repo)
	fmt.Println(resp.StatusCode, repo.FullName, m.Done())
	// Output: 200 octokit-fixture-org/hello-world <nil>
}
