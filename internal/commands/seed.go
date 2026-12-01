package commands

import (
	"github.com/iqbalmu/xmdb/internal/service"
)

func collectSeedFiles(seedPath string) ([]string, error) {
	return service.CollectSeedFiles(seedPath)
}
