package service

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

func TestProvisionValidators(t *testing.T) {
	mgr, err := state.NewManagerAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.Save(&state.Database{Name: "taken", Port: 15432}); err != nil {
		t.Fatal(err)
	}

	checkMany := func(label string, validate func(string) error, valid, invalid []string) {
		t.Helper()
		for _, s := range valid {
			if err := validate(s); err != nil {
				t.Errorf("%s: %q rejected: %v", label, s, err)
			}
		}
		for _, s := range invalid {
			if err := validate(s); err == nil {
				t.Errorf("%s: %q accepted", label, s)
			}
		}
	}

	checkMany("DBNameValidator", DBNameValidator(mgr),
		[]string{"app", "app.db", "app-db_1", strings.Repeat("a", 50)},
		[]string{"", "-lead", ".lead", "has space", "slash/name", strings.Repeat("a", 51)})
	if err := DBNameValidator(mgr)("taken"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("DBNameValidator(existing) = %v, want already exists", err)
	}

	checkMany("VersionValidator", VersionValidator,
		[]string{"16", "8.0.1", "v1-alpha_2"},
		[]string{"", "-bad", "bad/version", "with space"})

	checkMany("IdentifierValidator", IdentifierValidator,
		[]string{"dev_user", "A_1", strings.Repeat("x", 32)},
		[]string{"", "a-b", "has space", strings.Repeat("x", 33)})

	checkMany("RequiredText", RequiredText, []string{"x", " x "}, []string{"", " \t ", "\n"})

	checkMany("GroupValidator", GroupValidator,
		[]string{"work", "Dev Team", "a.b_c-1", " work ", strings.Repeat("g", 30)},
		[]string{"", "-lead", "has/slash", "tab\there", strings.Repeat("g", 31)})
}

