package google

// Google's client libraries read the errors mock/google writes: testdata/google/clients.jsonl
// records, for each case below, the body and what google-gax (GoogleError.parseHttpError,
// which reads it with proto3-json-serializer) and googleapis-common (gaxios) make of it.
// Record with scripts/fixtures/google/export.sh; the test checks that the bodies are still
// the same.

import (
	"bufio"
	"encoding/json"

	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mock/internal/jsonv"
)

type clientCase struct {
	name   string
	query  string
	status *Status
}

func int64p(v int64) *int64 { return &v }

func clientCases() []clientCase {
	cases := []clientCase{
		{"not found", "", Errorf(NotFound, "Requested entity was not found.")},
		{"aip-193 example", "", Errorf(ResourceExhausted, "The zone 'us-east1-a' does not have enough resources available to fulfill the request. Try a different zone, or try again later.").With(
			ErrorInfo{Reason: "RESOURCE_AVAILABILITY", Domain: "compute.googleapis.com", Metadata: map[string]string{"zone": "us-east1-a", "vmType": "e2-medium", "attachment": "local-ssd=3,nvidia-t4=2", "zonesWithCapacity": "us-central1-f,us-central1-c"}},
			LocalizedMessage{Locale: "en-US", Message: "An <e2-medium> VM instance with <local-ssd=3,nvidia-t4=2> is currently unavailable in the <us-east1-a> zone. Consider trying your request in the <us-central1-f,us-central1-c> zone(s), which currently has capacity to accommodate your request. Alternatively, you can try your request again with a different VM hardware configuration or at a later time. For more information, see the troubleshooting documentation."},
			Help{Links: []Link{{Description: "Additional information on this error", URL: "https://cloud.google.com/compute/docs/resource-error"}}})},
		{"legacy errors", "", Errorf(Unauthenticated, "Request is missing required authentication credential. Expected OAuth 2 access token, login cookie or other valid authentication credential. See https://developers.google.com/identity/sign-in/web/devconsole-project.").WithErrors(
			ErrorItem{Message: "Login Required.", Domain: "global", Reason: "required", Location: "Authorization", LocationType: "header"}).With(
			ErrorInfo{Reason: "CREDENTIALS_MISSING", Domain: "googleapis.com", Metadata: map[string]string{"service": "drive.googleapis.com", "method": "google.apps.drive.v3.DriveFiles.List"}})},
		{"legacy errors only", "", (&Status{Code: NotFound, Message: "File not found: abc."}).WithErrors(
			ErrorItem{Message: "File not found: abc.", Domain: "global", Reason: "notFound", Location: "fileId", LocationType: "parameter"})},
		{"every detail", "", Errorf(FailedPrecondition, "Many things went wrong.").With(
			ErrorInfo{Reason: "MANY", Domain: "example.googleapis.com"},
			RetryInfo{RetryDelay: 1500 * time.Millisecond},
			DebugInfo{StackEntries: []string{"a.go:1", "b.go:2"}, Detail: "panic"},
			QuotaFailure{Violations: []QuotaViolation{{Subject: "project:123", Description: "Quota exceeded", APIService: "example.googleapis.com",
				QuotaMetric: "example.googleapis.com/requests", QuotaID: "RequestsPerMinutePerProject", QuotaDimensions: map[string]string{"region": "us", "a": "b"},
				QuotaValue: 9007199254740993, FutureQuotaValue: int64p(0)}}},
			PreconditionFailure{Violations: []PreconditionViolation{{Type: "TOS", Subject: "google.com/cloud", Description: "Terms of service not accepted"}}},
			BadRequest{FieldViolations: []FieldViolation{{Field: "book.authors[0].name", Description: "must not be empty", Reason: "EMPTY",
				LocalizedMessage: &LocalizedMessage{Locale: "uk-UA", Message: "не може бути порожнім"}}, {Field: "title"}}},
			RequestInfo{RequestID: "r-1", ServingData: "trace"},
			ResourceInfo{ResourceType: "book", ResourceName: "shelves/1/books/2", Owner: "user:me", Description: "gone"})},
		{"custom detail", "", Errorf(Internal, "Unknown detail.").With(
			Any{Type: "google.example.Custom", Fields: jsonv.FromPairs(jsonv.Pair{Key: "value", Value: "x"})},
			ErrorInfo{Reason: "CUSTOM", Domain: "example.com"})},
		{"retry delays", "", Errorf(Unavailable, "The service is currently unavailable.").With(RetryInfo{RetryDelay: time.Nanosecond}, ErrorInfo{Reason: "BACKEND", Domain: "x.googleapis.com", Metadata: map[string]string{}})},
		{"retry 30s", "", Errorf(ResourceExhausted, "Quota exceeded.").With(RetryInfo{RetryDelay: 30 * time.Second})},
		{"http status", "", FromHTTP(409, "Conflict.")},
		{"http status range", "", FromHTTP(418, "I'm a teapot.")},
		{"compact", "?prettyPrint=false", Errorf(PermissionDenied, "The caller does not have permission").With(ErrorInfo{Reason: "IAM_PERMISSION_DENIED", Domain: "iam.googleapis.com", Metadata: map[string]string{"permission": "a.b.c"}})},
		{"empty message", "", &Status{Code: Aborted}},
	}
	for c := OK + 1; c <= Unauthenticated; c++ {
		cases = append(cases, clientCase{"code " + c.String(), "?prettyPrint=false", Errorf(c, "Code %d.", int(c))})
	}
	_, _, _, err := Pager{}.Page(10, PageRequest{PageSize: -1})
	cases = append(cases, clientCase{"negative page size", "", err})
	_, _, _, err = Pager{}.Page(10, PageRequest{PageToken: "bad"})
	cases = append(cases, clientCase{"invalid page token", "", err})
	_, err = ParsePageRequest(httptest.NewRequest("GET", "/?pageSize=ten", nil))
	cases = append(cases, clientCase{"bad page size", "", err})
	return cases
}

