package sshdevice

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestSecretOverGRPC(t *testing.T) {
	binarySecret := strings.Repeat("\x00\n\xff", 11)
	key := "SHA256:" + strings.Repeat("A", 43)
	for _, tt := range []struct {
		name, clientSecret, serverSecret string
		code                             codes.Code
	}{
		{name: "ascii", clientSecret: strings.Repeat("s", 32), serverSecret: strings.Repeat("s", 32)},
		{name: "binary", clientSecret: binarySecret, serverSecret: binarySecret},
		{name: "wrong binary secret", clientSecret: binarySecret, serverSecret: strings.Repeat("s", 32), code: codes.Unauthenticated},
	} {
		t.Run(tt.name, func(t *testing.T) {
			listener := bufconn.Listen(1024 * 1024)
			t.Cleanup(func() { _ = listener.Close() })
			server := grpc.NewServer(grpc.UnaryInterceptor(func(
				ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler,
			) (any, error) {
				verified, err := VerifiedKey(ctx, tt.serverSecret)
				if err != nil {
					return nil, err
				}
				if verified != key {
					return nil, status.Error(codes.Internal, "SSH fingerprint lost in transit")
				}
				return handler(ctx, req)
			}))
			healthpb.RegisterHealthServer(server, health.NewServer())
			t.Cleanup(server.Stop)
			go func() { _ = server.Serve(listener) }()
			conn, err := grpc.NewClient("passthrough:///ssh-device-test",
				grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
					return listener.DialContext(ctx)
				}))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = conn.Close() })
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, err = healthpb.NewHealthClient(conn).Check(
				Context(ctx, key, tt.clientSecret), &healthpb.HealthCheckRequest{})
			if status.Code(err) != tt.code {
				t.Fatalf("got %v, want status %v", err, tt.code)
			}
		})
	}
}
