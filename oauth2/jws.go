package oauth2

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	_ "crypto/sha256" // hashes for the signatures
	_ "crypto/sha512"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"mock/internal/jsonv"
)

func hashOf(alg string) crypto.Hash {
	switch alg[2:] {
	case "384":
		return crypto.SHA384
	case "512":
		return crypto.SHA512
	}
	return crypto.SHA256
}

// signJWT is jose's SignJWT(payload).setProtectedHeader(header).sign(key): a compact JWS.
func signJWT(header, payload *Object, s *signer) (string, error) {
	h, ok := jsonv.Stringify(toJSONValue(header))
	if !ok {
		return "", errors.New("JWS Protected Header has no JSON form")
	}
	p, ok := jsonv.Stringify(toJSONValue(payload))
	if !ok {
		return "", errors.New("JWT Claims Set has no JSON form")
	}
	input := b64.EncodeToString([]byte(h)) + "." + b64.EncodeToString([]byte(p))
	sig, err := s.sign([]byte(input))
	if err != nil {
		return "", err
	}
	return input + "." + b64.EncodeToString(sig), nil
}

func (s *signer) sign(data []byte) ([]byte, error) {
	switch key := s.key.(type) {
	case ed25519.PrivateKey:
		return ed25519.Sign(key, data), nil
	case *rsa.PrivateKey:
		h := hashOf(s.alg)
		d := h.New()
		d.Write(data)
		if s.alg[0] == 'P' {
			return rsa.SignPSS(rand.Reader, key, h, d.Sum(nil), &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash})
		}
		return rsa.SignPKCS1v15(nil, key, h, d.Sum(nil))
	case *ecdsa.PrivateKey:
		h := hashOf(s.alg)
		d := h.New()
		d.Write(data)
		r, sv, err := ecdsa.Sign(rand.Reader, key, d.Sum(nil))
		if err != nil {
			return nil, err
		}
		size := (key.Curve.Params().BitSize + 7) / 8
		out := make([]byte, 2*size)
		r.FillBytes(out[:size])
		sv.FillBytes(out[size:])
		return out, nil
	}
	return nil, fmt.Errorf("unsupported key %T", s.key)
}

// DecodeJWT reads the header and payload of a compact JWT without checking its signature.
func DecodeJWT(token string) (header, payload *Object, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, nil, errors.New("Invalid JWT")
	}
	dec := func(s string) (*Object, error) {
		b, err := b64.DecodeString(s)
		if err != nil {
			return nil, err
		}
		v, err := jsonv.Parse(string(b))
		if err != nil {
			return nil, err
		}
		o, ok := v.(*Object)
		if !ok {
			return nil, errors.New("Invalid JWT")
		}
		return o, nil
	}
	if header, err = dec(parts[0]); err != nil {
		return nil, nil, err
	}
	if payload, err = dec(parts[1]); err != nil {
		return nil, nil, err
	}
	return header, payload, nil
}

// VerifyJWT checks a token's signature with a key of the set (by "kid") and returns its
// payload.
func VerifyJWT(token string, keys []JWK) (*Object, error) {
	header, payload, err := DecodeJWT(token)
	if err != nil {
		return nil, err
	}
	kid, _ := header.Value("kid").(string)
	alg, _ := header.Value("alg").(string)
	parts := strings.Split(token, ".")
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		if k.Kid() != kid {
			continue
		}
		pub, err := publicKey(k.obj, alg)
		if err != nil {
			return nil, err
		}
		if verify(pub, alg, []byte(parts[0]+"."+parts[1]), sig) {
			return payload, nil
		}
		return nil, errors.New("signature verification failed")
	}
	return nil, errors.New("no applicable key found in the JSON Web Key Set")
}

func publicKey(o *Object, alg string) (crypto.PublicKey, error) {
	switch o.Value("kty") {
	case "RSA":
		n, ok1 := memberInt(o, "n")
		e, ok2 := memberInt(o, "e")
		if ok1 && ok2 {
			return &rsa.PublicKey{N: n, E: int(e.Int64())}, nil
		}
	case "EC":
		curve, _ := ecCurve(alg)
		x, ok1 := memberInt(o, "x")
		y, ok2 := memberInt(o, "y")
		if ok1 && ok2 {
			return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
		}
	case "OKP":
		x, ok := member(o, "x")
		if ok && len(x) == ed25519.PublicKeySize {
			return ed25519.PublicKey(x), nil
		}
	}
	return nil, errors.New("invalid key")
}

func verify(pub crypto.PublicKey, alg string, data, sig []byte) bool {
	switch key := pub.(type) {
	case ed25519.PublicKey:
		return ed25519.Verify(key, data, sig)
	case *rsa.PublicKey:
		h := hashOf(alg)
		d := h.New()
		d.Write(data)
		if alg[0] == 'P' {
			return rsa.VerifyPSS(key, h, d.Sum(nil), sig, &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash}) == nil
		}
		return rsa.VerifyPKCS1v15(key, h, d.Sum(nil), sig) == nil
	case *ecdsa.PublicKey:
		size := (key.Curve.Params().BitSize + 7) / 8
		if len(sig) != 2*size {
			return false
		}
		h := hashOf(alg)
		d := h.New()
		d.Write(data)
		r := new(big.Int).SetBytes(sig[:size])
		s := new(big.Int).SetBytes(sig[size:])
		return ecdsa.Verify(key, d.Sum(nil), r, s)
	}
	return false
}
