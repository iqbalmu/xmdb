package commands

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/iqbalmu/xmdb/internal/progress"
)

func TestRunWithProgressNonTTY(t *testing.T) {
	var buf bytes.Buffer
	err := runWithProgress(context.Background(), cliProgressOpts{
		Verbose: false,
		Out:     &buf,
	}, func(ctx context.Context) error {
		progress.Step(ctx, "Pulling image...")
		progress.Log(ctx, "layer 1 downloading")
		progress.Done(ctx, "Pulled image")
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "==> Pulling image...") {
		t.Fatalf("expected step output, got %q", out)
	}
	if !strings.Contains(out, "✓ Pulled image") {
		t.Fatalf("expected done output, got %q", out)
	}
	if strings.Contains(out, "layer 1 downloading") {
		t.Fatalf("did not expect verbose log in non-verbose mode, got %q", out)
	}
}

func TestRunWithProgressVerbose(t *testing.T) {
	var buf bytes.Buffer
	err := runWithProgress(context.Background(), cliProgressOpts{
		Verbose: true,
		Out:     &buf,
	}, func(ctx context.Context) error {
		progress.Step(ctx, "Restoring...")
		progress.Log(ctx, "CREATE TABLE users;")
		return nil
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "CREATE TABLE users;") {
		t.Fatalf("expected verbose log output, got %q", out)
	}
}