type clientRecord struct {
	Name   string          `json:"name"`
	Status int             `json:"status"`
	Body   string          `json:"body"`
	Gax    json.RawMessage `json:"gax,omitempty"`
	Client json.RawMessage `json:"client,omitempty"`
}

func render(c clientCase) clientRecord {
	resp := c.status.Response(httptest.NewRequest("GET", "/"+c.query, nil))
	body := resp.Body
	return clientRecord{Name: c.name, Status: resp.Status, Body: string(body)}
}

// TestWriteClientCases writes the cases for the recorder (MOCK_GOOGLE_CASES=file).
func TestWriteClientCases(t *testing.T) {
	out := os.Getenv("MOCK_GOOGLE_CASES")
	if out == "" {
		t.Skip("MOCK_GOOGLE_CASES is not set")
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	for _, c := range clientCases() {
		if err := enc.Encode(render(c)); err != nil {
			t.Fatal(err)
		}
	}
}

func readClientRecords(t *testing.T) []clientRecord {
	f, err := os.Open(filepath.Join("..", "testdata", "google", "clients.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []clientRecord
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var r clientRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	return recs
}

func TestClientRecordings(t *testing.T) {
	recs := readClientRecords(t)
	cases := clientCases()
	if len(recs) != len(cases) {
		t.Fatalf("%d recordings, %d cases: record again", len(recs), len(cases))
	}
	for i, c := range cases {
		got := render(c)
		if r := recs[i]; got.Name != r.Name || got.Status != r.Status || got.Body != r.Body {
			t.Errorf("%s: body changed, record again\n got %d %s\nwant %d %s", c.name, got.Status, got.Body, r.Status, r.Body)
		}
	}
	checkClientReadings(t, recs, cases)
}

// checkClientReadings checks that the clients read what the statuses hold.
func checkClientReadings(t *testing.T, recs []clientRecord, cases []clientCase) {
	type gax struct {
		Code              *int              `json:"code"`
		Message           string            `json:"message"`
		Reason            *string           `json:"reason"`
		Domain            *string           `json:"domain"`
		ErrorInfoMetadata map[string]string `json:"errorInfoMetadata"`
		StatusDetails     []struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"statusDetails"`
		Exception string `json:"exception"`
	}
	type client struct {
		Code        int             `json:"code"`
		APIStatus   string          `json:"apiStatus"`
		Errors      []any           `json:"errors"`
		Details     []any           `json:"details"`
		DataMatches bool            `json:"dataMatches"`
		Resolved    bool            `json:"resolved"`
		Message     string          `json:"message"`
		Raw         json.RawMessage `json:"-"`
	}
	for i, c := range cases {
		var g gax
		var cl client
		if err := json.Unmarshal(recs[i].Gax, &g); err != nil || g.Exception != "" {
			t.Errorf("%s: google-gax: %v %s", c.name, err, g.Exception)
			continue
		}
		if err := json.Unmarshal(recs[i].Client, &cl); err != nil || cl.Resolved {
			t.Errorf("%s: googleapis-common: %v", c.name, err)
			continue
		}
		s := c.status
		if g.Code == nil || Code(*g.Code) != s.Code || g.Message != s.Message {
			t.Errorf("%s: google-gax read %v %q", c.name, g.Code, g.Message)
		}
		if len(g.StatusDetails) != len(s.Details) {
			t.Errorf("%s: google-gax decoded %d of %d details", c.name, len(g.StatusDetails), len(s.Details))
		}
		// google-gax puts the details it knows first, then the others as ResourceInfo.
		var ordered []Detail
		for _, pass := range []bool{true, false} {
			for _, d := range s.Details {
				if _, custom := d.(Any); custom != pass {
					ordered = append(ordered, d)
				}
			}
		}
		var info *ErrorInfo
		for j, d := range ordered {
			if j >= len(g.StatusDetails) {
				break
			}
			want := "." + strings.TrimPrefix(d.TypeURL(), typePrefix)
			switch d := d.(type) {
			case ErrorInfo:
				info = &d
			case Any:
				want = ".google.rpc.ResourceInfo"
			case RetryInfo:
				var v struct {
					RetryDelay struct {
						Seconds string `json:"seconds"`
						Nanos   int64  `json:"nanos"`
					} `json:"retryDelay"`
				}
				_ = json.Unmarshal(g.StatusDetails[j].Value, &v)
				secs, _ := strconv.ParseInt("0"+v.RetryDelay.Seconds, 10, 64)
				if time.Duration(secs)*time.Second+time.Duration(v.RetryDelay.Nanos) != d.RetryDelay {
					t.Errorf("%s: google-gax read the retry delay %s", c.name, g.StatusDetails[j].Value)
				}
			}
			if g.StatusDetails[j].Type != want {
				t.Errorf("%s: detail %d decoded as %s, want %s", c.name, j, g.StatusDetails[j].Type, want)
			}
		}
		if info != nil {
			if g.Reason == nil || *g.Reason != info.Reason || *g.Domain != info.Domain || len(g.ErrorInfoMetadata) != len(info.Metadata) {
				t.Errorf("%s: google-gax read ErrorInfo %v %v %v", c.name, g.Reason, g.Domain, g.ErrorInfoMetadata)
			}
			for k, v := range info.Metadata {
				if g.ErrorInfoMetadata[k] != v {
					t.Errorf("%s: metadata %s", c.name, k)
				}
			}
		} else if g.Reason != nil {
			t.Errorf("%s: reason %s", c.name, *g.Reason)
		}
		if cl.Code != s.Status() || cl.APIStatus != s.Code.String() || !cl.DataMatches || len(cl.Errors) != len(s.Errors) || len(cl.Details) != len(s.Details) {
			t.Errorf("%s: googleapis-common read %s", c.name, recs[i].Client)
		}
		if want := s.Message; want != "" && cl.Message != want {
			t.Errorf("%s: googleapis-common message %q", c.name, cl.Message)
		}
	}
}
