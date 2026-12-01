package providers

import (
	"reflect"
	"strings"
	"testing"
)

// TestMySQLFamilyParameterization guards the per-engine differences that the
// shared mysqlFamilyProvider carries in fields: renaming a field or swapping
// a default must fail here, not silently change what runs in containers.
func TestMySQLFamilyParameterization(t *testing.T) {
	tests := []struct {
		name           string
		provider       Provider
		defaultVersion string
		imageRepo      string
		envPrefix      string
		clientBin      string
		dumpBin        string
	}{
		{
			name:           "mysql",
			provider:       NewMySQLProvider(),
			defaultVersion: DefaultMySQLVersion,
			imageRepo:      "mysql",
			envPrefix:      "MYSQL",
			clientBin:      "mysql",
			dumpBin:        "mysqldump",
		},
		{
			name:           "mariadb",
			provider:       NewMariaDBProvider(),
			defaultVersion: DefaultMariaDBVersion,
			imageRepo:      "mariadb",
			envPrefix:      "MARIADB",
			clientBin:      "mariadb",
			dumpBin:        "mariadb-dump",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := tt.provider
			if got := p.Name(); got != tt.name {
				t.Errorf("Name() = %q, want %q", got, tt.name)
			}
			if got := p.GetDefaultVersion(); got != tt.defaultVersion {
				t.Errorf("GetDefaultVersion() = %q, want %q", got, tt.defaultVersion)
			}
			if got := p.GetImageName(""); !strings.HasPrefix(got, tt.imageRepo+":") {
				t.Errorf("GetImageName() = %q, want repo %q", got, tt.imageRepo)
			}
			if got := p.GetImageName("9.9"); got != tt.imageRepo+":9.9" {
				t.Errorf("GetImageName(9.9) = %q", got)
			}

			cfg := &DBConfig{Host: "127.0.0.1", Port: 3306, RootPassword: "pw", DatabaseName: "app"}
			env := p.GetEnvVars(cfg)
			wantEnv := []string{
				tt.envPrefix + "_ROOT_PASSWORD=pw",
				tt.envPrefix + "_DATABASE=app",
			}
			if !reflect.DeepEqual(env, wantEnv) {
				t.Errorf("GetEnvVars() = %v, want %v", env, wantEnv)
			}

			snap, ok := AsSnapshot(p)
			if !ok {
				t.Fatalf("%s must implement SnapshotProvider", tt.name)
			}
			if got := p.ShellCommand(cfg)[0]; got != tt.clientBin {
				t.Errorf("ShellCommand() = %q, want client %q", got, tt.clientBin)
			}
			if got := snap.BackupCommand(cfg)[0]; got != tt.dumpBin {
				t.Errorf("BackupCommand() = %q, want dump %q", got, tt.dumpBin)
			}
			if got := snap.RestoreCommand(cfg)[0]; got != tt.clientBin {
				t.Errorf("RestoreCommand() = %q, want client %q", got, tt.clientBin)
			}
			if dumpCmd, _ := snap.SnapshotDumpCommand(cfg); dumpCmd[0] != tt.dumpBin {
				t.Errorf("SnapshotDumpCommand() = %q, want dump %q", dumpCmd[0], tt.dumpBin)
			}
			if got := snap.CloneDumpCommand(cfg)[0]; got != tt.dumpBin {
				t.Errorf("CloneDumpCommand() = %q, want dump %q", got, tt.dumpBin)
			}

			// Shared across the family: these must stay identical.
			if got := p.GetContainerPort(); got != "3306" {
				t.Errorf("GetContainerPort() = %q, want 3306", got)
			}
			if got := p.GetVolumePath(""); got != "/var/lib/mysql" {
				t.Errorf("GetVolumePath() = %q, want /var/lib/mysql", got)
			}
			if got := p.GetConnectionString(cfg); !strings.Contains(got, "multiStatements=true") {
				t.Errorf("GetConnectionString() = %q, want multiStatements DSN", got)
			}
		})
	}
}
