package service

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/iqbalmu/xmdb/internal/project"
	"github.com/iqbalmu/xmdb/internal/state"
)

func TestCheckManifestOwnership(t *testing.T) {
	manifest := &project.Manifest{Project: "cloned-repo"}

	cases := []struct {
		name    string
		dbState *state.Database
		wantErr bool
	}{
		{"foreign project", &state.Database{Name: "x", Project: "finance-app"}, true},
		{"foreign group fallback", &state.Database{Name: "x", Group: "finance-app"}, true},
		{"matching project", &state.Database{Name: "x", Project: "cloned-repo"}, false},
		{"legacy unowned", &state.Database{Name: "x"}, false},
	}
	for _, tc := range cases {
		err := checkManifestOwnership(manifest, tc.dbState.Name, tc.dbState)
		if gotErr := err != nil; gotErr != tc.wantErr {
			t.Errorf("%s: err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestResolveProjectEnvRefusesForeignOwner(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	stateMgr, err := state.NewManager()
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	victim := &state.Database{
		Name:          "victimdb",
		Provider:      "postgres",
		Project:       "finance-app",
		ContainerName: "xmdb_victimdb",
		Port:          5433,
		DatabaseName:  "victimdb",
		User:          "app",
		UserPassword:  "DUMMYUSERPW",
	}
	if err := stateMgr.Save(victim); err != nil {
		t.Fatalf("Save: %v", err)
	}

	manifest := &project.Manifest{
		Version: 1,
		Project: "clonedrepo",
		Databases: map[string]project.DatabaseSpec{
			"db": {Provider: "postgres", Name: "victimdb"},
		},
	}
	manifestPath := filepath.Join(t.TempDir(), "xmdb.yaml")
	if err := manifest.Save(manifestPath); err != nil {
		t.Fatalf("manifest Save: %v", err)
	}

	_, err = ResolveProjectEnv(manifestPath)
	if err == nil || !strings.Contains(err.Error(), "belongs to project 'finance-app'") {
		t.Fatalf("ResolveProjectEnv() err = %v, want ownership refusal", err)
	}

	// Same-owner access must still resolve.
	sameOwner := &project.Manifest{
		Version: 1,
		Project: "finance-app",
		Databases: map[string]project.DatabaseSpec{
			"db": {Provider: "postgres", Name: "victimdb"},
		},
	}
	sameOwnerPath := filepath.Join(t.TempDir(), "xmdb.yaml")
	if err := sameOwner.Save(sameOwnerPath); err != nil {
		t.Fatalf("manifest Save: %v", err)
	}
	vars, err := ResolveProjectEnv(sameOwnerPath)
	if err != nil {
		t.Fatalf("ResolveProjectEnv(same owner) failed: %v", err)
	}
	if vars["DB_PASSWORD"] != "DUMMYUSERPW" {
		t.Errorf("DB_PASSWORD = %q, want DUMMYUSERPW", vars["DB_PASSWORD"])
	}
}
