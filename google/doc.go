// Package google holds what Google's APIs have in common, for the Google presets and
// for mocks of Google-style APIs:
//
//   - errors as AIP-193 describes them: Status (google.rpc.Status) with the canonical
//     codes (Code, with Google's code ↔ HTTP status mapping), the standard details
//     (ErrorInfo, RetryInfo, BadRequest, QuotaFailure, Help, LocalizedMessage ...) in the
//     proto3 JSON mapping, and the "errors" list of the older discovery-based APIs;
//   - pagination as AIP-158 describes it: ParsePageRequest (pageSize, pageToken, skip)
//     and Pager/Paginate with opaque, URL-safe page tokens bound to the request's other
//     arguments;
//   - JSON responses as Google's front end writes them (JSON): indented unless
//     prettyPrint=false, Content-Type "application/json; charset=UTF-8".
//
// The code mapping and the paging messages come from gapic-showcase, Google's reference
// server for its client generators; the detail types from googleapis
// (google/rpc/error_details.proto). Google's Node.js client libraries (google-gax,
// googleapis-common) read every error this package writes as recorded in
// testdata/google/clients.jsonl.
package google
