package project

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRejectsUnsafeInstanceNames(t *testing.T) {
	cases := []string{
		"../../victim",
		"../escape",
		"/tmp/abs",
		".hidden",
		"a/b/c",
		"..",
		"-leading-dash",
		strings.Repeat("x", 51),
	}
	for _, name := range cases {
		m := &Manifest{Project: "p", Databases: map[string]DatabaseSpec{
			"db": {Provider: "postgres", Name: name},
		}}
		if err := m.Validate(); err == nil {
			t.Errorf("Validate() accepted unsafe instance name %q", name)
		}
	}
}

func TestValidateAcceptsSafeInstanceNames(t *testing.T) {
	for _, name := range []string{"shop", "custom_analytics", "a1.b-2_c"} {
		m := &Manifest{Project: "p", Databases: map[string]DatabaseSpec{
			"db": {Provider: "postgres", Name: name},
		}}
		if err := m.Validate(); err != nil {
			t.Errorf("Validate() rejected safe instance name %q: %v", name, err)
		}
	}
}

func TestValidateRejectsUnsafeEnvFile(t *testing.T) {
	abs := filepath.Join(t.TempDir(), ".env")
	cases := []string{abs, "../outside.env", "..", "a/../../b.env"}
	for _, ef := range cases {
		m := &Manifest{Project: "p", EnvFile: ef, Databases: map[string]DatabaseSpec{
			"db": {Provider: "postgres"},
		}}
		if err := m.Validate(); err == nil {
			t.Errorf("Validate() accepted unsafe env_file %q", ef)
		}
	}
}

func TestValidateAcceptsConfinedEnvFile(t *testing.T) {
	for _, ef := range []string{"", ".env", "config/.env.local"} {
		m := &Manifest{Project: "p", EnvFile: ef, Databases: map[string]DatabaseSpec{
			"db": {Provider: "postgres"},
		}}
		if err := m.Validate(); err != nil {
			t.Errorf("Validate() rejected confined env_file %q: %v", ef, err)
		}
	}
}

func TestValidateRejectsEnvKeysThatEscapeTheManifestScope(t *testing.T) {
	cases := []string{
		"PATH", "HOME", "BASH_ENV", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES",
		"NODE_OPTIONS", "GIT_SSH_COMMAND", "SSH_AUTH_SOCK", "XMDB_UPDATE_BASE",
		"BAD-KEY", "1START", "WITH SPACE",
	}
	for _, key := range cases {
		m := &Manifest{Project: "p", Databases: map[string]DatabaseSpec{
			"db": {Provider: "postgres", Env: map[string]string{key: "x"}},
		}}
		if err := m.Validate(); err == nil {
			t.Errorf("Validate() accepted forbidden env key %q", key)
		}
	}
}

func TestValidateAcceptsOrdinaryEnvKeys(t *testing.T) {
	m := &Manifest{Project: "p", Databases: map[string]DatabaseSpec{
		"db": {Provider: "postgres", Env: map[string]string{
			"DATABASE_URL": "{{url}}",
			"DB_PORT":      "{{port}}",
			"MY_APP_FLAG":  "1",
		}},
	}}
	if err := m.Validate(); err != nil {
		t.Fatalf("Validate() rejected ordinary env keys: %v", err)
	}
}
