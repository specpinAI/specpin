package api

import "specpin.dev/specpin/wire"

// The payloads now live in the wire module, shared with the server (step two,
// 01-wire). These aliases keep step one's code compiling unchanged.
type (
	DeviceRequest  = wire.DeviceRequest
	DeviceResponse = wire.DeviceResponse
	TokenRequest   = wire.TokenRequest
	TokenResponse  = wire.TokenResponse
	User           = wire.User
	Me             = wire.Me
)

// Codes the server sends in the envelope's "code" field.
const (
	CodeAuthorizationPending = wire.CodeAuthorizationPending
	CodeSlowDown             = wire.CodeSlowDown
	CodeAccessDenied         = wire.CodeAccessDenied
	CodeExpiredToken         = wire.CodeExpiredToken
	CodeNotAllowedForCLI     = wire.CodeNotAllowedForCLI
	CodeRepoNotConnected     = wire.CodeRepoNotConnected
	CodeNotAMember           = wire.CodeNotAMember
	CodeProjectNotFound      = wire.CodeProjectNotFound
	CodeUpgradeRequired      = wire.CodeUpgradeRequired
	CodeInvalidRemote        = wire.CodeInvalidRemote
)
