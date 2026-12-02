package google

// The standard error details (google/rpc/error_details.proto), written as the proto3 JSON
// mapping writes them: lowerCamelCase names in field order, default values left out, map
// keys sorted, int64 values as strings, durations as "1.500s".

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"mock/internal/jsonv"
)

// Detail is an entry of Status.Details.
type Detail interface {
	// TypeURL is the "@type" of the detail: "type.googleapis.com/google.rpc.ErrorInfo".
	TypeURL() string
	fields(o *jsonv.Object)
}

const typePrefix = "type.googleapis.com/"

// ErrorInfo is the reason of an error: AIP-193 wants one in every error.
type ErrorInfo struct {
	// Reason is UPPER_SNAKE_CASE, at most 63 characters: "API_KEY_INVALID".
	Reason string
	// Domain is usually the service name: "pubsub.googleapis.com".
	Domain   string
	Metadata map[string]string
}

// RetryInfo says when the client can retry.
type RetryInfo struct {
	RetryDelay time.Duration
}

// DebugInfo is debugging information.
type DebugInfo struct {
	StackEntries []string
	Detail       string
}

// QuotaFailure lists the quota checks that failed.
type QuotaFailure struct {
	Violations []QuotaViolation
}

// QuotaViolation is a failed quota check.
type QuotaViolation struct {
	Subject, Description, APIService, QuotaMetric, QuotaID string
	QuotaDimensions                                        map[string]string
	QuotaValue                                             int64
	// FutureQuotaValue is optional (nil: absent).
	FutureQuotaValue *int64
}

// PreconditionFailure lists the preconditions that failed.
type PreconditionFailure struct {
	Violations []PreconditionViolation
}

// PreconditionViolation is a failed precondition.
type PreconditionViolation struct {
	Type, Subject, Description string
}

// BadRequest lists the invalid fields of a request.
type BadRequest struct {
	FieldViolations []FieldViolation
}

// FieldViolation is an invalid field: Field is a path such as "book.authors[0].name".
type FieldViolation struct {
	Field, Description, Reason string
	LocalizedMessage           *LocalizedMessage
}

// RequestInfo identifies the request.
type RequestInfo struct {
	RequestID, ServingData string
}

// ResourceInfo describes the resource the error is about.
type ResourceInfo struct {
	ResourceType, ResourceName, Owner, Description string
}

// Help links to documentation.
type Help struct {
	Links []Link
}

// Link is a link of Help.
type Link struct {
	Description, URL string
}

// LocalizedMessage is the error message in a locale (BCP 47, "en-US").
type LocalizedMessage struct {
	Locale, Message string
}

// Any is a detail of another type: Type is its full name ("google.rpc.Foo" or a URL with
// "/"), Fields its JSON members.
type Any struct {
	Type   string
	Fields *jsonv.Object
}

func (ErrorInfo) TypeURL() string           { return typePrefix + "google.rpc.ErrorInfo" }
func (RetryInfo) TypeURL() string           { return typePrefix + "google.rpc.RetryInfo" }
func (DebugInfo) TypeURL() string           { return typePrefix + "google.rpc.DebugInfo" }
func (QuotaFailure) TypeURL() string        { return typePrefix + "google.rpc.QuotaFailure" }
func (PreconditionFailure) TypeURL() string { return typePrefix + "google.rpc.PreconditionFailure" }
func (BadRequest) TypeURL() string          { return typePrefix + "google.rpc.BadRequest" }
func (RequestInfo) TypeURL() string         { return typePrefix + "google.rpc.RequestInfo" }
func (ResourceInfo) TypeURL() string        { return typePrefix + "google.rpc.ResourceInfo" }
func (Help) TypeURL() string                { return typePrefix + "google.rpc.Help" }
func (LocalizedMessage) TypeURL() string    { return typePrefix + "google.rpc.LocalizedMessage" }

// TypeURL is Type with the type.googleapis.com/ prefix unless it has a "/".
func (a Any) TypeURL() string {
	if strings.Contains(a.Type, "/") {
		return a.Type
	}
	return typePrefix + a.Type
}

func setString(o *jsonv.Object, k, v string) {
	if v != "" {
		o.Set(k, v)
	}
}

func setMap(o *jsonv.Object, k string, m map[string]string) {
	if len(m) == 0 {
		return
	}
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	mo := &jsonv.Object{}
	for _, key := range keys {
		mo.Set(key, m[key])
	}
	o.Set(k, mo)
}

