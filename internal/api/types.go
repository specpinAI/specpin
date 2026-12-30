package api

import "time"

// Copied from SpecpinBackend's dto package for phase 0. A shared wire
// package replaces these in phase 1. Keep the JSON names in step with the
// backend by hand until then.

// DeviceRequest is the body of POST /auth/cli/device.
type DeviceRequest struct {
	ClientName string `json:"client_name"`
	OS         string `json:"os"`
	Version    string `json:"version"`
}

// DeviceResponse is what POST /auth/cli/device returns.
type DeviceResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	Interval                int    `json:"interval"`   // seconds between polls
	ExpiresIn               int    `json:"expires_in"` // seconds
}

// TokenRequest is the body of POST /auth/cli/token.
type TokenRequest struct {
	DeviceCode string `json:"device_code"`
}

// TokenResponse is what POST /auth/cli/token returns once approved.
type TokenResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	TokenID     string    `json:"token_id"`
	ExpiresAt   time.Time `json:"expires_at"`
	User        User      `json:"user"`
}

// User is the person a token belongs to.
type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// Me is what GET /api/v1/me returns (dto.MeResponse).
type Me struct {
	ID        string  `json:"id"`
	Email     string  `json:"email"`
	Name      string  `json:"name"`
	AvatarURL *string `json:"avatar_url"`
	Provider  string  `json:"provider"`
}

// Error codes the device flow returns (RFC 8628, section 3.5).
const (
	CodeAuthorizationPending = "authorization_pending"
	CodeSlowDown             = "slow_down"
	CodeAccessDenied         = "access_denied"
	CodeExpiredToken         = "expired_token"
	CodeNotAllowedForCLI     = "not_allowed_for_cli"
)