func TestPortValidatorAndManagedPortOwner(t *testing.T) {
	mgr, err := state.NewManagerAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*state.Database{
		{Name: "alpha", Port: 20001},
		{Name: "beta", Port: 20002},
	} {
		if err := mgr.Save(db); err != nil {
			t.Fatal(err)
		}
	}

	if owner := ManagedPortOwner(mgr, 20002); owner != "beta" {
		t.Errorf("ManagedPortOwner(20002) = %q, want beta", owner)
	}
	if owner := ManagedPortOwner(mgr, 20999); owner != "" {
		t.Errorf("ManagedPortOwner(20999) = %q, want empty", owner)
	}

	validate := PortValidator(mgr)
	for _, s := range []string{"", "abc", "0", "-1", "65536"} {
		if err := validate(s); err == nil || !strings.Contains(err.Error(), "port must be a number") {
			t.Errorf("PortValidator(%q) = %v, want range error", s, err)
		}
	}
	if err := validate("20001"); err == nil || !strings.Contains(err.Error(), "already used by database 'alpha'") {
		t.Errorf("PortValidator(managed) = %v, want owner error", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if !PortInUse(port) {
		t.Fatalf("PortInUse(%d) = false with a live listener", port)
	}
	if err := validate(strconv.Itoa(port)); err == nil || !strings.Contains(err.Error(), "in use by another process") {
		t.Errorf("PortValidator(occupied) = %v, want in-use error", err)
	}

	freePort := 45123
	if PortInUse(freePort) {
		t.Skipf("port %d unexpectedly occupied", freePort)
	}
	if err := validate(strconv.Itoa(freePort)); err != nil {
		t.Errorf("PortValidator(free) = %v, want nil", err)
	}
	if got := NextFreePort(mgr, 20001); got != 20003 {
		t.Errorf("NextFreePort(20001) = %d, want 20003", got)
	}
}

func TestKnownGroupsAndPortAvailabilityRows(t *testing.T) {
	mgr, err := state.NewManagerAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if groups := KnownGroups(mgr); groups != nil {
		t.Errorf("KnownGroups(empty) = %v, want nil", groups)
	}
	for _, db := range []*state.Database{
		{Name: "a", Port: 21001, Group: "work"},
		{Name: "b", Port: 21002, Group: "dev"},
		{Name: "c", Port: 21003, Group: "work"},
		{Name: "d", Port: 21004},
	} {
		if err := mgr.Save(db); err != nil {
			t.Fatal(err)
		}
	}
	groups := KnownGroups(mgr)
	if strings.Join(groups, ",") != "dev,work" {
		t.Errorf("KnownGroups = %v, want [dev work]", groups)
	}

	rows := PortAvailabilityRows(mgr, 21001, 21005)
	want := []string{
		"21001  in use  managed database 'a'",
		"21002  in use  managed database 'b'",
		"21003  in use  managed database 'c'",
		"21004  in use  managed database 'd'",
		"21005  free    suggested",
	}
	if len(rows) != len(want) {
		t.Fatalf("rows = %q, want %q", rows, want)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d = %q, want %q", i, rows[i], want[i])
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	otherRows := PortAvailabilityRows(mgr, port, 21005)
	var found bool
	for _, row := range otherRows {
		if strings.Contains(row, "another process") {
			found = true
		}
	}
	if !found {
		t.Errorf("PortAvailabilityRows did not report the occupied default port: %q", otherRows)
	}
}

func TestIndentBlock(t *testing.T) {
	cases := []struct{ in, want string }{
		{"one", "    one"},
		{"one\ntwo", "    one\n    two"},
		{"one\ntwo\n", "    one\n    two\n    "},
	}
	for _, tc := range cases {
		if got := indentBlock(tc.in); got != tc.want {
			t.Errorf("indentBlock(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWaitForDatabaseReportsExitedContainer(t *testing.T) {
	dm := newFakeDockerManager(t, fakeDaemonConfig{
		running: false,
		status:  "exited",
		logs:    "fatal: could not bind to port\nsecond line",
	})
	prov, err := providers.For("postgres")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err = WaitForDatabase(ctx, dm, "c1", "xmdb_db", prov,
		&providers.DBConfig{Host: "127.0.0.1", Port: 1}, 2*time.Second)
	if err == nil || !strings.Contains(err.Error(), "database container exited during startup; last log lines") {
		t.Fatalf("WaitForDatabase = %v, want exited-container error", err)
	}
	if !strings.Contains(err.Error(), "    fatal: could not bind to port") {
		t.Errorf("log lines not indented: %v", err)
	}
}

func TestWaitForDatabaseHonorsCancellation(t *testing.T) {
	dm := newFakeDockerManager(t, fakeDaemonConfig{running: true, status: "running"})
	prov, err := providers.For("postgres")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = WaitForDatabase(ctx, dm, "c1", "xmdb_db", prov,
		&providers.DBConfig{Host: "127.0.0.1", Port: 1}, time.Second)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("WaitForDatabase = %v, want context.Canceled", err)
	}
}

func TestProvisionAndSeedValidatesSeedPathBeforeProvisioning(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	mgr, err := state.NewManagerAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var msgs []string
	report := func(msg string) { msgs = append(msgs, msg) }

	opts := CreateOptions{Name: "newdb", Provider: "postgres"}
	opts.SeedPath = filepath.Join(t.TempDir(), "missing.sql")
	if _, _, _, err := ProvisionAndSeedDatabase(context.Background(), "docker", mgr, opts, report); err == nil || !strings.Contains(err.Error(), "seed path not found") {
		t.Errorf("missing seed path: err = %v", err)
	}
	emptyDir := t.TempDir()
	opts.SeedPath = emptyDir
	if _, _, _, err := ProvisionAndSeedDatabase(context.Background(), "docker", mgr, opts, report); err == nil || !strings.Contains(err.Error(), "no .sql files found") {
		t.Errorf("seed dir without SQL: err = %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("unexpected progress messages: %v", msgs)
	}
	if mgr.Exists("newdb") {
		t.Error("database state written despite seed validation failure")
	}
}

func TestRollbackProvisionedDatabaseDeletesStateWithoutDaemon(t *testing.T) {
	t.Setenv("DOCKER_HOST", "invalid-scheme://daemon")
	mgr, err := state.NewManagerAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	db := &state.Database{Name: "failed", ContainerName: "xmdb_failed", VolumeName: "xmdb_failed_data"}
	if err := mgr.Save(db); err != nil {
		t.Fatal(err)
	}

	// A missing daemon must not stop state cleanup.
	RollbackProvisionedDatabase(context.Background(), "docker", mgr, db)
	if mgr.Exists("failed") {
		t.Error("rollback left the database state behind")
	}
	RollbackProvisionedDatabase(context.Background(), "docker", mgr, nil)
}
