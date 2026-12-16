package cloud

import (
	"fmt"
	"sync"
	"time"

	"cloud-manager-backend/internal/models"
	"cloud-manager-backend/internal/pkg/cloud/aliyun"
	"cloud-manager-backend/pkg/utils"
)

// ResourcePackageAccount 资源包页账号目录项
type ResourcePackageAccount struct {
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	Site        string `json:"site"`
}

// ResourcePackageSyncError 单个账号同步失败信息
type ResourcePackageSyncError struct {
	AccountName string `json:"account_name"`
	Site        string `json:"site"`
	Error       string `json:"error"`
}

var (
	rpSyncMu      sync.Mutex
	rpLastSyncAt  time.Time
	rpLastSyncErr []ResourcePackageSyncError
)

// ResourcePackageSyncStatus 返回最近一次同步时间和错误
func ResourcePackageSyncStatus() (time.Time, []ResourcePackageSyncError) {
	rpSyncMu.Lock()
	defer rpSyncMu.Unlock()
	return rpLastSyncAt, append([]ResourcePackageSyncError(nil), rpLastSyncErr...)
}

// SyncResourcePackages 遍历启用的阿里云账号，查询资源包并落库。
// 返回本次抓到的资源包数量、失败账号列表；任何落库错误作为 error 返回。
func SyncResourcePackages() (int, []ResourcePackageSyncError, error) {
	rpSyncMu.Lock()
	defer rpSyncMu.Unlock()

	var accounts []models.CloudAccount
	if err := models.DB.Where("platform = ? AND enabled = ?", "aliyun", true).Find(&accounts).Error; err != nil {
		return 0, nil, err
	}

	now := time.Now()
	all := make([]models.ResourcePackage, 0)
	errs := make([]ResourcePackageSyncError, 0)

	for _, acc := range accounts {
		secret, err := utils.Decrypt(acc.AccessSecret)
		if err != nil {
			errs = append(errs, ResourcePackageSyncError{AccountName: acc.Name, Site: acc.Site, Error: "账号凭证解密失败"})
			continue
		}
		items, err := aliyun.QueryResourcePackages(acc.AccessKey, secret, acc.Site, acc.AccountID, acc.Name)
		if err != nil {
			errs = append(errs, ResourcePackageSyncError{AccountName: acc.Name, Site: acc.Site, Error: err.Error()})
			continue
		}
		for _, it := range items {
			all = append(all, models.ResourcePackage{
				AccountID:       it.AccountID,
				AccountName:     it.AccountName,
				Platform:        "aliyun",
				Site:            it.Site,
				InstanceID:      it.InstanceID,
				ProductCode:     it.ProductCode,
				CommodityCode:   it.CommodityCode,
				PackageType:     it.PackageType,
				Remark:          it.Remark,
				Status:          it.Status,
				EffectiveTime:   it.EffectiveTime,
				ExpiryTime:      it.ExpiryTime,
				TotalAmount:     it.TotalAmount,
				TotalUnit:       it.TotalUnit,
				RemainingAmount: it.RemainingAmount,
				RemainingUnit:   it.RemainingUnit,
				Region:          it.Region,
				TotalNum:        models.ParseResourceAmount(it.TotalAmount),
				RemainingNum:    models.ParseResourceAmount(it.RemainingAmount),
			})
		}
	}

	if err := models.SyncResourcePackagesToDB(all, now); err != nil {
		return len(all), errs, fmt.Errorf("资源包落库失败: %w", err)
	}
	rpLastSyncAt = now
	rpLastSyncErr = errs
	return len(all), errs, nil
}
