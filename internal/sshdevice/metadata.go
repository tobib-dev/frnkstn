// Package sshdevice carries verified SSH identity across the private TUI/API boundary.
package sshdevice

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const KeepDevice = "x-ssh-keep-device"

func Context(ctx context.Context, fingerprint, secret string) context.Context {
	if fingerprint == "" {
		return ctx
	}
	// The -bin suffix lets gRPC encode arbitrary secret bytes for transport.
	return metadata.AppendToOutgoingContext(ctx, "x-ssh-key", fingerprint, "x-ssh-secret-bin", secret)
}

// VerifiedKey trusts only the SSH server, which verifies possession during SSH authentication.
func VerifiedKey(ctx context.Context, secret string) (string, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	keys := md.Get("x-ssh-key")
	if len(keys) == 0 {
		return "", nil
	}
	secrets := md.Get("x-ssh-secret-bin")
	if len(secret) < 32 || len(secrets) != 1 || subtle.ConstantTimeCompare([]byte(secret), []byte(secrets[0])) != 1 {
		return "", status.Error(codes.Unauthenticated, "untrusted SSH identity")
	}
	if len(keys) != 1 || !strings.HasPrefix(keys[0], "SHA256:") {
		return "", status.Error(codes.InvalidArgument, "invalid SSH fingerprint")
	}
	digest, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(keys[0], "SHA256:"))
	if err != nil || len(digest) != 32 {
		return "", status.Error(codes.InvalidArgument, "invalid SSH fingerprint")
	}
	return keys[0], nil
}