func setList[T any](o *jsonv.Object, k string, list []T, f func(T) any) {
	if len(list) == 0 {
		return
	}
	out := make([]any, len(list))
	for i, v := range list {
		out[i] = f(v)
	}
	o.Set(k, out)
}

func object(f func(o *jsonv.Object)) *jsonv.Object {
	o := &jsonv.Object{}
	f(o)
	return o
}

func (d ErrorInfo) fields(o *jsonv.Object) {
	setString(o, "reason", d.Reason)
	setString(o, "domain", d.Domain)
	setMap(o, "metadata", d.Metadata)
}

func (d RetryInfo) fields(o *jsonv.Object) {
	if d.RetryDelay != 0 {
		o.Set("retryDelay", FormatDuration(d.RetryDelay))
	}
}

func (d DebugInfo) fields(o *jsonv.Object) {
	setList(o, "stackEntries", d.StackEntries, func(s string) any { return s })
	setString(o, "detail", d.Detail)
}

func (d QuotaFailure) fields(o *jsonv.Object) {
	setList(o, "violations", d.Violations, func(v QuotaViolation) any {
		return object(func(o *jsonv.Object) {
			setString(o, "subject", v.Subject)
			setString(o, "description", v.Description)
			setString(o, "apiService", v.APIService)
			setString(o, "quotaMetric", v.QuotaMetric)
			setString(o, "quotaId", v.QuotaID)
			setMap(o, "quotaDimensions", v.QuotaDimensions)
			if v.QuotaValue != 0 {
				o.Set("quotaValue", strconv.FormatInt(v.QuotaValue, 10))
			}
			if v.FutureQuotaValue != nil {
				o.Set("futureQuotaValue", strconv.FormatInt(*v.FutureQuotaValue, 10))
			}
		})
	})
}

func (d PreconditionFailure) fields(o *jsonv.Object) {
	setList(o, "violations", d.Violations, func(v PreconditionViolation) any {
		return object(func(o *jsonv.Object) {
			setString(o, "type", v.Type)
			setString(o, "subject", v.Subject)
			setString(o, "description", v.Description)
		})
	})
}

func (d BadRequest) fields(o *jsonv.Object) {
	setList(o, "fieldViolations", d.FieldViolations, func(v FieldViolation) any {
		return object(func(o *jsonv.Object) {
			setString(o, "field", v.Field)
			setString(o, "description", v.Description)
			setString(o, "reason", v.Reason)
			if v.LocalizedMessage != nil {
				o.Set("localizedMessage", object(v.LocalizedMessage.fields))
			}
		})
	})
}

func (d RequestInfo) fields(o *jsonv.Object) {
	setString(o, "requestId", d.RequestID)
	setString(o, "servingData", d.ServingData)
}

func (d ResourceInfo) fields(o *jsonv.Object) {
	setString(o, "resourceType", d.ResourceType)
	setString(o, "resourceName", d.ResourceName)
	setString(o, "owner", d.Owner)
	setString(o, "description", d.Description)
}

func (d Help) fields(o *jsonv.Object) {
	setList(o, "links", d.Links, func(l Link) any {
		return object(func(o *jsonv.Object) {
			setString(o, "description", l.Description)
			setString(o, "url", l.URL)
		})
	})
}

func (d LocalizedMessage) fields(o *jsonv.Object) {
	setString(o, "locale", d.Locale)
	setString(o, "message", d.Message)
}

func (a Any) fields(o *jsonv.Object) {
	if a.Fields == nil {
		return
	}
	for _, k := range a.Fields.Keys() {
		if k != "@type" {
			o.Set(k, a.Fields.Value(k))
		}
	}
}

// detailJSON is a detail with its "@type" first.
func detailJSON(d Detail) *jsonv.Object {
	o := &jsonv.Object{}
	o.Set("@type", d.TypeURL())
	d.fields(o)
	return o
}

// FormatDuration writes a duration as the proto3 JSON mapping does: seconds with 0, 3, 6
// or 9 fractional digits and "s" ("1s", "1.500s", "-0.000000001s").
func FormatDuration(d time.Duration) string {
	secs := int64(d / time.Second)
	nanos := int64(d % time.Second)
	sign := ""
	if secs < 0 || nanos < 0 {
		sign, secs, nanos = "-", -secs, -nanos
	}
	x := fmt.Sprintf("%s%d.%09d", sign, secs, nanos)
	x = strings.TrimSuffix(x, "000")
	x = strings.TrimSuffix(x, "000")
	x = strings.TrimSuffix(x, ".000")
	return x + "s"
}
