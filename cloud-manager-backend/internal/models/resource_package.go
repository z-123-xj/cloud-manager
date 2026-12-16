package models

import (
	"strconv"
	"strings"
	"time"
)

// ResourcePackage 资源包当前状态表（每小时同步一次，落库保存生命周期）
type ResourcePackage struct {
	ID              uint64     `json:"id" gorm:"primaryKey"`
	AccountID       string     `json:"account_id" gorm:"type:varchar(50);not null;index:idx_rp_account"`
	AccountName     string     `json:"account_name" gorm:"type:varchar(100);not null"`
	Platform        string     `json:"platform" gorm:"type:varchar(20);not null;default:aliyun"`
	Site            string     `json:"site" gorm:"type:varchar(10);not null;default:cn"`
	InstanceID      string     `json:"instance_id" gorm:"type:varchar(100);not null;uniqueIndex:uk_rp_instance"`
	ProductCode     string     `json:"product_code" gorm:"type:varchar(100);not null;index:idx_rp_type"`
	CommodityCode   string     `json:"commodity_code" gorm:"type:varchar(100);not null;index:idx_rp_type"`
	PackageType     string     `json:"package_type" gorm:"type:varchar(100);not null;index:idx_rp_type"`
	Remark          string     `json:"remark" gorm:"type:varchar(255)"`
	Status          string     `json:"status" gorm:"type:varchar(50)"`
	EffectiveTime   string     `json:"effective_time" gorm:"type:varchar(50)"`
	ExpiryTime      string     `json:"expiry_time" gorm:"type:varchar(50)"`
	TotalAmount     string     `json:"total_amount" gorm:"type:varchar(100)"`
	TotalUnit       string     `json:"total_unit" gorm:"type:varchar(50)"`
	RemainingAmount string     `json:"remaining_amount" gorm:"type:varchar(100)"`
	RemainingUnit   string     `json:"remaining_unit" gorm:"type:varchar(50)"`
	Region          string     `json:"region" gorm:"type:varchar(100)"`
	TotalNum        float64    `json:"total_num" gorm:"type:double;not null;default:0"`
	RemainingNum    float64    `json:"remaining_num" gorm:"type:double;not null;default:0"`
	FirstSeenAt     time.Time  `json:"first_seen_at"`
	LastSeenAt      time.Time  `json:"last_seen_at"`
	FirstUsedAt     *time.Time `json:"first_used_at"`
	ExhaustedAt     *time.Time `json:"exhausted_at"`
	CurrentState    string     `json:"current_state" gorm:"type:varchar(20);not null;default:active"`
	LowStock        bool       `json:"low_stock" gorm:"type:tinyint(1);not null;default:0"`
	CreatedAt       time.Time  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       time.Time  `json:"updated_at" gorm:"autoUpdateTime"`
}

func (ResourcePackage) TableName() string { return "resource_packages" }

// ResourcePackageUsage 每次同步的用量快照，用于按小时/按天统计消耗
type ResourcePackageUsage struct {
	ID            uint64    `json:"id" gorm:"primaryKey"`
	AccountID     string    `json:"account_id" gorm:"type:varchar(50);not null;index:idx_rpu_query"`
	InstanceID    string    `json:"instance_id" gorm:"type:varchar(100);not null;uniqueIndex:uk_rpu_snapshot"`
	ProductCode   string    `json:"product_code" gorm:"type:varchar(100);not null;index:idx_rpu_query"`
	CommodityCode string    `json:"commodity_code" gorm:"type:varchar(100);not null;index:idx_rpu_query"`
	PackageType   string    `json:"package_type" gorm:"type:varchar(100);not null;index:idx_rpu_query"`
	Unit          string    `json:"unit" gorm:"type:varchar(50)"`
	SnapshotAt    time.Time `json:"snapshot_at" gorm:"not null;index:idx_rpu_query"`
	TotalNum      float64   `json:"total_num" gorm:"type:double;not null;default:0"`
	RemainingNum  float64   `json:"remaining_num" gorm:"type:double;not null;default:0"`
	UsedDelta     float64   `json:"used_delta" gorm:"type:double;not null;default:0"`
	CreatedAt     time.Time `json:"created_at" gorm:"autoCreateTime"`
}

