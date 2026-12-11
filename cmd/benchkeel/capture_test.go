package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTimeoutCancelsAttachedWorker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "worker-survived")
	args := []string{"/bin/sh", "-c", "(sleep 0.30; touch \"$1\") & wait", "worker", path}
	_, err := observe(context.Background(), args, 70*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	time.Sleep(330 * time.Millisecond)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("worker survived deadline, stat result %v", err)
	}
}
