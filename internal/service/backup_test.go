package service

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/iqbalmu/xmdb/internal/progress"
)

func TestBackupDatabaseMissingDatabase(t *testing.T) {
	newHomeStateManager(t)
	out := filepath.Join(t.TempDir(), "out.sql")

	path, size, stderr, err := BackupDatabase(context.Background(), "docker", "ghost", out)
	if err == nil || !strings.Contains(err.Error(), "database 'ghost' not found") {
		t.Fatalf("BackupDatabase = %v, want not-found error", err)
	}
	if path != "" || size != 0 || stderr != "" {
		t.Errorf("returns = (%q, %d, %q), want zero values", path, size, stderr)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("output file created for a missing database: %v", err)
	}
}

func TestBackupDatabaseRequiresRunningContainer(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	newFakeDockerManager(t, fakeDaemonConfig{running: false, status: "exited"})
	out := filepath.Join(t.TempDir(), "out.sql")

	_, _, _, err := BackupDatabase(context.Background(), "docker", "appdb", out)
	if err == nil || !strings.Contains(err.Error(), "database 'appdb' is not running") {
		t.Fatalf("BackupDatabase = %v, want not-running error", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("output file created for a stopped container: %v", err)
	}
}

func TestBackupDatabaseWritesSnapshotDump(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	payload := "CREATE TABLE t (id int);\n"
	warning := "notice: no owner\n"
	var commands [][]string
	newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		status:  "running",
		exec: func(_ int, cmd []string, stdin string) fakeExecResult {
			commands = append(commands, cmd)
			if stdin != "" {
				t.Errorf("dump exec unexpectedly received stdin %q", stdin)
			}
			return fakeExecResult{stdout: payload, stderr: warning}
		},
	})
	out := filepath.Join(t.TempDir(), "dump.sql")

	var events []progress.Event
	ctx := progress.WithSink(context.Background(), func(ev progress.Event) { events = append(events, ev) })
	path, size, stderr, err := BackupDatabase(ctx, "docker", "appdb", out)
	if err != nil {
		t.Fatalf("BackupDatabase: %v", err)
	}
	if path != out {
		t.Errorf("path = %q, want %q", path, out)
	}
	if size != int64(len(payload)) {
		t.Errorf("size = %d, want %d", size, len(payload))
	}
	if stderr != warning {
		t.Errorf("stderr = %q, want %q", stderr, warning)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Errorf("file contents = %q, want %q", got, payload)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o077 != 0 {
			t.Errorf("backup file is group/world accessible: %v", fi.Mode().Perm())
		}
	}
	if len(commands) != 1 || len(commands[0]) == 0 || commands[0][0] != "pg_dump" {
		t.Errorf("exec commands = %q, want one pg_dump", commands)
	}
	var sawStep, sawDone bool
	for _, ev := range events {
		if ev.Kind == progress.KindStep && ev.Message == "Backing up 'appdb'..." {
			sawStep = true
		}
		if ev.Kind == progress.KindDone && strings.HasPrefix(ev.Message, "Backup saved (") {
			sawDone = true
		}
	}
	if !sawStep || !sawDone {
		t.Errorf("progress events = %+v, want step and done", events)
	}
}

func TestBackupDatabaseRemovesFileOnDumpFailure(t *testing.T) {
	mgr := newHomeStateManager(t)
	saveTestDatabase(t, mgr, "appdb", "postgres")
	newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		exec: func(_ int, _ []string, _ string) fakeExecResult {
			return fakeExecResult{stderr: "pg_dump: permission denied\n", exitCode: 3}
		},
	})
	out := filepath.Join(t.TempDir(), "failed.sql")

	_, _, _, err := BackupDatabase(context.Background(), "docker", "appdb", out)
	if err == nil || !strings.Contains(err.Error(), "creating backup (exit 3)") || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("BackupDatabase = %v, want exit-code error", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Errorf("partial backup left behind: %v", err)
	}
}

func TestBackupDatabaseDefaultFileName(t *testing.T) {
	for _, tc := range []struct{ provider, pattern string }{
		{"postgres", "backup_appdb_*.sql"},
		{"mongodb", "backup_appdb_*.archive.gz"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			mgr := newHomeStateManager(t)
			saveTestDatabase(t, mgr, "appdb", tc.provider)
			newFakeDockerManager(t, fakeDaemonConfig{
				running: true,
				exec: func(_ int, _ []string, _ string) fakeExecResult {
					return fakeExecResult{stdout: "payload"}
				},
			})

			path, size, _, err := BackupDatabase(context.Background(), "docker", "appdb", "")
			if err != nil {
				t.Fatalf("BackupDatabase: %v", err)
			}
			if filepath.Dir(path) != dir || size != int64(len("payload")) {
				t.Errorf("path/size = %q/%d, want %q/%d", path, size, dir, len("payload"))
			}
			matches, err := filepath.Glob(filepath.Join(dir, tc.pattern))
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != 1 || matches[0] != path {
				t.Errorf("files = %q, want exactly [%s]", matches, path)
			}
		})
	}
}
