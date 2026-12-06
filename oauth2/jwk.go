package oauth2

// JSON Web Keys: the JWK store of oauth2-mock-server, with key generation, import and
// export as jose 6 does them (field order included).

import (
	"bytes"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"sync"

	"mock/internal/jsonv"
)

// Object is an ordered JSON object (JWT headers and payloads, JWKs, response bodies).
type Object = jsonv.Object

// JWK is a JSON Web Key: its members in order.
type JWK struct{ obj *Object }

// Get returns a member as a string ("" when it is missing or not a string).
func (k JWK) Get(name string) string {
	s, _ := k.obj.Value(name).(string)
	return s
}

// Has reports whether the key has a member.
func (k JWK) Has(name string) bool { return k.obj.Has(name) }

// Kid is the key id.
func (k JWK) Kid() string { return k.Get("kid") }

// Alg is the algorithm.
func (k JWK) Alg() string { return k.Get("alg") }

// Kty is the key type.
func (k JWK) Kty() string { return k.Get("kty") }

// Object returns the key's members (a copy).
func (k JWK) Object() *Object { return jsonv.DeepCopy(k.obj).(*Object) }

// IsZero reports whether k is no key.
func (k JWK) IsZero() bool { return k.obj == nil }

// MarshalJSON writes the key.
func (k JWK) MarshalJSON() ([]byte, error) {
	s, ok := jsonv.Stringify(k.obj)
	if !ok {
		return []byte("null"), nil
	}
	return []byte(s), nil
}

// ParseJWK reads a key from JSON, keeping the order of its members.
func ParseJWK(raw []byte) (JWK, error) {
	v, err := jsonv.Parse(string(raw))
	if err != nil {
		return JWK{}, err
	}
	o, ok := v.(*Object)
	if !ok {
		return JWK{}, &AssertionError{Message: "Invalid jwk format"}
	}
	return JWK{o}, nil
}

// toObject turns the accepted forms of a key into an object (a copy).
func toObject(v any) (*Object, error) {
	switch x := v.(type) {
	case JWK:
		return x.Object(), nil
	case *Object:
		return jsonv.DeepCopy(x).(*Object), nil
	case []byte:
		k, err := ParseJWK(x)
		return k.obj, err
	case json.RawMessage:
		k, err := ParseJWK(x)
		return k.obj, err
	case string:
		k, err := ParseJWK([]byte(x))
		return k.obj, err
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		k, err := ParseJWK(b)
		return k.obj, err
	}
	return nil, &AssertionError{Message: "Invalid jwk format"}
}

var b64 = base64.RawURLEncoding

func b64Int(n *big.Int) string { return b64.EncodeToString(n.Bytes()) }

func b64Fixed(n *big.Int, size int) string {
	b := make([]byte, size)
	n.FillBytes(b)
	return b64.EncodeToString(b)
}

// privateFields are removed to publish a key.
var privateFields = map[string][]string{
	"RS256": rsaPrivate, "RS384": rsaPrivate, "RS512": rsaPrivate,
	"PS256": rsaPrivate, "PS384": rsaPrivate, "PS512": rsaPrivate,
	"ES256": {"d"}, "ES384": {"d"}, "ES512": {"d"},
	"EdDSA": {"d"}, "Ed25519": {"d"},
}

var rsaPrivate = []string{"d", "p", "q", "dp", "dq", "qi"}

// SupportedAlgs are the signing algorithms keys can have.
var SupportedAlgs = []string{"RS256", "RS384", "RS512", "PS256", "PS384", "PS512", "ES256", "ES384", "ES512", "EdDSA", "Ed25519"}

func isSupportedAlg(alg string) bool {
	_, ok := privateFields[alg]
	return ok
}

// PublicKey returns the key without its private members.
func PublicKey(k JWK) (JWK, error) {
	fields, ok := privateFields[k.Alg()]
	if !ok {
		return JWK{}, fmt.Errorf("Unsupported algo '%s'", k.Alg())
	}
	o := k.Object()
	for _, f := range fields {
		o.Delete(f)
	}
	return JWK{o}, nil
}

