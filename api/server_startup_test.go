package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAPIStopsWhenDatabaseConnectionFails(t *testing.T) {
	if os.Getenv("FRNKSTN_TEST_DATABASE_FAILURE") == "1" {
		main()
		return
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "-test.run=^TestAPIStopsWhenDatabaseConnectionFails$")
	cmd.Env = append(os.Environ(),
		"FRNKSTN_TEST_DATABASE_FAILURE=1",
		"SIGNING_KEY="+apiTestSigningKey,
		"API_PORT=0",
		"DB_URL=127.0.0.1:0",
		"DB_USER=test",
		"DB_PASSWORD=test",
		"SSH_DEVICE_SECRET=",
		"LOGFILE="+filepath.Join(t.TempDir(), "api.log"),
	)
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected startup to exit with code 1, got %v: %s", err, output)
	}
	if !strings.Contains(string(output), "failed to start Scylla DB session") ||
		strings.Contains(string(output), "panic:") {
		t.Fatalf("expected connection failure without a panic: %s", output)
	}
}
