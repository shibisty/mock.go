package certinfo

import (
	"crypto/sha1"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
)

// skidOf is mkcert's subject key ID: SHA-1 of the public key bits.
func skidOf(spkiASN1 []byte) string {
	var spki struct {
		Algorithm        pkix.AlgorithmIdentifier
		SubjectPublicKey asn1.BitString
	}
	if _, err := asn1.Unmarshal(spkiASN1, &spki); err != nil {
		return ""
	}
	sum := sha1.Sum(spki.SubjectPublicKey.Bytes)
	return hex.EncodeToString(sum[:])
}
