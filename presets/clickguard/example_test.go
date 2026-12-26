package clickguard_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"mock"
	"mock/presets/clickguard"
)

func Example() {
	m, err := clickguard.New(clickguard.Options{})
	if err != nil {
		panic(err)
	}
	srv := mock.NewServer(clickguard.Handlers(m)...) // https://clickguardforyou.com
	if err := srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"}); err != nil {
		panic(err)
	}
	defer srv.Close()

	send := func(id string) {
		req, _ := http.NewRequest("POST", "https://clickguardforyou.com/api/intake/lead",
			strings.NewReader(`{"submission_id": "`+id+`", "name": "John Smith", "phone": "+1 555 123 4567"}`))
		req.Header.Set("Authorization", "Bearer tbk_test")
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			panic(err)
		}
		defer resp.Body.Close()
		var out struct {
			OK, Duplicate bool
			Warnings      []string
		}
		_ = json.NewDecoder(resp.Body).Decode(&out)
		fmt.Println(resp.StatusCode, out.OK, out.Duplicate, out.Warnings)
	}
	send("8812")
	send("8812") // a retry creates nothing
	// Output:
	// 200 true false []
	// 200 true true []
}

// Booking: the team's part is played by Confirm.
func ExampleMock_Confirm() {
	m, _ := clickguard.New(clickguard.Options{})
	srv := mock.NewServer(clickguard.Handlers(m)...)
	_ = srv.Listen(mock.ListenOptions{OnUnhandledRequest: "error"})
	defer srv.Close()
	call := func(method, path, body string) map[string]any {
		req, _ := http.NewRequest(method, "https://clickguardforyou.com/api/public/v1"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tbk_test")
		req.Header.Set("Content-Type", "application/json")
		resp, err := srv.Client().Do(req)
		if err != nil {
			panic(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	opts := call("GET", "/booking/options", "")
	day := opts["bookable_from"].(string)
	out := call("POST", "/bookings", `{"name": "John Smith", "phone": "+1 555 123 4567", "zip": "95816",
		"date": "`+day+`", "window": "12:00", "worker": "w116-Hq3mXv0aLr7TsNk2"}`)
	booking := out["booking"].(map[string]any)
	id := booking["id"].(string)
	fmt.Println(booking["status"], booking["window"].(map[string]any)["label"])

	_ = m.Confirm(id, "", "12:30")
	confirmed := call("GET", "/bookings/"+id, "")["booking"].(map[string]any)
	fmt.Println(confirmed["status"], confirmed["confirmed"].(map[string]any)["arrival"], confirmed["confirmed"].(map[string]any)["crew"])
	// Output:
	// requested 12–2 PM
	// confirmed 12:30 [Anna K.]
}
