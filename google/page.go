package google

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// PageRequest holds the AIP-158 fields of a List request.
type PageRequest struct {
	PageSize  int
	PageToken string
	// Skip is the number of resources to skip (AIP-158 "skip"), after the page token's
	// position.
	Skip int
}

// ParsePageRequest reads pageSize, pageToken and skip from r's query (also page_size,
// page_token), as Google's HTTP/JSON transcoding does. A value that is not an int32 is an
// INVALID_ARGUMENT error with the transcoder's message: Invalid value at 'page_size'
// (TYPE_INT32), "x".
func ParsePageRequest(r *http.Request) (PageRequest, *Status) {
	q := r.URL.Query()
	get := func(names ...string) (string, bool) {
		for _, n := range names {
			if v, ok := q[n]; ok && len(v) > 0 {
				return v[0], true
			}
		}
		return "", false
	}
	var p PageRequest
	for _, f := range []struct {
		field string
		names []string
		dst   *int
	}{{"page_size", []string{"pageSize", "page_size"}, &p.PageSize}, {"skip", []string{"skip"}, &p.Skip}} {
		if v, ok := get(f.names...); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 32)
			if err != nil || strings.TrimSpace(v) != v {
				return p, Errorf(InvalidArgument, "Invalid value at '%s' (TYPE_INT32), %q", f.field, v).With(BadRequest{
					FieldViolations: []FieldViolation{{Field: f.field, Description: fmt.Sprintf("Invalid value at '%s' (TYPE_INT32), %q", f.field, v)}},
				})
			}
			*f.dst = int(n)
		}
	}
	p.PageToken, _ = get("pageToken", "page_token")
	return p, nil
}

// Pager paginates collections as AIP-158 describes.
type Pager struct {
	// DefaultPageSize is used for a page size of 0 (default 50).
	DefaultPageSize int
	// MaxPageSize caps larger page sizes (default 1000).
	MaxPageSize int
	// Key makes the page tokens of this pager unusable with another one.
	Key string
}

// The errors of invalid paging requests (messages of gapic-showcase).
var (
	errNegativePageSize = func() *Status {
		return Errorf(InvalidArgument, "the page size provided must not be negative.").With(BadRequest{
			FieldViolations: []FieldViolation{{Field: "page_size", Description: "the page size provided must not be negative."}}})
	}
	errNegativeSkip = func() *Status {
		return Errorf(InvalidArgument, "the skip provided must not be negative.").With(BadRequest{
			FieldViolations: []FieldViolation{{Field: "skip", Description: "the skip provided must not be negative."}}})
	}
	errInvalidToken = func() *Status {
		return Errorf(InvalidArgument, "The field `page_token` is invalid.").With(BadRequest{
			FieldViolations: []FieldViolation{{Field: "page_token", Description: "The field `page_token` is invalid."}}})
	}
)

// Page returns the range [start, end) of a collection of total items for req and the
// next page token ("" at the end). args are the request's other arguments (parent,
// filter, order_by ...): a token used with different arguments is INVALID_ARGUMENT, as
// AIP-158 asks. A negative page size or skip, or a token this pager did not make, is
// INVALID_ARGUMENT too.
func (p Pager) Page(total int, req PageRequest, args ...string) (start, end int, next string, err *Status) {
	if req.PageSize < 0 {
		return 0, 0, "", errNegativePageSize()
	}
	if req.Skip < 0 {
		return 0, 0, "", errNegativeSkip()
	}
	if req.PageToken != "" {
		offset, ok := p.decode(req.PageToken, args)
		if !ok {
			return 0, 0, "", errInvalidToken()
		}
		start = offset
	}
	start += req.Skip
	size := req.PageSize
	if size == 0 {
		size = p.DefaultPageSize
		if size <= 0 {
			size = 50
		}
	}
	limit := p.MaxPageSize
	if limit <= 0 {
		limit = 1000
	}
	if size > limit {
		size = limit
	}
	if start > total {
		start = total
	}
	end = start + size
	if end >= total {
		return start, total, "", nil
	}
	return start, end, p.encode(end, args), nil
}

// Paginate returns the page of items for req and the next page token (see Pager.Page).
func Paginate[T any](p Pager, items []T, req PageRequest, args ...string) ([]T, string, *Status) {
	start, end, next, err := p.Page(len(items), req, args...)
	if err != nil {
		return nil, "", err
	}
	return items[start:end:end], next, nil
}

// Page tokens are opaque: the offset and a hash of the arguments, masked with the pager's
// key, in URL-safe base64.
func (p Pager) mask(args []string) (k [16]byte, fp uint64) {
	key := sha256.Sum256([]byte("mock/google page token\x00" + p.Key))
	copy(k[:], key[:16])
	h := sha256.New()
	for _, a := range args {
		fmt.Fprintf(h, "%d:%s", len(a), a)
	}
	sum := h.Sum(nil)
	return k, binary.BigEndian.Uint64(sum[:8])
}

func (p Pager) encode(offset int, args []string) string {
	k, fp := p.mask(args)
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(offset))
	binary.BigEndian.PutUint64(b[8:], fp)
	for i := range b {
		b[i] ^= k[i]
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func (p Pager) decode(token string, args []string) (int, bool) {
	b, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(b) != 16 {
		return 0, false
	}
	k, fp := p.mask(args)
	for i := range b {
		b[i] ^= k[i]
	}
	offset := binary.BigEndian.Uint64(b[:8])
	if binary.BigEndian.Uint64(b[8:]) != fp || offset > 1<<31 {
		return 0, false
	}
	return int(offset), true
}
