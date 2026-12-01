package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/iqbalmu/xmdb/internal/apperrors"
	"github.com/iqbalmu/xmdb/internal/container"
	"github.com/iqbalmu/xmdb/internal/progress"
	"github.com/iqbalmu/xmdb/internal/providers"
	"github.com/iqbalmu/xmdb/internal/state"
)

// BackupDatabase dumps the named database to outputPath (or a timestamped
// default in the current working directory if empty) without writing to stdout.
func BackupDatabase(ctx context.Context, runtimeMode, name, outputPath string) (string, int64, string, error) {
	stateMgr, err := state.NewManager()
	if err != nil {
		return "", 0, "", err
	}

	db, err := stateMgr.Load(name)
	if err != nil {
		return "", 0, "", fmt.Errorf("database '%s' %w", name, apperrors.ErrNotFound)
	}

	prov, err := providers.For(db.Provider)
	if err != nil {
		return "", 0, "", err
	}

	dockerMgr, err := container.NewDockerManager(runtimeMode)
	if err != nil {
		return "", 0, "", err
	}

	running, err := dockerMgr.IsContainerRunning(ctx, db.ContainerID, db.ContainerName)
	if err != nil || !running {
		return "", 0, "", fmt.Errorf("database '%s' is not running", name)
	}

	if outputPath == "" {
		timestamp := time.Now().Format("20060102_150405")
		ext := ".sql"
		switch prov.Kind() {
		case providers.EngineKV:
			ext = ".kv.json.gz"
		case providers.EngineDocument:
			ext = ".archive.gz"
		}
		outputPath = fmt.Sprintf("backup_%s_%s%s", name, timestamp, ext)
	}

	absPath, err := filepath.Abs(outputPath)
	if err != nil {
		return "", 0, "", fmt.Errorf("invalid output path: %w", err)
	}

	dumpFile, err := os.OpenFile(absPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", 0, "", fmt.Errorf("creating backup file: %w", err)
	}

	stepMsg := fmt.Sprintf("Backing up '%s'...", name)
	progress.Step(ctx, stepMsg)
	cw := progress.NewCountingWriter(ctx, dumpFile, stepMsg)

	var stderr string
	if kvProv, ok := providers.AsKV(prov); ok {
		err = kvProv.DumpKV(ctx, adminDBConfig(db), cw)
		dumpFile.Close()
		if err != nil {
			os.Remove(absPath)
			return "", 0, "", fmt.Errorf("creating KV backup: %w", err)
		}
	} else if snapProv, ok := providers.AsSnapshot(prov); ok {
		cmd := snapProv.BackupCommand(adminDBConfig(db))
		res, execErr := dockerMgr.Exec(ctx, db.ContainerID, db.ContainerName, cmd, nil, cw)
		dumpFile.Close()
		if execErr != nil {
			os.Remove(absPath)
			return "", 0, "", fmt.Errorf("creating backup: %w", execErr)
		}
		if res.ExitCode != 0 {
			os.Remove(absPath)
			return "", 0, "", fmt.Errorf("creating backup (exit %d):\n%s", res.ExitCode, res.Stderr)
		}
		stderr = res.Stderr
	} else {
		dumpFile.Close()
		os.Remove(absPath)
		return "", 0, "", fmt.Errorf("provider '%s' does not support backup", db.Provider)
	}

	fileInfo, _ := os.Stat(absPath)
	var sizeBytes int64
	if fileInfo != nil {
		sizeBytes = fileInfo.Size()
	}
	progress.Done(ctx, fmt.Sprintf("Backup saved (%s)", progress.FormatBytes(sizeBytes)))
	return absPath, sizeBytes, stderr, nil
}
