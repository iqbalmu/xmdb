package service

import (
	"context"
	"strings"
	"testing"

	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

func TestCloneDatabaseValidatesBeforeTouchingDocker(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")

	cases := []struct {
		name    string
		prepare func(t *testing.T, mgr *state.Manager)
		opts    CloneOptions
		want    string
	}{
		{
			name: "invalid target name",
			opts: CloneOptions{SourceName: "src", TargetName: "../escape"},
			want: "use letters, digits",
		},
		{
			name: "existing target",
			prepare: func(t *testing.T, mgr *state.Manager) {
				saveTestDatabase(t, mgr, "src", "postgres")
				saveTestDatabase(t, mgr, "taken", "postgres")
			},
			opts: CloneOptions{SourceName: "src", TargetName: "taken"},
			want: "already exists",
		},
		{
			name: "missing source",
			opts: CloneOptions{SourceName: "ghost", TargetName: "newdb"},
			want: "source database 'ghost' not found",
		},
		{
			name: "unsupported source provider",
			prepare: func(t *testing.T, mgr *state.Manager) {
				saveTestDatabase(t, mgr, "src", "bogus")
			},
			opts: CloneOptions{SourceName: "src", TargetName: "newdb"},
			want: "unsupported provider 'bogus'",
		},
		{
			name: "invalid version",
			prepare: func(t *testing.T, mgr *state.Manager) {
				saveTestDatabase(t, mgr, "src", "postgres")
			},
			opts: CloneOptions{SourceName: "src", TargetName: "newdb", Version: "9/bad"},
			want: "use letters, digits",
		},
		{
			name: "invalid group",
			prepare: func(t *testing.T, mgr *state.Manager) {
				saveTestDatabase(t, mgr, "src", "postgres")
			},
			opts: CloneOptions{SourceName: "src", TargetName: "newdb", GroupSet: true, Group: "bad/group"},
			want: "use letters, digits",
		},
		{
			name: "missing snapshot",
			prepare: func(t *testing.T, mgr *state.Manager) {
				saveTestDatabase(t, mgr, "src", "postgres")
			},
			opts: CloneOptions{SourceName: "src", TargetName: "newdb", FromSnapshot: "nope"},
			want: "snapshot 'nope' not found for database 'src'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newHomeStateManager(t)
			if tc.prepare != nil {
				tc.prepare(t, mgr)
			}
			var msgs []string
			db, cfg, err := CloneDatabase(context.Background(), "docker", mgr, tc.opts,
				func(msg string) { msgs = append(msgs, msg) })
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CloneDatabase = %v, want error containing %q", err, tc.want)
			}
			if db != nil || cfg != nil {
				t.Errorf("returns = (%+v, %+v), want nil", db, cfg)
			}
			if len(msgs) != 0 {
				t.Errorf("progress messages = %v, want none", msgs)
			}
		})
	}
}

func TestStreamCloneDataStreamsDumpIntoTarget(t *testing.T) {
	dumpPayload := "CREATE TABLE t (id int);\n"
	var dumpCmd, restoreCmd []string
	var restoreStdin string
	dm := newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		stdinLen: func(cmd []string) int {
			if cmd[0] == "psql" {
				return len(dumpPayload)
			}
			return 0
		},
		exec: func(_ int, cmd []string, stdin string) fakeExecResult {
			switch cmd[0] {
			case "pg_dump":
				dumpCmd = cmd
				if stdin != "" {
					t.Errorf("dump unexpectedly received stdin %q", stdin)
				}
				return fakeExecResult{stdout: dumpPayload, stderr: "dump warning\n"}
			case "psql":
				restoreCmd = cmd
				restoreStdin = stdin
				return fakeExecResult{stdout: "clone ok\n"}
			default:
				t.Errorf("unexpected command %q", cmd)
				return fakeExecResult{}
			}
		},
	})

	prov, err := providers.For("postgres")
	if err != nil {
		t.Fatal(err)
	}
	snapProv, ok := providers.AsSnapshot(prov)
	if !ok {
		t.Fatal("postgres provider must support streaming clone")
	}
	src := &state.Database{Name: "src", ContainerName: "xmdb_src", DatabaseName: "src", Port: 15431, RootPassword: "pw"}
	target := &state.Database{Name: "targetdb", ContainerName: "xmdb_targetdb", DatabaseName: "targetdb", Port: 15432, RootPassword: "pw"}

	if err := streamCloneData(context.Background(), dm, snapProv, src, target); err != nil {
		t.Fatalf("streamCloneData: %v", err)
	}
	if !strings.Contains(strings.Join(dumpCmd, " "), "--no-owner") {
		t.Errorf("dump command = %q, want pg_dump with --no-owner", dumpCmd)
	}
	if !strings.Contains(strings.Join(restoreCmd, " "), "ON_ERROR_STOP=1") {
		t.Errorf("restore command = %q, want psql with ON_ERROR_STOP", restoreCmd)
	}
	if restoreStdin != dumpPayload {
		t.Errorf("restore stdin = %q, want %q", restoreStdin, dumpPayload)
	}
}

func TestStreamCloneDataReportsRestoreFailure(t *testing.T) {
	dm := newFakeDockerManager(t, fakeDaemonConfig{
		running: true,
		exec: func(_ int, _ []string, _ string) fakeExecResult {
			return fakeExecResult{stdout: "payload"}
		},
		failExecCreate: func(cmd []string) bool { return cmd[0] == "psql" },
	})

	prov, _ := providers.For("postgres")
	snapProv, _ := providers.AsSnapshot(prov)
	src := &state.Database{Name: "src", ContainerName: "xmdb_src", DatabaseName: "src", Port: 15431}
	target := &state.Database{Name: "targetdb", ContainerName: "xmdb_targetdb", DatabaseName: "targetdb", Port: 15432}

	err := streamCloneData(context.Background(), dm, snapProv, src, target)
	if err == nil || !strings.Contains(err.Error(), "restoring into target 'targetdb'") {
		t.Fatalf("streamCloneData = %v, want restore error", err)
	}
}
