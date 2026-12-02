package stripe_test

import (
	"encoding/json"
	"fmt"
	"net/http"

	"mock"
	"mock/presets/stripe"
)

func Example() {
	h, err := stripe.New(stripe.Options{})
	if err != nil {
		panic(err)
	}
	srv := mock.NewServer(stripe.Handlers(h)...) // api.stripe.com and files.stripe.com
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	req, _ := http.NewRequest("GET", "https://api.stripe.com/v1/customers/cus_123", nil)
	req.Header.Set("Authorization", "Bearer sk_test_123")
	resp, err := srv.Client().Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()
	var customer struct{ ID, Object string }
	_ = json.NewDecoder(resp.Body).Decode(&customer)
	fmt.Println(resp.StatusCode, customer.Object, customer.ID)
	// Output: 200 customer cus_123
}
