package sshdevice

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestVerifiedKey(t *testing.T) {
	secret := strings.Repeat("s", 32)
	key := "SHA256:" + strings.Repeat("A", 43)
	for _, tt := range []struct {
		name, secret string
		md           metadata.MD
		code         codes.Code
		key          string
	}{
		{name: "absent", secret: secret},
		{name: "verified", secret: secret, md: metadata.Pairs("x-ssh-key", key, "x-ssh-secret-bin", secret), key: key},
		{name: "forged", secret: secret, md: metadata.Pairs("x-ssh-key", key, "x-ssh-secret-bin", "wrong"), code: codes.Unauthenticated},
		{name: "disabled", md: metadata.Pairs("x-ssh-key", key, "x-ssh-secret-bin", secret), code: codes.Unauthenticated},
		{name: "malformed", secret: secret, md: metadata.Pairs("x-ssh-key", "SHA256:bad", "x-ssh-secret-bin", secret), code: codes.InvalidArgument},
		{name: "duplicate", secret: secret, md: metadata.Pairs("x-ssh-key", key, "x-ssh-key", key, "x-ssh-secret-bin", secret), code: codes.InvalidArgument},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := VerifiedKey(metadata.NewIncomingContext(context.Background(), tt.md), tt.secret)
			if status.Code(err) != tt.code || got != tt.key {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}
