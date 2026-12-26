package service

import (
	"context"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
)

const promptAuditMaintenanceInterval = 24 * time.Hour

var promptAuditMaintenanceOnce sync.Once

func StartPromptAuditMaintenanceWithContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	promptAuditMaintenanceOnce.Do(func() {
		if !common.IsMasterNode || ctx.Err() != nil {
			return
		}
		go runPromptAuditMaintenance(ctx)
	})
}

func runPromptAuditMaintenance(ctx context.Context) {
	maintainPromptAuditStorage(ctx)
	ticker := time.NewTicker(promptAuditMaintenanceInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			maintainPromptAuditStorage(ctx)
		}
	}
}

func maintainPromptAuditStorage(ctx context.Context) {
	if ctx.Err() != nil || model.DB == nil {
		return
	}
	if err := model.EnsurePromptAuditPartitions(model.DB, 3); err != nil {
		logger.LogWarn(context.Background(), "prompt audit partition creation failed")
	}
	days, err := model.PromptAuditRetentionDays(model.DB)
	if err != nil {
		logger.LogWarn(context.Background(), "prompt audit retention lookup failed")
		return
	}
	if days > 0 {
		partitioned, partitionErr := model.IsPromptAuditPartitioned(model.DB)
		if partitionErr != nil {
			logger.LogWarn(context.Background(), "prompt audit partition detection failed")
			return
		}
		if partitioned {
			if _, dropErr := model.DropExpiredPromptAuditPartitions(model.DB, days); dropErr != nil {
				logger.LogWarn(context.Background(), "expired prompt audit partitions could not be dropped")
				return
			}
		}
		cutoff := common.GetTimestamp() - int64(days*24*60*60)
		if _, err := model.CleanupPromptAuditRowsBeforeContext(ctx, model.DB, cutoff, 500); err != nil {
			logger.LogWarn(context.Background(), "expired prompt audit rows could not be deleted")
			return
		}
	}
	for ctx.Err() == nil {
		deleted, cleanupErr := model.CleanupPromptAuditOrphanContent(model.DB, 500)
		if cleanupErr != nil {
			logger.LogWarn(context.Background(), "orphan prompt audit content could not be deleted")
			return
		}
		if deleted == 0 {
			return
		}
	}
}