func (ResourcePackageUsage) TableName() string { return "resource_package_usage" }

// EnsureResourcePackageTables 幂等创建资源包相关表。
// 新版本启动时调用，避免旧库没有执行 init_db.sql 时每小时同步直接报 1146。
func EnsureResourcePackageTables() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS resource_packages (
			id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
			account_id VARCHAR(50) NOT NULL,
			account_name VARCHAR(100) NOT NULL,
			platform VARCHAR(20) NOT NULL DEFAULT 'aliyun',
			site VARCHAR(10) NOT NULL DEFAULT 'cn',
			instance_id VARCHAR(100) NOT NULL,
			product_code VARCHAR(100) NOT NULL DEFAULT '',
			commodity_code VARCHAR(100) NOT NULL DEFAULT '',
			package_type VARCHAR(100) NOT NULL DEFAULT '',
			remark VARCHAR(255) DEFAULT NULL,
			status VARCHAR(50) DEFAULT NULL,
			effective_time VARCHAR(50) DEFAULT NULL,
			expiry_time VARCHAR(50) DEFAULT NULL,
			total_amount VARCHAR(100) DEFAULT NULL,
			total_unit VARCHAR(50) DEFAULT NULL,
			remaining_amount VARCHAR(100) DEFAULT NULL,
			remaining_unit VARCHAR(50) DEFAULT NULL,
			region VARCHAR(100) DEFAULT NULL,
			total_num DOUBLE NOT NULL DEFAULT 0,
			remaining_num DOUBLE NOT NULL DEFAULT 0,
			first_seen_at DATETIME NOT NULL,
			last_seen_at DATETIME NOT NULL,
			first_used_at DATETIME DEFAULT NULL,
			exhausted_at DATETIME DEFAULT NULL,
			current_state VARCHAR(20) NOT NULL DEFAULT 'active',
			low_stock TINYINT(1) NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
			PRIMARY KEY (id),
			UNIQUE KEY uk_rp_instance (account_id, instance_id),
			KEY idx_rp_account (account_id),
			KEY idx_rp_type (product_code, commodity_code, package_type)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
		`CREATE TABLE IF NOT EXISTS resource_package_usage (
			id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
			account_id VARCHAR(50) NOT NULL,
			instance_id VARCHAR(100) NOT NULL,
			product_code VARCHAR(100) NOT NULL DEFAULT '',
			commodity_code VARCHAR(100) NOT NULL DEFAULT '',
			package_type VARCHAR(100) NOT NULL DEFAULT '',
			unit VARCHAR(50) DEFAULT NULL,
			snapshot_at DATETIME NOT NULL,
			total_num DOUBLE NOT NULL DEFAULT 0,
			remaining_num DOUBLE NOT NULL DEFAULT 0,
			used_delta DOUBLE NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (id),
			UNIQUE KEY uk_rpu_snapshot (instance_id, snapshot_at),
			KEY idx_rpu_query (account_id, product_code, commodity_code, package_type, snapshot_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci`,
	}
	for _, stmt := range stmts {
		if err := DB.Exec(stmt).Error; err != nil {
			return err
		}
	}
	return nil
}

// ResourcePackageTypeKey 资源包合并/同类判断的键。
// 优先用云上返回的商品名称（Remark），例如“亚太1区流量包”；没有名称时才回退到商品码+包类型+单位。
func ResourcePackageTypeKey(r ResourcePackage) string {
	if name := strings.TrimSpace(r.Remark); name != "" {
		return r.AccountID + "|name:" + name
	}
	return r.AccountID + "|code:" + r.CommodityCode + "|" + r.ProductCode + "|" + r.PackageType + "|" + r.TotalUnit
}

// ParseResourceAmount 从 "100 GB" / "100" 这类字符串里取数值
func ParseResourceAmount(s string) float64 {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return v
}

