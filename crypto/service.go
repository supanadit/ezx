// Package crypto hashes, encodes and generates random values for the
// application. It uses the Go standard library only.
package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// Service provides hashing and encoding operations.
type Service struct{}

// NewService returns a crypto Service.
func NewService() *Service { return &Service{} }

// Sha256 returns the hex SHA-256 digest of value.
func (s *Service) Sha256(value string) (string, error) {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:]), nil
}

// Sha256File returns the hex SHA-256 digest of the file at path.
func (s *Service) Sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Base64Encode encodes value as standard base64.
func (s *Service) Base64Encode(value string) (string, error) {
	return base64.StdEncoding.EncodeToString([]byte(value)), nil
}

// Base64Decode decodes standard base64 into a UTF-8 string.
func (s *Service) Base64Decode(value string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("crypto: invalid base64: %w", err)
	}
	return string(data), nil
}

// RandomHex returns n random bytes hex-encoded.
func (s *Service) RandomHex(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("crypto: n must be positive")
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
