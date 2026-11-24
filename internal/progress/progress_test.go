package progress

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestContextSinkAndHelpers(t *testing.T) {
	var events []Event
	ctx := WithSink(context.Background(), func(ev Event) {
		events = append(events, ev)
	})

	Step(ctx, "Pulling image...")
	Update(ctx, "Pulling image...", "50 / 100 MB", 50, true, 50, 100)
	Log(ctx, "layer abc downloading\n")
	Done(ctx, "Pulled image")

	if len(events) != 4 {
		t.Fatalf("expected 4 events, got %d", len(events))
	}
	if events[0].Kind != KindStep || events[1].Kind != KindProgress || events[2].Kind != KindLog || events[3].Kind != KindDone {
		t.Fatalf("unexpected event kinds: %+v", events)
	}
	if events[2].Message != "layer abc downloading" {
		t.Fatalf("expected trimmed log line, got %q", events[2].Message)
	}
}

func TestCountingReader(t *testing.T) {
	var events []Event
	ctx := WithSink(context.Background(), func(ev Event) {
		events = append(events, ev)
	})

	data := bytes.Repeat([]byte("a"), 2048)
	cr := NewCountingReader(ctx, bytes.NewReader(data), int64(len(data)), "Restoring...")
	out, err := io.ReadAll(cr)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if len(out) != len(data) {
		t.Fatalf("expected %d bytes, got %d", len(data), len(out))
	}
	if len(events) == 0 {
		t.Fatal("expected at least one progress event")
	}
	last := events[len(events)-1]
	if !last.HasPercent || last.Percent != 100 {
		t.Fatalf("expected final event at 100%%, got %+v", last)
	}
}

func TestLineWriter(t *testing.T) {
	var logs []string
	ctx := WithSink(context.Background(), func(ev Event) {
		if ev.Kind == KindLog {
			logs = append(logs, ev.Message)
		}
	})

	lw := NewLineWriter(ctx)
	_, _ = lw.Write([]byte("first "))
	_, _ = lw.Write([]byte("line\nsecond line\ntrail"))
	lw.Flush()

	if len(logs) != 3 {
		t.Fatalf("expected 3 log lines, got %d (%v)", len(logs), logs)
	}
	if logs[0] != "first line" || logs[1] != "second line" || logs[2] != "trail" {
		t.Fatalf("unexpected log lines: %v", logs)
	}
}

func TestRenderBar(t *testing.T) {
	bar := RenderBar(50, 10)
	if !strings.HasPrefix(bar, "[") || !strings.HasSuffix(bar, "]") {
		t.Fatalf("unexpected bar format: %q", bar)
	}
	if strings.Count(bar, "█") != 5 || strings.Count(bar, "░") != 5 {
		t.Fatalf("expected 5 filled and 5 empty blocks, got %q", bar)
	}
}
