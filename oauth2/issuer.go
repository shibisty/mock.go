package oauth2

import (
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"mock/internal/jsonv"
)

// DefaultTokenTTL is the lifetime of tokens, in seconds.
const DefaultTokenTTL = 3600

// Token is a JWT before it is signed: listeners can change its header and payload.
type Token struct {
	Header  *Object
	Payload *Object
}

// Transform changes a token's header and payload before it is signed.
type Transform func(header, payload *Object)

// TokenOptions configure Issuer.BuildToken.
type TokenOptions struct {
	// Kid picks the signing key; empty takes the next key in turn.
	Kid string
	// ScopesOrTransform is a scope (string), scopes ([]string) or a Transform.
	ScopesOrTransform any
	// ExpiresIn is the lifetime in seconds (nil: DefaultTokenTTL).
	ExpiresIn *int
}

// Issuer issues signed JWTs.
type Issuer struct {
	mu            sync.Mutex
	url           *string
	trailingSlash *bool
	keys          *KeyStore
	beforeSigning []signingListener
	now           func() time.Time
}

type signingListener struct {
	fn   func(*Token)
	once bool
}

// NewIssuer returns an issuer without a URL. trailingSlash, when given, makes the URL
// always end (true) or never end (false) with a slash.
func NewIssuer(trailingSlash ...bool) *Issuer {
	i := &Issuer{keys: NewKeyStore(), now: time.Now}
	if len(trailingSlash) > 0 {
		v := trailingSlash[0]
		i.trailingSlash = &v
	}
	return i
}

// Keys is the issuer's key store.
func (i *Issuer) Keys() *KeyStore { return i.keys }

// URL is the issuer URL; ok is false when it is not set.
func (i *Issuer) URL() (string, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.url == nil {
		return "", false
	}
	return *i.url, true
}

// SetURL sets the issuer URL, adding or removing the trailing slash as configured.
func (i *Issuer) SetURL(value string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	switch {
	case i.trailingSlash == nil:
	case *i.trailingSlash && !strings.HasSuffix(value, "/"):
		value += "/"
	case !*i.trailingSlash && strings.HasSuffix(value, "/"):
		value = value[:len(value)-1]
	}
	i.url = &value
}

// ClearURL unsets the issuer URL.
func (i *Issuer) ClearURL() {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.url = nil
}

// OnBeforeSigning adds a listener called with every token before it is signed; with once,
// only for the next one.
func (i *Issuer) OnBeforeSigning(fn func(*Token), once bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.beforeSigning = append(i.beforeSigning, signingListener{fn, once})
}

func (i *Issuer) emitBeforeSigning(t *Token) {
	i.mu.Lock()
	listeners := append([]signingListener(nil), i.beforeSigning...)
	kept := i.beforeSigning[:0:0]
	for _, l := range i.beforeSigning {
		if !l.once {
			kept = append(kept, l)
		}
	}
	i.beforeSigning = kept
	i.mu.Unlock()
	for _, l := range listeners {
		l.fn(t)
	}
}

// BuildToken signs a JWT with the next key (or the key opts.Kid names).
func (i *Issuer) BuildToken(opts TokenOptions) (string, error) {
	key := i.keys.next(opts.Kid)
	if key == nil {
		return "", errors.New("Cannot build token: Unknown key.")
	}
	timestamp := float64(math.Floor(float64(i.now().UnixMilli()) / 1000))
	header := jsonv.FromPairs(jsonv.Pair{Key: "kid", Value: key.jwk.Kid()})
	issuer, ok := i.URL()
	if !ok {
		return "", &AssertionError{Message: "Unknown issuer url"}
	}
	expiresIn := float64(DefaultTokenTTL)
	if opts.ExpiresIn != nil {
		expiresIn = float64(*opts.ExpiresIn)
	}
	payload := jsonv.FromPairs(
		jsonv.Pair{Key: "iss", Value: issuer},
		jsonv.Pair{Key: "iat", Value: timestamp},
		jsonv.Pair{Key: "exp", Value: timestamp + expiresIn},
		jsonv.Pair{Key: "nbf", Value: timestamp - 10},
	)
	switch x := opts.ScopesOrTransform.(type) {
	case nil:
	case string:
		payload.Set("scope", x)
	case []string:
		payload.Set("scope", strings.Join(x, " "))
	case Transform:
		x(header, payload)
	case func(header, payload *Object):
		x(header, payload)
	}
	token := &Token{Header: header, Payload: payload}
	i.emitBeforeSigning(token)

	signed := jsonv.FromPairs(jsonv.Pair{Key: "typ", Value: "JWT"})
	for _, k := range token.Header.Keys() {
		signed.Set(k, token.Header.Value(k))
	}
	signed.Set("alg", key.jwk.Alg())
	return signJWT(signed, token.Payload, key.signer)
}
