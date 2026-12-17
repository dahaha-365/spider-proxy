package spiderproxy

import (
	"regexp"
	"strings"
	"testing"
)

type hmacVector struct {
	ID         string `json:"id"`
	Secret     string `json:"secret"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Timestamp  string `json:"timestamp"`
	Nonce      string `json:"nonce"`
	Body       string `json:"body"`
	BodySHA256 string `json:"bodySha256"`
	Canonical  string `json:"canonical"`
	Signature  string `json:"signature"`
}

type hmacVectorFile struct {
	Version int          `json:"version"`
	Vectors []hmacVector `json:"vectors"`
}

func loadHMACVectors(t *testing.T) []hmacVector {
	t.Helper()
	var file hmacVectorFile
	readJSONFile(t, repoPath(t, "packages", "protocol", "test-vectors", "hmac.json"), &file)
	if file.Version != 1 || len(file.Vectors) == 0 {
		t.Fatalf("unexpected hmac vector file: version=%d vectors=%d", file.Version, len(file.Vectors))
	}
	return file.Vectors
}

func TestSignerSharedVectors(t *testing.T) {
	vectors := loadHMACVectors(t)
	for _, vector := range vectors {
		t.Run(vector.ID, func(t *testing.T) {
			body := []byte(vector.Body)
			if got := ComputeContentSHA256(body); got != vector.BodySHA256 {
				t.Fatalf("bodySha256 = %s, want %s", got, vector.BodySHA256)
			}
			canonical := CanonicalRequest(vector.Method, vector.Path, vector.Timestamp, vector.Nonce, vector.BodySHA256)
			if canonical != vector.Canonical {
				t.Fatalf("canonical = %q, want %q", canonical, vector.Canonical)
			}
			signed := SignRequest(SignInput{
				Secret:    vector.Secret,
				Method:    vector.Method,
				Path:      vector.Path,
				Timestamp: vector.Timestamp,
				Nonce:     vector.Nonce,
				Body:      body,
			})
			if signed.ContentSHA256 != vector.BodySHA256 {
				t.Fatalf("signed content sha = %s, want %s", signed.ContentSHA256, vector.BodySHA256)
			}
			if signed.Canonical != vector.Canonical {
				t.Fatalf("signed canonical mismatch")
			}
			if signed.Signature != vector.Signature {
				t.Fatalf("signature = %s, want %s", signed.Signature, vector.Signature)
			}
			headers := BuildAuthHeaders(BuildAuthHeadersInput{
				KeyID:     "contract-key",
				Secret:    vector.Secret,
				Method:    vector.Method,
				Path:      vector.Path,
				Timestamp: vector.Timestamp,
				Nonce:     vector.Nonce,
				Body:      body,
			})
			want := map[string]string{
				"X-SP-Version":        "1",
				"X-SP-Key-Id":         "contract-key",
				"X-SP-Timestamp":      vector.Timestamp,
				"X-SP-Nonce":          vector.Nonce,
				"X-SP-Content-SHA256": vector.BodySHA256,
				"X-SP-Signature":      vector.Signature,
			}
			if len(headers) != len(want) {
				t.Fatalf("headers = %v, want %d entries", headers, len(want))
			}
			for name, value := range want {
				if headers[name] != value {
					t.Fatalf("header %s = %q, want %q", name, headers[name], value)
				}
			}
			if !VerifySignature(vector.Secret, canonical, headers["X-SP-Signature"]) {
				t.Fatal("VerifySignature returned false for a valid signature")
			}
		})
	}
}

func TestSignerTamperingAndKeyErrors(t *testing.T) {
	vectors := loadHMACVectors(t)
	vector := vectors[0]
	canonical := CanonicalRequest(vector.Method, vector.Path, vector.Timestamp, vector.Nonce, vector.BodySHA256)

	if VerifySignature("wrong-secret", canonical, vector.Signature) {
		t.Fatal("signature verified with the wrong secret")
	}
	// Signature is padded/bad length.
	if VerifySignature(vector.Secret, canonical, vector.Signature+"=") {
		t.Fatal("signature verified with appended padding")
	}
	if VerifySignature(vector.Secret, canonical+"\n", vector.Signature) {
		t.Fatal("signature verified for a canonical string with trailing newline")
	}
	tampered := []byte(vector.Signature)
	if tampered[0] == 'A' {
		tampered[0] = 'B'
	} else {
		tampered[0] = 'A'
	}
	if VerifySignature(vector.Secret, canonical, string(tampered)) {
		t.Fatal("tampered signature verified")
	}
	// Modified body content changes the content hash and signature.
	signed := SignRequest(SignInput{
		Secret:    vector.Secret,
		Method:    vector.Method,
		Path:      vector.Path,
		Timestamp: vector.Timestamp,
		Nonce:     vector.Nonce,
		Body:      []byte(vector.Body + "x"),
	})
	if signed.Signature == vector.Signature {
		t.Fatal("modified body produced identical signature")
	}
	if signed.ContentSHA256 == vector.BodySHA256 {
		t.Fatal("modified body produced identical content hash")
	}
}

func TestSignerCanonicalDetails(t *testing.T) {
	canonical := CanonicalRequest("post", "/v1/proxy", "1700000000", "abc", "deadbeef")
	if strings.HasSuffix(canonical, "\n") {
		t.Fatal("canonical request must not have a trailing newline")
	}
	lines := strings.Split(canonical, "\n")
	if len(lines) != 6 {
		t.Fatalf("canonical lines = %d, want 6", len(lines))
	}
	if lines[0] != "SP1" || lines[1] != "POST" || lines[2] != "/v1/proxy" {
		t.Fatalf("unexpected canonical header lines: %v", lines[:3])
	}
	if got := ComputeContentSHA256(nil); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("empty sha256 = %s", got)
	}
	if got := ComputeContentSHA256([]byte("")); got != ComputeContentSHA256(nil) {
		t.Fatal("nil and empty bodies must hash identically")
	}
}

func TestNewNonce(t *testing.T) {
	pattern := regexp.MustCompile("^[0-9a-f]{32}$")
	seen := make(map[string]struct{}, 64)
	for i := 0; i < 64; i++ {
		nonce := NewNonce()
		if !pattern.MatchString(nonce) {
			t.Fatalf("nonce %q does not match 32 lowercase hex characters", nonce)
		}
		if _, dup := seen[nonce]; dup {
			t.Fatalf("duplicate nonce generated: %s", nonce)
		}
		seen[nonce] = struct{}{}
	}
}

func TestBuildAuthHeadersGeneratesNonce(t *testing.T) {
	body := []byte("{\"hello\":\"world\"}")
	headers := BuildAuthHeaders(BuildAuthHeadersInput{
		KeyID:     "key-1",
		Secret:    "secret-1",
		Method:    "POST",
		Path:      "/v1/proxy",
		Timestamp: "1700000000",
		Body:      body,
	})
	nonce := headers["X-SP-Nonce"]
	if !regexp.MustCompile("^[0-9a-f]{32}$").MatchString(nonce) {
		t.Fatalf("generated nonce %q invalid", nonce)
	}
	canonical := CanonicalRequest("POST", "/v1/proxy", "1700000000", nonce, headers["X-SP-Content-SHA256"])
	if !VerifySignature("secret-1", canonical, headers["X-SP-Signature"]) {
		t.Fatal("generated auth headers do not verify")
	}
	signaturePattern := regexp.MustCompile("^[A-Za-z0-9_-]+$")
	if !signaturePattern.MatchString(headers["X-SP-Signature"]) {
		t.Fatalf("signature %q is not base64url without padding", headers["X-SP-Signature"])
	}
}
