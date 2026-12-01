package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectSeedFiles(t *testing.T) {
	t.Run("empty path", func(t *testing.T) {
		for _, path := range []string{"", "  \t "} {
			if _, err := CollectSeedFiles(path); err == nil || !strings.Contains(err.Error(), "seed path is empty") {
				t.Errorf("CollectSeedFiles(%q) = %v, want empty-path error", path, err)
			}
		}
	})

	t.Run("missing path", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "nope.sql")
		if _, err := CollectSeedFiles(missing); err == nil || !strings.Contains(err.Error(), "seed path not found") {
			t.Errorf("CollectSeedFiles(missing) = %v", err)
		}
	})

	t.Run("single file with surrounding whitespace", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "seed.sql")
		if err := os.WriteFile(file, []byte("SELECT 1;"), 0o600); err != nil {
			t.Fatal(err)
		}
		files, err := CollectSeedFiles("  " + file + " \n")
		if err != nil {
			t.Fatalf("CollectSeedFiles(file) = %v", err)
		}
		if len(files) != 1 || files[0] != file {
			t.Errorf("files = %q, want [%s]", files, file)
		}
	})

	t.Run("directory is sorted and filters non-SQL entries", func(t *testing.T) {
		dir := t.TempDir()
		want := []string{
			filepath.Join(dir, "01_schema.sql"),
			filepath.Join(dir, "02_data.SQL"),
		}
		for _, path := range want {
			if err := os.WriteFile(path, []byte("SELECT 1;"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(dir, "nested.sql"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "nested.sql", "03_more.sql"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}

		files, err := CollectSeedFiles(dir)
		if err != nil {
			t.Fatalf("CollectSeedFiles(dir) = %v", err)
		}
		if len(files) != len(want) {
			t.Fatalf("files = %q, want %q", files, want)
		}
		for i := range want {
			if files[i] != want[i] {
				t.Errorf("file %d = %q, want %q", i, files[i], want[i])
			}
		}
	})

	t.Run("directory without sql files", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "readme.md"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := CollectSeedFiles(dir); err == nil || !strings.Contains(err.Error(), "no .sql files found") {
			t.Errorf("CollectSeedFiles(empty dir) = %v", err)
		}
	})
}

func TestSeedDatabaseStopsOnCollectionError(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	missing := filepath.Join(t.TempDir(), "missing.sql")
	var msgs []string
	count, err := SeedDatabase(context.Background(), "docker", "appdb", missing, func(msg string) {
		msgs = append(msgs, msg)
	})
	if err == nil || !strings.Contains(err.Error(), "seed path not found") {
		t.Fatalf("SeedDatabase = %v, want collection error", err)
	}
	if count != 0 {
		t.Errorf("count = %d, want 0", count)
	}
	if len(msgs) != 0 {
		t.Errorf("progress messages = %v, want none", msgs)
	}
}
