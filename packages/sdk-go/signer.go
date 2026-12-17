package spiderproxy

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"strings"
)

// ProtoVersion is the protocol version sent in X-SP-Version.
const ProtoVersion = "1"

// ProxyPath is the gateway endpoint path for Protocol V1 calls.
const ProxyPath = "/v1/proxy"

// CanonicalRequest builds the six-line SP1 canonical request string with no
// trailing newline. method is upper-cased.
func CanonicalRequest(method, path, timestamp, nonce, contentSHA256 string) string {
	return strings.Join([]string{
		"SP1",
		upperASCII(method),
		path,
		timestamp,
		nonce,
		contentSHA256,
	}, "\n")
}

// ComputeContentSHA256 returns the lowercase hex SHA-256 of body.
func ComputeContentSHA256(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// SignCanonical returns the base64url (no padding) HMAC-SHA256 of canonical
// keyed with secret.
func SignCanonical(secret, canonical string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(canonical))
	sum := mac.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum)
}

// VerifySignature compares an expected signature against a candidate in
// constant time.
func VerifySignature(secret, canonical, signature string) bool {
	expected := SignCanonical(secret, canonical)
	if len(expected) != len(signature) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(signature)) == 1
}

// SignInput holds the inputs for SignRequest.
type SignInput struct {
	Secret    string
	Method    string
	Path      string
	Timestamp string
	Nonce     string
	Body      []byte
}

// SignResult holds the signing outputs.
type SignResult struct {
	ContentSHA256 string
	Canonical     string
	Signature     string
}

// SignRequest hashes body and signs the canonical request.
func SignRequest(in SignInput) SignResult {
	contentSHA256 := ComputeContentSHA256(in.Body)
	canonical := CanonicalRequest(in.Method, in.Path, in.Timestamp, in.Nonce, contentSHA256)
	return SignResult{
		ContentSHA256: contentSHA256,
		Canonical:     canonical,
		Signature:     SignCanonical(in.Secret, canonical),
	}
}

// NewNonce returns 16 random bytes as 32 lowercase hex characters (128 bits of
// entropy). It panics if the system CSPRNG fails.
func NewNonce() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		panic("spiderproxy: crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(buf[:])
}

// BuildAuthHeadersInput holds the inputs for BuildAuthHeaders.
type BuildAuthHeadersInput struct {
	KeyID     string
	Secret    string
	Method    string
	Path      string
	Timestamp string
	Nonce     string
	Body      []byte
}

// BuildAuthHeaders returns the six Protocol V1 authentication headers. When
// Nonce is empty a fresh random nonce is generated.
func BuildAuthHeaders(in BuildAuthHeadersInput) map[string]string {
	nonce := in.Nonce
	if nonce == "" {
		nonce = NewNonce()
	}
	signed := SignRequest(SignInput{
		Secret:    in.Secret,
		Method:    in.Method,
		Path:      in.Path,
		Timestamp: in.Timestamp,
		Nonce:     nonce,
		Body:      in.Body,
	})
	return map[string]string{
		"X-SP-Version":        ProtoVersion,
		"X-SP-Key-Id":         in.KeyID,
		"X-SP-Timestamp":      in.Timestamp,
		"X-SP-Nonce":          nonce,
		"X-SP-Content-SHA256": signed.ContentSHA256,
		"X-SP-Signature":      signed.Signature,
	}
}
