package models

import (
	"fmt"
	"time"
)

// CloudAccount 云平台账号（多云统一模型）
type CloudAccount struct {
	ID           int       `json:"id" gorm:"primaryKey"`                                     // 主键自增
	AccountID    string    `json:"account_id" gorm:"type:varchar(50);not null;uniqueIndex"`  // 账号唯一标识，业务主键
	Platform     string    `json:"platform" gorm:"type:varchar(20);not null;default:aliyun"` // 云平台：aliyun/aws/tencent
	Site         string    `json:"site" gorm:"type:varchar(10);not null;default:cn"`         // 站点：cn=国内站 intl=国际站
	Name         string    `json:"name" gorm:"type:varchar(100);not null"`                   // 账号别名，运维可读
	AccessKey    string    `json:"access_key" gorm:"type:varchar(100);not null;uniqueIndex"` // AccessKey ID（明文存储，唯一）
	AccessSecret string    `json:"-" gorm:"type:varchar(255);not null"`                      // AccessKey Secret（AES加密存储，json:"-" 禁止序列化）
	Enabled      bool      `json:"enabled" gorm:"type:tinyint(1);not null;default:1"`        // 启用开关，false=跳过同步
	CreatedAt    time.Time `json:"created_at" gorm:"autoCreateTime"`                         // 创建时间（GORM自动维护）
	UpdatedAt    time.Time `json:"updated_at" gorm:"autoUpdateTime"`                         // 更新时间（GORM自动维护）
}

func (CloudAccount) TableName() string {
	return "cloud_accounts"
}

// SyncAccountNamesToResources 启动时按 cloud_accounts.account_id 回填各资源表的账号名和平台，
// 修复历史上改了账号名但资源表（如 DNS 目录）仍显示旧名称的问题。
func SyncAccountNamesToResources() {
	tables := []string{"domains", "dns_domains", "ecs_instances", "cdn_domains", "resource_packages"}
	for _, table := range tables {
		sql := fmt.Sprintf(
			"UPDATE %s r JOIN cloud_accounts a ON r.account_id = a.account_id "+
				"SET r.account_name = a.name, r.platform = a.platform "+
				"WHERE r.account_name <> a.name OR r.platform <> a.platform", table)
		result := DB.Exec(sql)
		if result.Error != nil {
			fmt.Printf("账号名称回填失败 [%s]: %v\n", table, result.Error)
			continue
		}
		if result.RowsAffected > 0 {
			fmt.Printf("账号名称回填 [%s]: %d 条\n", table, result.RowsAffected)
		}
	}
}