// JOSENotSupportedError is jose's JOSENotSupported.
type JOSENotSupportedError struct{ Message string }

func (e *JOSENotSupportedError) Error() string { return e.Message }

// DataError is the DOMException WebCrypto throws for keys it cannot import.
type DataError struct{ Message string }

func (e *DataError) Error() string { return e.Message }

func randomKid() string {
	b := make([]byte, 40)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// assertIsJwtWithKid gives a key without "kid" one.
func assertIsJwtWithKid(o *Object, kid string) {
	if v, ok := o.Get("kid"); ok && !jsonv.IsUndefined(v) {
		return
	}
	if kid != "" {
		o.Set("kid", kid)
		return
	}
	o.Set("kid", randomKid())
}

// GenerateOptions configure key generation.
type GenerateOptions struct {
	Kid string
	Crv string // for EdDSA: Ed25519
}

func generateKey(alg, crv string) (*Object, error) {
	o := &Object{}
	switch alg {
	case "RS256", "RS384", "RS512", "PS256", "PS384", "PS512":
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return nil, err
		}
		key.Precompute()
		o.Set("kty", "RSA")
		o.Set("n", b64Int(key.N))
		o.Set("e", b64Int(big.NewInt(int64(key.E))))
		o.Set("d", b64Int(key.D))
		o.Set("p", b64Int(key.Primes[0]))
		o.Set("q", b64Int(key.Primes[1]))
		o.Set("dp", b64Int(key.Precomputed.Dp))
		o.Set("dq", b64Int(key.Precomputed.Dq))
		o.Set("qi", b64Int(key.Precomputed.Qinv))
	case "ES256", "ES384", "ES512":
		curve, name := ecCurve(alg)
		if crv != "" && crv != name {
			return nil, &JOSENotSupportedError{Message: fmt.Sprintf("Invalid or unsupported crv option provided, the only supported value for %s is %s", alg, name)}
		}
		key, err := ecdsa.GenerateKey(curve, rand.Reader)
		if err != nil {
			return nil, err
		}
		size := (curve.Params().BitSize + 7) / 8
		o.Set("kty", "EC")
		o.Set("x", b64Fixed(key.X, size))
		o.Set("y", b64Fixed(key.Y, size))
		o.Set("crv", name)
		o.Set("d", b64Fixed(key.D, size))
	case "EdDSA", "Ed25519":
		if alg == "Ed25519" && crv != "" && crv != "Ed25519" {
			return nil, &JOSENotSupportedError{Message: "Invalid or unsupported crv option provided, the only supported value for Ed25519 is Ed25519"}
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		o.Set("crv", "Ed25519")
		o.Set("d", b64.EncodeToString(priv.Seed()))
		o.Set("x", b64.EncodeToString(pub))
		o.Set("kty", "OKP")
	default:
		return nil, &JOSENotSupportedError{Message: `Invalid or unsupported "alg" (Algorithm) value`}
	}
	return o, nil
}

func ecCurve(alg string) (elliptic.Curve, string) {
	switch alg {
	case "ES384":
		return elliptic.P384(), "P-384"
	case "ES512":
		return elliptic.P521(), "P-521"
	}
	return elliptic.P256(), "P-256"
}

// ecdhCurve is the crypto/ecdh twin of a NIST curve from ecCurve.
func ecdhCurve(curve elliptic.Curve) ecdh.Curve {
	switch curve {
	case elliptic.P384():
		return ecdh.P384()
	case elliptic.P521():
		return ecdh.P521()
	}
	return ecdh.P256()
}

// ecPoint encodes (x, y) as an uncompressed SEC 1 point; false when a coordinate
// is negative or longer than the curve's field.
func ecPoint(curve elliptic.Curve, x, y *big.Int) ([]byte, bool) {
	size := (curve.Params().BitSize + 7) / 8
	if x == nil || y == nil || x.Sign() < 0 || y.Sign() < 0 || x.BitLen() > size*8 || y.BitLen() > size*8 {
		return nil, false
	}
	b := make([]byte, 1+2*size)
	b[0] = 4
	x.FillBytes(b[1 : 1+size])
	y.FillBytes(b[1+size:])
	return b, true
}

// signer is an imported private key.
type signer struct {
	alg string
	key crypto.Signer
}

var errNotPrivate = errors.New(`Invalid JWK type. No "private" key related data has been found.`)

func member(o *Object, name string) ([]byte, bool) {
	s, ok := o.Value(name).(string)
	if !ok {
		return nil, false
	}
	b, err := b64.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}

func memberInt(o *Object, name string) (*big.Int, bool) {
	b, ok := member(o, name)
	if !ok {
		return nil, false
	}
	return new(big.Int).SetBytes(b), true
}

// importKey is jose's importJWK followed by the store's checks: a private key, or an error.
func importKey(o *Object, alg string) (*signer, error) {
	invalidAlg := &JOSENotSupportedError{Message: `Invalid or unsupported JWK "alg" (Algorithm) Parameter value`}
	invalid := &DataError{Message: "Invalid keyData"}
	kty, _ := o.Value("kty").(string)
	switch kty {
	case "oct":
		return nil, errNotPrivate
	case "RSA":
		if alg[0] != 'R' && alg[0] != 'P' {
			return nil, invalidAlg
		}
		n, okN := memberInt(o, "n")
		e, okE := memberInt(o, "e")
		if !okN || !okE {
			return nil, invalid
		}
		if !o.Has("d") {
			return nil, errNotPrivate
		}
		var vals [6]*big.Int
		for i, f := range rsaPrivate {
			v, ok := memberInt(o, f)
			if !ok {
				return nil, invalid
			}
			vals[i] = v
		}
		key := &rsa.PrivateKey{
			PublicKey: rsa.PublicKey{N: n, E: int(e.Int64())},
			D:         vals[0],
			Primes:    []*big.Int{vals[1], vals[2]},
		}
		key.Precompute()
		return &signer{alg: alg, key: key}, nil
	case "EC":
		if alg[0] != 'E' || alg == "EdDSA" || alg == "Ed25519" {
			return nil, invalidAlg
		}
		curve, name := ecCurve(alg)
		if crv, _ := o.Value("crv").(string); crv != name {
			return nil, &DataError{Message: `JWK "crv" does not match the requested algorithm`}
		}
		x, okX := memberInt(o, "x")
		y, okY := memberInt(o, "y")
		point, okP := ecPoint(curve, x, y)
		if !okX || !okY || !okP {
			return nil, invalid
		}
		if _, err := ecdhCurve(curve).NewPublicKey(point); err != nil { // on-curve check
			return nil, invalid
		}
		if !o.Has("d") {
			return nil, errNotPrivate
		}
		d, okD := memberInt(o, "d")
		if !okD || d.Sign() == 0 || d.Cmp(curve.Params().N) >= 0 {
			return nil, invalid
		}
		priv, err := ecdhCurve(curve).NewPrivateKey(d.FillBytes(make([]byte, (curve.Params().BitSize+7)/8)))
		if err != nil || !bytes.Equal(priv.PublicKey().Bytes(), point) { // d·G must be (x, y)
			return nil, invalid
		}
		return &signer{alg: alg, key: &ecdsa.PrivateKey{PublicKey: ecdsa.PublicKey{Curve: curve, X: x, Y: y}, D: d}}, nil
	case "OKP":
		if alg != "EdDSA" && alg != "Ed25519" {
			return nil, invalidAlg
		}
		if crv, _ := o.Value("crv").(string); crv != "Ed25519" {
			return nil, invalid
		}
		x, okX := member(o, "x")
		if !okX || len(x) != ed25519.PublicKeySize {
			return nil, invalid
		}
		if !o.Has("d") {
			return nil, errNotPrivate
		}
		d, okD := member(o, "d")
		if !okD || len(d) != ed25519.SeedSize {
			return nil, invalid
		}
		priv := ed25519.NewKeyFromSeed(d)
		if string(priv.Public().(ed25519.PublicKey)) != string(x) {
			return nil, invalid
		}
		return &signer{alg: alg, key: priv}, nil
	}
	return nil, &JOSENotSupportedError{Message: `Unsupported "kty" (Key Type) Parameter value`}
}

// KeyStore is a JWK store: keys are taken in turn (round robin) to sign tokens.
type KeyStore struct {
	mu   sync.Mutex
	keys []*storedKey
}

type storedKey struct {
	jwk    JWK
	signer *signer
}

// NewKeyStore returns an empty store.
func NewKeyStore() *KeyStore { return &KeyStore{} }

// Generate makes a new random key for alg ("RS256", "ES256", "EdDSA", ...) and adds it.
func (s *KeyStore) Generate(alg string, opts ...GenerateOptions) (JWK, error) {
	var o GenerateOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if alg == "EdDSA" && o.Crv != "" && o.Crv != "Ed25519" {
		return JWK{}, errors.New("Invalid or unsupported crv option provided, supported values are: Ed25519")
	}
	obj, err := generateKey(alg, o.Crv)
	if err != nil {
		return JWK{}, err
	}
	assertIsJwtWithKid(obj, o.Kid)
	obj.Set("alg", alg)
	sg, err := importKey(obj, alg)
	if err != nil {
		return JWK{}, err
	}
	key := JWK{obj}
	s.add(&storedKey{key, sg})
	return key, nil
}

// Add adds a private key: a JWK, a map, an *Object or JSON. A key without "kid" gets a
// random one; a key with the "kid" of a stored key replaces it.
func (s *KeyStore) Add(key any) (JWK, error) {
	obj, err := toObject(key)
	if err != nil {
		return JWK{}, err
	}
	assertIsJwtWithKid(obj, "")
	if !obj.Has("alg") {
		return JWK{}, errors.New(`Unspecified JWK "alg" property`)
	}
	alg, _ := obj.Value("alg").(string)
	if !isSupportedAlg(alg) {
		return JWK{}, fmt.Errorf(`Unsupported JWK "alg" value ("%s")`, jsonv.ToString(obj.Value("alg")))
	}
	if alg == "EdDSA" && obj.Has("crv") && obj.Value("crv") != "Ed25519" {
		return JWK{}, errors.New("Invalid or unsupported crv option provided, supported values are: Ed25519")
	}
	sg, err := importKey(obj, alg)
	if err != nil {
		return JWK{}, err
	}
	k := JWK{obj}
	s.add(&storedKey{k, sg})
	return k, nil
}

func (s *KeyStore) add(k *storedKey) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.find(k.jwk.Kid()); i > -1 && k.jwk.Kid() != "" {
		s.keys = append(s.keys[:i], s.keys[i+1:]...)
	}
	s.keys = append(s.keys, k)
}

