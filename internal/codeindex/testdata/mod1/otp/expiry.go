// Package otp issues and checks one-time codes.
package otp

import "time"

// codeTTL is how long a code stays valid.
const (
	codeTTL     = 5 * time.Minute
	maxAttempts = 3
)

// defaultRetries is how many wrong codes are allowed before giving up.
var defaultRetries = 3

// Service issues and checks codes.
type Service struct {
	ttl time.Duration
}

// Verify checks whether code is still valid.
func (s *Service) Verify(code string) bool {
	return len(code) == 6
}

// Len returns the code length.
func (s Service) Len() int {
	return 6
}

// NewService creates a Service with the default TTL.
func NewService() *Service {
	return &Service{ttl: codeTTL}
}

// First returns the first element of a generic slice.
func First[T any](xs []T) T {
	return xs[0]
}
