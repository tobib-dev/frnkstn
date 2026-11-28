package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	logsv1 "github.com/tobib-dev/frnkstn-proto/logs/v1"
	"github.com/tobib-dev/frnkstn/internal/rpclog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestGetLogs(t *testing.T) {
	data := bytes.Repeat([]byte("{\"message\":\"test\"}\n"), 10000)
	filePath := filepath.Join(t.TempDir(), "api.log")
	if err := os.WriteFile(filePath, data, 0600); err != nil {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name     string
		token    string
		disabled bool
		offset   int64
		code     codes.Code
	}{
		{name: "all", token: "adapter-secret"},
		{name: "resume", token: "adapter-secret", offset: 23},
		{name: "end", token: "adapter-secret", offset: int64(len(data))},
		{name: "missing token", code: codes.Unauthenticated},
		{name: "wrong token", token: "wrong", code: codes.Unauthenticated},
		{name: "disabled", token: "adapter-secret", disabled: true, code: codes.Unauthenticated},
		{name: "negative offset", token: "adapter-secret", offset: -1, code: codes.InvalidArgument},
		{name: "past end", token: "adapter-secret", offset: int64(len(data)) + 1, code: codes.OutOfRange},
	} {
		t.Run(test.name, func(t *testing.T) {
			listener := bufconn.Listen(1024 * 1024)
			defer listener.Close()
			recorded := make(chan []any, 1)
			server := grpc.NewServer(grpc.StatsHandler(rpclog.Handler{
				Log: func(_ string, fields ...any) { recorded <- fields },
			}))
			serviceToken := "adapter-secret"
			if test.disabled {
				serviceToken = ""
			}
			logsv1.RegisterLogsServiceServer(server, NewLogsService(filePath, serviceToken))
			go server.Serve(listener)
			defer server.Stop()
			conn, err := grpc.NewClient("passthrough:///logs",
				grpc.WithTransportCredentials(insecure.NewCredentials()),
				grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) {
					return listener.Dial()
				}),
			)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if test.token != "" {
				ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+test.token)
			}
			stream, err := logsv1.NewLogsServiceClient(conn).GetLogs(ctx,
				&logsv1.GetLogsRequest{Offset: test.offset})
			if err != nil {
				t.Fatal(err)
			}
			var got []byte
			for {
				chunk, err := stream.Recv()
				if err == io.EOF {
					err = nil
				}
				if chunk == nil {
					if status.Code(err) != test.code {
						t.Fatalf("status = %v, want %v", err, test.code)
					}
					break
				}
				got = append(got, chunk.GetData()...)
				if chunk.GetNextOffset() != test.offset+int64(len(got)) {
					t.Fatalf("incorrect resume offset: %d", chunk.GetNextOffset())
				}
			}
			if test.code == codes.OK && !bytes.Equal(got, data[test.offset:]) {
				t.Fatalf("received %d bytes, want %d", len(got), int64(len(data))-test.offset)
			}
			select {
			case fields := <-recorded:
				if fields[1] != logsv1.LogsService_GetLogs_FullMethodName ||
					fields[3] != "GetLogs" || fields[7] != test.code.String() {
					t.Fatalf("incorrect request metrics: %v", fields)
				}
			case <-ctx.Done():
				t.Fatal("request metrics were not recorded")
			}
		})
	}
}
