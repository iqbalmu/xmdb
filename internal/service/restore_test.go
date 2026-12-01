package service

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iqbalmu/xmdb/internal/progress"
)

func TestSplitNonEmptyLines(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"\n\n", ""},
		{"one", "one"},
		{"one\n", "one"},
		{"\nlead\n", "lead"},
		{"one\r\n\ntwo\r\n", "one|two"},
		{"a\nb\nc", "a|b|c"},
	}
	for _, tc := range cases {
		got := strings.Join(splitNonEmptyLines(tc.in), "|")
		if got != tc.want {
			t.Errorf("splitNonEmptyLines(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRestoreDatabaseMissingDatabase(t *testing.T) {
	newHomeStateManager(t)
	var stdout bytes.Buffer
	var msgs []string
	opts := RestoreOptions{OnProgress: func(msg string) { msgs = append(msgs, msg) }}

	_, _, _, err := RestoreDatabaseWithOptions(context.Background(), "docker", "ghost", "dump.sql", opts, &stdout)
	if err == nil || !strings.Contains(err.Error(), "database 'ghost' not found") {
		t.Fatalf("RestoreDatabaseWithOptions = %v, want not-found error", err)
	}
	if stdout.Len() != 0 || len(msgs) != 0 {
		t.Errorf("stdout = %q, progress = %v; want untouched", stdout.String(), msgs)
	}

	// The convenience wrapper must behave the same, including nil stdout.
	if _, _, _, err := RestoreDatabase(context.Background(), "docker", "ghost", "dump.sql", nil); err == nil || !strings.Contains(err.Error(), "database 'ghost' not found") {
		t.Errorf("RestoreDatabase = %v, want not-found error", err)
	}
}

func TestRestoreDatabaseRequiresRunningContainer(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	newFakeDockerManager(t, fakeDaemonConfig{running: false, status: "exited"})
	backup := filepath.Join(t.TempDir(), "dump.sql")
	if err := os.WriteFile(backup, []byte("SELECT 1;"), 0o600); err != nil {
		t.Fatal(err)
	}

	var msgs []string
	_, _, _, err := RestoreDatabaseWithOptions(context.Background(), "docker", "appdb", backup,
		RestoreOptions{NoSnapshot: true, OnProgress: func(msg string) { msgs = append(msgs, msg) }}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "database 'appdb' is not running") {
		t.Fatalf("RestoreDatabaseWithOptions = %v, want not-running error", err)
	}
	if len(msgs) != 0 {
		t.Errorf("progress messages = %v, want none", msgs)
	}
}

func TestRestoreDatabaseMissingBackupFile(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	called := false
	newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		exec: func(_ int, _ []string, _ string) fakeExecResult {
			called = true
			return fakeExecResult{}
		},
	})
	missing := filepath.Join(t.TempDir(), "absent.sql")

	_, _, _, err := RestoreDatabaseWithOptions(context.Background(), "docker", "appdb", missing, RestoreOptions{NoSnapshot: true}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "backup file not found") {
		t.Fatalf("RestoreDatabaseWithOptions = %v, want missing-file error", err)
	}
	if called {
		t.Error("exec was attempted for a missing backup file")
	}
}

func TestRestoreDatabaseStreamsBackupWithoutSnapshot(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	backup := filepath.Join(t.TempDir(), "dump.sql")
	payload := "INSERT INTO t VALUES (1);\n"
	if err := os.WriteFile(backup, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	var restoreCmd []string
	var restoreStdin string
	newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		status:  "running",
		exec: func(_ int, cmd []string, stdin string) fakeExecResult {
			restoreCmd = cmd
			restoreStdin = stdin
			return fakeExecResult{
				stdout:   "restore ok\n",
				stderr:   "warning: consider --single-transaction\n",
				exitCode: 0,
			}
		},
	})

	var events []progress.Event
	ctx := progress.WithSink(context.Background(), func(ev progress.Event) { events = append(events, ev) })
	var stdout bytes.Buffer
	path, size, stderr, err := RestoreDatabaseWithOptions(ctx, "docker", "appdb", backup,
		RestoreOptions{NoSnapshot: true}, &stdout)
	if err != nil {
		t.Fatalf("RestoreDatabaseWithOptions: %v", err)
	}
	if path != backup || size != int64(len(payload)) {
		t.Errorf("path/size = %q/%d, want %q/%d", path, size, backup, len(payload))
	}
	if stderr != "warning: consider --single-transaction\n" {
		t.Errorf("stderr = %q", stderr)
	}
	if stdout.String() != "restore ok\n" {
		t.Errorf("stdout = %q, want forwarded exec output", stdout.String())
	}
	if restoreStdin != payload {
		t.Errorf("exec stdin = %q, want %q", restoreStdin, payload)
	}
	if len(restoreCmd) == 0 || restoreCmd[0] != "psql" {
		t.Errorf("restore command = %q, want psql", restoreCmd)
	}

	var sawStep, sawDone, sawLog bool
	for _, ev := range events {
		if ev.Kind == progress.KindStep && ev.Message == "Restoring 'appdb'..." {
			sawStep = true
		}
		if ev.Kind == progress.KindDone && strings.HasPrefix(ev.Message, "Restored 'appdb' (") {
			sawDone = true
		}
		if ev.Kind == progress.KindLog && strings.Contains(ev.Message, "consider --single-transaction") {
			sawLog = true
		}
	}
	if !sawStep || !sawDone || !sawLog {
		t.Errorf("progress events = %+v, want step, done and stderr log", events)
	}
}

func TestRestoreDatabaseAutoSnapshotReportsProgress(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	backup := filepath.Join(t.TempDir(), "dump.sql")
	payload := "SELECT 1;\n"
	if err := os.WriteFile(backup, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}

	type execCall struct {
		cmd   []string
		stdin string
	}
	var calls []execCall
	newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		exec: func(index int, cmd []string, stdin string) fakeExecResult {
			calls = append(calls, execCall{cmd: cmd, stdin: stdin})
			if index == 0 {
				return fakeExecResult{stdout: "snapshot payload"}
			}
			return fakeExecResult{stdout: "restored\n"}
		},
	})

	var msgs []string
	_, _, _, err := RestoreDatabaseWithOptions(context.Background(), "docker", "appdb", backup,
		RestoreOptions{OnProgress: func(msg string) { msgs = append(msgs, msg) }}, io.Discard)
	if err != nil {
		t.Fatalf("RestoreDatabaseWithOptions: %v", err)
	}
	if len(msgs) != 2 || !strings.Contains(msgs[0], "Taking safety auto-snapshot before restore") ||
		!strings.Contains(msgs[1], "Saved safety snapshot 'auto-pre-restore-") {
		t.Fatalf("progress messages = %q, want snapshot notices", msgs)
	}
	if len(calls) != 2 || calls[0].cmd[0] != "pg_dump" || calls[0].stdin != "" ||
		calls[1].cmd[0] != "psql" || calls[1].stdin != payload {
		t.Errorf("exec calls = %+v, want dump then restore with backup on stdin", calls)
	}

	snapMgr, err := NewSnapshotManager()
	if err != nil {
		t.Fatal(err)
	}
	snaps, err := snapMgr.List("appdb")
	if err != nil || len(snaps) != 1 {
		t.Fatalf("snapshots = %d, err = %v, want 1", len(snaps), err)
	}
	if !snaps[0].Auto || snaps[0].Note != "auto safety snapshot before restore" {
		t.Errorf("snapshot = %+v, want auto safety snapshot", snaps[0])
	}
}
