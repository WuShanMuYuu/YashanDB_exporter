package collector

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// SQLNormalizer handles SQL normalization and fingerprint generation
type SQLNormalizer struct {
	mu sync.RWMutex
	// Regular expressions for normalization
	numberRegex   *regexp.Regexp
	stringRegex   *regexp.Regexp
	hexRegex      *regexp.Regexp
	whitespaceRegex *regexp.Regexp
}

// NewSQLNormalizer creates a new SQL normalizer
func NewSQLNormalizer() *SQLNormalizer {
	return &SQLNormalizer{
		// Match numeric literals (integers and decimals)
		numberRegex: regexp.MustCompile(`\b\d+(\.\d+)?\b`),
		// Match string literals (single quoted)
		stringRegex: regexp.MustCompile(`'[^']*'`),
		// Match hexadecimal literals
		hexRegex: regexp.MustCompile(`\b0x[0-9a-fA-F]+\b`),
		// Normalize whitespace
		whitespaceRegex: regexp.MustCompile(`\s+`),
	}
}

// Normalize normalizes a SQL query by replacing literals with placeholders
func (n *SQLNormalizer) Normalize(sql string) string {
	n.mu.RLock()
	defer n.mu.RUnlock()

	// Convert to uppercase for consistency
	normalized := strings.ToUpper(sql)
	
	// Replace string literals with ?
	normalized = n.stringRegex.ReplaceAllString(normalized, "?")
	
	// Replace hexadecimal literals with ?
	normalized = n.hexRegex.ReplaceAllString(normalized, "?")
	
	// Replace numeric literals with ?
	normalized = n.numberRegex.ReplaceAllString(normalized, "?")
	
	// Normalize whitespace
	normalized = n.whitespaceRegex.ReplaceAllString(normalized, " ")
	
	// Trim leading/trailing whitespace
	normalized = strings.TrimSpace(normalized)
	
	return normalized
}

// Fingerprint generates a fingerprint ID from normalized SQL
func (n *SQLNormalizer) Fingerprint(normalizedSQL string) string {
	hash := sha256.Sum256([]byte(normalizedSQL))
	// Return first 16 characters of hex-encoded hash
	return fmt.Sprintf("%x", hash)[:16]
}

// NormalizeAndFingerprint normalizes SQL and returns both normalized SQL and fingerprint
func (n *SQLNormalizer) NormalizeAndFingerprint(sql string) (string, string) {
	normalized := n.Normalize(sql)
	fingerprint := n.Fingerprint(normalized)
	return normalized, fingerprint
}

// SQLFingerprintStore stores the mapping between fingerprint IDs and normalized SQL
type SQLFingerprintStore struct {
	mu       sync.RWMutex
	fingerprints map[string]string // fingerprint_id -> normalized_sql
}

// NewSQLFingerprintStore creates a new SQL fingerprint store
func NewSQLFingerprintStore() *SQLFingerprintStore {
	return &SQLFingerprintStore{
		fingerprints: make(map[string]string),
	}
}

// Set stores a fingerprint mapping
func (s *SQLFingerprintStore) Set(fingerprintID, normalizedSQL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fingerprints[fingerprintID] = normalizedSQL
}

// Get retrieves a normalized SQL by fingerprint ID
func (s *SQLFingerprintStore) Get(fingerprintID string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sql, ok := s.fingerprints[fingerprintID]
	return sql, ok
}

// GetAll returns all fingerprint mappings
func (s *SQLFingerprintStore) GetAll() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	
	// Return a copy to avoid race conditions
	result := make(map[string]string, len(s.fingerprints))
	for k, v := range s.fingerprints {
		result[k] = v
	}
	return result
}

// Clear removes all stored fingerprints
func (s *SQLFingerprintStore) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fingerprints = make(map[string]string)
}
