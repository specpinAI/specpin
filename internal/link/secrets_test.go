package link

import (
	"strings"
	"testing"
)

func TestScanSecretsDetectsAWSAccessKey(t *testing.T) {
	found := ScanSecrets("const key = \"AKIAIOSFODNN7EXAMPLE\"\n")
	if len(found) != 1 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsDetectsPrivateKey(t *testing.T) {
	found := ScanSecrets("-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\n-----END RSA PRIVATE KEY-----\n")
	if len(found) != 1 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsDetectsGitHubToken(t *testing.T) {
	found := ScanSecrets(`token := "ghp_` + strings.Repeat("a", 36) + "\"\n")
	if len(found) != 1 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsDetectsSlackToken(t *testing.T) {
	found := ScanSecrets(`slackToken := "xoxb-1234567890-abcdefg"` + "\n")
	if len(found) != 1 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsDetectsGenericSecret(t *testing.T) {
	found := ScanSecrets(`password: "superSecretValue123"` + "\n")
	if len(found) != 1 {
		t.Fatalf("got %v", found)
	}
}

func TestNoFalsePositiveOnPlaceholder(t *testing.T) {
	found := ScanSecrets(`password: "<your password>"` + "\n")
	if len(found) != 0 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsReportsLineNumber(t *testing.T) {
	found := ScanSecrets("line one\nline two\nconst key = \"AKIAIOSFODNN7EXAMPLE\"\n")
	if len(found) != 1 || found[0].Line != 3 {
		t.Fatalf("got %v", found)
	}
}

func TestScanSecretsCleanTextFindsNothing(t *testing.T) {
	found := ScanSecrets("package x\n\nfunc F() int { return 1 }\n")
	if len(found) != 0 {
		t.Fatalf("got %v", found)
	}
}