// SyncResourcePackagesToDB 用一次同步结果更新资源包状态、生命周期时间和用量快照。
// list 是本次云 API 返回的所有有效资源包；本次未出现的历史包会被标记为 missing 并记录 exhausted_at。
func SyncResourcePackagesToDB(list []ResourcePackage, now time.Time) error {
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}

	var oldRows []ResourcePackage
	if err := tx.Find(&oldRows).Error; err != nil {
		tx.Rollback()
		return err
	}
	oldByKey := make(map[string]ResourcePackage, len(oldRows))
	for _, row := range oldRows {
		oldByKey[row.AccountID+"|"+row.InstanceID] = row
	}

	seen := make(map[string]bool, len(list))
	for _, item := range list {
		key := item.AccountID + "|" + item.InstanceID
		seen[key] = true

		old, existed := oldByKey[key]
		item.FirstSeenAt = now
		if existed {
			item.FirstSeenAt = old.FirstSeenAt
			item.FirstUsedAt = old.FirstUsedAt
			item.ExhaustedAt = old.ExhaustedAt
		}
		item.LastSeenAt = now
		item.CurrentState = "active"
		item.ExhaustedAt = nil

		// 第一次观察到用量低于总量时，记录“开始使用”时间
		if item.TotalNum <= 0 || item.RemainingNum < item.TotalNum {
			if item.FirstUsedAt == nil {
				t := now
				item.FirstUsedAt = &t
			}
		}
		// 剩余为 0 时记录用完时间；重新出现且还有剩余会清空该时间
		if item.RemainingNum <= 0 && item.TotalNum > 0 {
			item.CurrentState = "exhausted"
			if item.ExhaustedAt == nil {
				t := now
				item.ExhaustedAt = &t
			}
		}
		item.LowStock = false

		if existed {
			item.ID = old.ID
			// GORM Save 会写入零值时间；保留原 created_at，否则 MySQL 严格模式报 1292
			item.CreatedAt = old.CreatedAt
			if err := tx.Save(&item).Error; err != nil {
				tx.Rollback()
				return err
			}
		} else if err := tx.Create(&item).Error; err != nil {
			tx.Rollback()
			return err
		}

		// 与上一次快照比较得到本次消耗；剩余变多视为新包续费，不计负消耗
		var last ResourcePackageUsage
		tx.Where("account_id = ? AND instance_id = ?", item.AccountID, item.InstanceID).
			Order("snapshot_at DESC").First(&last)
		usedDelta := 0.0
		if last.ID != 0 && last.RemainingNum > item.RemainingNum {
			usedDelta = last.RemainingNum - item.RemainingNum
		}
		snapshot := ResourcePackageUsage{
			AccountID:     item.AccountID,
			InstanceID:    item.InstanceID,
			ProductCode:   item.ProductCode,
			CommodityCode: item.CommodityCode,
			PackageType:   item.PackageType,
			Unit:          item.TotalUnit,
			SnapshotAt:    now,
			TotalNum:      item.TotalNum,
			RemainingNum:  item.RemainingNum,
			UsedDelta:     usedDelta,
		}
		if err := tx.Create(&snapshot).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// 本次未再出现的包：云 API 不再返回即视为“没了”，记录消失时间
	for key, old := range oldByKey {
		if seen[key] || old.CurrentState == "missing" {
			continue
		}
		old.CurrentState = "missing"
		t := now
		old.ExhaustedAt = &t
		if err := tx.Save(&old).Error; err != nil {
			tx.Rollback()
			return err
		}
	}

	// 即将用完：剩余 <= 20%，且同账号同类型下没有其它仍健康的包
	var current []ResourcePackage
	if err := tx.Find(&current).Error; err != nil {
		tx.Rollback()
		return err
	}
	healthy := make(map[string]bool)
	for _, r := range current {
		if r.CurrentState != "active" || r.TotalNum <= 0 {
			continue
		}
		if r.RemainingNum/r.TotalNum > 0.2 {
			healthy[ResourcePackageTypeKey(r)] = true
		}
	}
	for _, r := range current {
		low := false
		if r.CurrentState == "active" && r.TotalNum > 0 && r.RemainingNum/r.TotalNum <= 0.2 {
			low = !healthy[ResourcePackageTypeKey(r)]
		}
		if low != r.LowStock {
			if err := tx.Model(&ResourcePackage{}).Where("id = ?", r.ID).Update("low_stock", low).Error; err != nil {
				tx.Rollback()
				return err
			}
		}
	}

	return tx.Commit().Error
}
