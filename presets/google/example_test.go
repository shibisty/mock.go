package google_test

import (
	"encoding/json"
	"fmt"
	"net/http"

	"mock"
	"mock/presets/google"
)

func Example() {
	gmail, err := google.New("gmail:v1", google.Options{})
	if err != nil {
		panic(err)
	}
	srv := mock.NewServer(gmail.Handlers()...) // https://gmail.googleapis.com
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	resp, err := srv.Client().Get("https://gmail.googleapis.com/gmail/v1/users/me/profile?prettyPrint=false")
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var e struct{ Error struct{ Status string } }
	_ = json.NewDecoder(resp.Body).Decode(&e)
	fmt.Println(resp.StatusCode, e.Error.Status) // no credentials

	req, _ := http.NewRequest("GET", "https://gmail.googleapis.com/gmail/v1/users/me/profile", nil)
	req.Header.Set("Authorization", "Bearer ya29.test")
	resp, err = srv.Client().Do(req)
	if err != nil {
		panic(err)
	}
	resp.Body.Close()
	fmt.Println(resp.StatusCode)
	// Output:
	// 401 UNAUTHENTICATED
	// 200
}

func ExampleNewSignIn() {
	signin := google.NewSignIn(google.SignInOptions{})
	srv := mock.NewServer(signin.Handlers()...) // accounts.google.com, oauth2.googleapis.com ...
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	token := signin.AccessToken(google.DefaultUser, "client-id.apps.googleusercontent.com", []string{"openid", "email"})
	req, _ := http.NewRequest("GET", google.UserinfoEndpoint, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var info struct {
		Email         string
		EmailVerified bool `json:"email_verified"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&info)
	fmt.Println(resp.StatusCode, info.Email, info.EmailVerified)
	// Output: 200 test.user@gmail.com true
}
