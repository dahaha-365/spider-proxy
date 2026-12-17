package spiderproxy

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"strings"
)

// NormalizeHostname lowercases a hostname and removes trailing dots.
func NormalizeHostname(hostname string) string {
	return strings.TrimRight(strings.ToLower(hostname), ".")
}

// MatchPolicy selects the domain policy for a hostname. Exact matches win over
// suffix matches; among suffix matches the longest domain wins; remaining ties
// keep the first policy in file order. Suffix matching respects DNS label
// boundaries, so notexample.com does not match example.com.
func MatchPolicy(policies []Policy, hostname string) *Policy {
	host := NormalizeHostname(hostname)
	exactIndex := -1
	suffixIndex := -1
	suffixLength := -1
	for i := range policies {
		policy := &policies[i]
		domain := NormalizeHostname(policy.Domain)
		if domain == "" {
			continue
		}
		kind := policy.Match
		if kind == "" {
			kind = "suffix"
		}
		if kind == "exact" {
			if host == domain && exactIndex == -1 {
				exactIndex = i
			}
			continue
		}
		if len(domain) < suffixLength {
			continue
		}
		matches := host == domain || strings.HasSuffix(host, "."+domain)
		if matches && len(domain) > suffixLength {
			suffixIndex = i
			suffixLength = len(domain)
		}
	}
	if exactIndex >= 0 {
		return &policies[exactIndex]
	}
	if suffixIndex >= 0 {
		return &policies[suffixIndex]
	}
	return nil
}

// AffinityBucket returns SHA-256(sessionKey + "\n" + hostname + "\n" +
// policyVersion) first 4 bytes big-endian modulo candidateCount. The hostname
// is normalised (lowercased, trailing dots removed). It returns 0 when
// candidateCount is not positive.
func AffinityBucket(sessionKey, hostname string, policyVersion, candidateCount int) int {
	if candidateCount <= 0 {
		return 0
	}
	digest := sha256.Sum256([]byte(sessionKey + "\n" + NormalizeHostname(hostname) + "\n" + strconv.Itoa(policyVersion)))
	return int(binary.BigEndian.Uint32(digest[:4])) % candidateCount
}