func (s *KeyStore) find(kid string) int {
	if len(s.keys) == 0 {
		return -1
	}
	if kid == "" {
		return 0
	}
	for i, k := range s.keys {
		if k.jwk.Kid() == kid {
			return i
		}
	}
	return -1
}

func (s *KeyStore) next(kid string) *storedKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(kid)
	if i == -1 {
		return nil
	}
	k := s.keys[i]
	s.keys = append(append(s.keys[:i:i], s.keys[i+1:]...), k)
	return k
}

// Get returns a key in turn; with a kid, the key with that kid. ok is false when there is
// none.
func (s *KeyStore) Get(kid string) (JWK, bool) {
	k := s.next(kid)
	if k == nil {
		return JWK{}, false
	}
	return k.jwk, true
}

// Keys is the JWK Set: public keys, or with includePrivate the keys as they are.
func (s *KeyStore) Keys(includePrivate bool) []JWK {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]JWK, 0, len(s.keys))
	for _, k := range s.keys {
		if includePrivate {
			out = append(out, JWK{k.jwk.Object()})
			continue
		}
		pub, err := PublicKey(k.jwk)
		if err != nil {
			continue
		}
		out = append(out, pub)
	}
	return out
}

// Len is the number of keys.
func (s *KeyStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.keys)
}
