package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	sp "github.com/dahaha-365/spider-proxy/packages/sdk-go"
)

func failf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "contract hmac (go) FAILED: "+format+"\n", args...)
	os.Exit(1)
}

func check(cond bool, format string, args ...any) {
	if !cond {
		failf(format, args...)
	}
}

func repoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		failf("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
}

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

func main() {
	data, err := os.ReadFile(filepath.Join(repoRoot(), "packages", "protocol", "test-vectors", "hmac.json"))
	check(err == nil, "read hmac.json: %v", err)
	var file struct {
		Version int          `json:"version"`
		Vectors []hmacVector `json:"vectors"`
	}
	check(json.Unmarshal(data, &file) == nil, "parse hmac.json")
	check(file.Version == 1 && len(file.Vectors) > 0, "unexpected hmac vector file")

	checks := 0
	for _, vector := range file.Vectors {
		body := []byte(vector.Body)
		check(sp.ComputeContentSHA256(body) == vector.BodySHA256, "%s bodySha256", vector.ID)
		canonical := sp.CanonicalRequest(vector.Method, vector.Path, vector.Timestamp, vector.Nonce, vector.BodySHA256)
		check(canonical == vector.Canonical, "%s canonical", vector.ID)
		signed := sp.SignRequest(sp.SignInput{
			Secret:    vector.Secret,
			Method:    vector.Method,
			Path:      vector.Path,
			Timestamp: vector.Timestamp,
			Nonce:     vector.Nonce,
			Body:      body,
		})
		check(signed.ContentSHA256 == vector.BodySHA256, "%s signed content sha", vector.ID)
		check(signed.Signature == vector.Signature, "%s signature: got %s want %s", vector.ID, signed.Signature, vector.Signature)
		headers := sp.BuildAuthHeaders(sp.BuildAuthHeadersInput{
			KeyID:     "contract-key",
			Secret:    vector.Secret,
			Method:    vector.Method,
			Path:      vector.Path,
			Timestamp: vector.Timestamp,
			Nonce:     vector.Nonce,
			Body:      body,
		})
		expected := map[string]string{
			"X-SP-Version":        "1",
			"X-SP-Key-Id":         "contract-key",
			"X-SP-Timestamp":      vector.Timestamp,
			"X-SP-Nonce":          vector.Nonce,
			"X-SP-Content-SHA256": vector.BodySHA256,
			"X-SP-Signature":      vector.Signature,
		}
		check(len(headers) == len(expected), "%s header count = %d", vector.ID, len(headers))
		for name, want := range expected {
			check(headers[name] == want, "%s header %s = %q, want %q", vector.ID, name, headers[name], want)
		}
		check(sp.VerifySignature(vector.Secret, canonical, headers["X-SP-Signature"]), "%s verify", vector.ID)
		check(!sp.VerifySignature(vector.Secret+"-wrong", canonical, headers["X-SP-Signature"]), "%s wrong key must fail", vector.ID)
		checks += 8
	}
	check(regexp.MustCompile("^[0-9a-f]{32}$").MatchString(sp.NewNonce()), "nonce format")
	checks++
	fmt.Printf("ok hmac (go): %d checks passed across %d vectors\n", checks, len(file.Vectors))
}
