package main

import (
	"crypto/subtle"
	"io"
	"os"

	logsv1 "github.com/tobib-dev/frnkstn-proto/logs/v1"
	"github.com/tobib-dev/frnkstn/api/internal/auth"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type LogsService struct {
	logsv1.UnimplementedLogsServiceServer
	filePath string
	token    string
}

func NewLogsService(filePath, token string) *LogsService {
	return &LogsService{filePath: filePath, token: token}
}

func (s *LogsService) GetLogs(req *logsv1.GetLogsRequest,
	stream grpc.ServerStreamingServer[logsv1.GetLogsResponse],
) error {
	token, err := auth.GetBearerToken(stream.Context())
	if err != nil || s.token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) != 1 {
		return status.Error(codes.Unauthenticated, "valid adapter token is required")
	}
	if req.GetOffset() < 0 {
		return status.Error(codes.InvalidArgument, "offset must not be negative")
	}
	// shortcut: offsets identify only the active file; reset them when adding log rotation.
	file, err := os.Open(s.filePath)
	if err != nil {
		return status.Error(codes.Internal, "failed to open log file")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return status.Error(codes.Internal, "failed to stat log file")
	}
	if req.GetOffset() > info.Size() {
		return status.Error(codes.OutOfRange, "offset exceeds log file size; restart at zero")
	}

	// Snapshot the size so concurrent requests cannot keep this stream alive indefinitely.
	offset := req.GetOffset()
	reader := io.NewSectionReader(file, offset, info.Size()-offset)
	buffer := make([]byte, 64*1024)
	for {
		if err := stream.Context().Err(); err != nil {
			return status.FromContextError(err).Err()
		}
		n, err := reader.Read(buffer)
		if n > 0 {
			offset += int64(n)
			if err := stream.Send(&logsv1.GetLogsResponse{Data: buffer[:n], NextOffset: offset}); err != nil {
				return err
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return status.Error(codes.Internal, "failed to read log file")
		}
	}
}
