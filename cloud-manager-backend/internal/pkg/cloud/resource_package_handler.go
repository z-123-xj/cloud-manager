package cloud

import (
	"net/http"
	"strconv"
	"time"

	"cloud-manager-backend/internal/models"

	"github.com/gin-gonic/gin"
)

// ResourcePackageGroup 按账号+资源包类型合并后的展示行
type ResourcePackageGroup struct {
	Key           string                   `json:"key"`
	AccountID     string                   `json:"account_id"`
	AccountName   string                   `json:"account_name"`
	Site          string                   `json:"site"`
	Platform      string                   `json:"platform"`
	ProductCode   string                   `json:"product_code"`
	CommodityCode string                   `json:"commodity_code"`
	PackageType   string                   `json:"package_type"`
	ProductName   string                   `json:"product_name"`
	Unit          string                   `json:"unit"`
	InstanceCount int                      `json:"instance_count"`
	TotalNum      float64                  `json:"total_num"`
	RemainingNum  float64                  `json:"remaining_num"`
	LowStock      bool                     `json:"low_stock"`
	State         string                   `json:"state"`
	EffectiveTime string                   `json:"effective_time"`
	ExpiryTime    string                   `json:"expiry_time"`
	FirstUsedAt   string                   `json:"first_used_at"`
	ExhaustedAt   string                   `json:"exhausted_at"`
	LastSyncAt    string                   `json:"last_sync_at"`
	Instances     []models.ResourcePackage `json:"instances"`
}

func fmtRPTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

// GetResourcePackages GET /api/resource-packages?account_id=xxx
// 从本地状态表读取（每小时自动同步），按账号+资源包类型合并展示，并带上生命周期标记。
func GetResourcePackages(c *gin.Context) {
	accountIDFilter := c.Query("account_id")

	var accounts []models.CloudAccount
	models.DB.Where("platform = ? AND enabled = ?", "aliyun", true).Order("site, name").Find(&accounts)
	options := make([]ResourcePackageAccount, 0, len(accounts))
	for _, acc := range accounts {
		options = append(options, ResourcePackageAccount{
			AccountID: acc.AccountID, AccountName: acc.Name, Site: acc.Site,
		})
	}

	q := models.DB.Model(&models.ResourcePackage{})
	if accountIDFilter != "" {
		q = q.Where("account_id = ?", accountIDFilter)
	}
	var rows []models.ResourcePackage
	q.Order("account_id, product_code, commodity_code, package_type, instance_id").Find(&rows)

	groups := make([]ResourcePackageGroup, 0)
	index := make(map[string]int)
	lastSyncAt, syncErrors := ResourcePackageSyncStatus()
	lastSyncStr := ""
	if !lastSyncAt.IsZero() {
		lastSyncStr = lastSyncAt.Format("2006-01-02 15:04:05")
	}

	for _, r := range rows {
		unit := r.TotalUnit
		if unit == "" {
			unit = r.RemainingUnit
		}
		key := models.ResourcePackageTypeKey(r)
		pos, ok := index[key]
		if !ok {
			pos = len(groups)
			index[key] = pos
			groups = append(groups, ResourcePackageGroup{
				Key:           key,
				AccountID:     r.AccountID,
				AccountName:   r.AccountName,
				Site:          r.Site,
				Platform:      r.Platform,
				ProductCode:   r.ProductCode,
				CommodityCode: r.CommodityCode,
				PackageType:   r.PackageType,
				ProductName:   r.Remark,
				Unit:          unit,
				State:         "exhausted",
				LastSyncAt:    lastSyncStr,
			})
		}
		g := &groups[pos]
		g.InstanceCount++
		g.TotalNum += r.TotalNum
		g.RemainingNum += r.RemainingNum
		if g.ProductName == "" {
			g.ProductName = r.Remark
		}
		if r.CurrentState == "active" {
			g.State = "active"
		}
		if r.LowStock {
			g.LowStock = true
		}
		if r.EffectiveTime != "" && (g.EffectiveTime == "" || r.EffectiveTime < g.EffectiveTime) {
			g.EffectiveTime = r.EffectiveTime
		}
		if r.ExpiryTime != "" && (g.ExpiryTime == "" || r.ExpiryTime > g.ExpiryTime) {
			g.ExpiryTime = r.ExpiryTime
		}
		if r.FirstUsedAt != nil && (g.FirstUsedAt == "" || fmtRPTime(r.FirstUsedAt) < g.FirstUsedAt) {
			g.FirstUsedAt = fmtRPTime(r.FirstUsedAt)
		}
		if r.ExhaustedAt != nil && fmtRPTime(r.ExhaustedAt) > g.ExhaustedAt {
			g.ExhaustedAt = fmtRPTime(r.ExhaustedAt)
		}
		g.Instances = append(g.Instances, r)
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "success",
		"data": gin.H{
			"list":         groups,
			"accounts":     options,
			"errors":       syncErrors,
			"last_sync_at": lastSyncStr,
		},
	})
}

type rpUsageBucket struct {
	Bucket    string  `json:"bucket"`
	Used      float64 `json:"used"`
	Snapshots int64   `json:"snapshots"`
}

// GetResourcePackageUsage GET /api/resource-packages/usage
// 按账号+资源包类型查询用量，granularity=hour|day，days=最近N天。
func GetResourcePackageUsage(c *gin.Context) {
	granularity := c.Query("granularity")
	if granularity != "hour" && granularity != "day" {
		granularity = "day"
	}
	days, _ := strconv.Atoi(c.DefaultQuery("days", "7"))
	if days < 1 {
		days = 7
	}
	if days > 90 {
		days = 90
	}

	conditions := "snapshot_at >= ?"
	args := []interface{}{time.Now().AddDate(0, 0, -days)}
	for _, pair := range [][2]string{
		{"account_id", c.Query("account_id")},
		{"instance_id", c.Query("instance_id")},
		{"product_code", c.Query("product_code")},
		{"commodity_code", c.Query("commodity_code")},
		{"package_type", c.Query("package_type")},
	} {
		if pair[1] == "" {
			continue
		}
		conditions += " AND " + pair[0] + " = ?"
		args = append(args, pair[1])
	}

	format := "%Y-%m-%d"
	if granularity == "hour" {
		format = "%Y-%m-%d %H:00:00"
	}
	sql := "SELECT DATE_FORMAT(snapshot_at, '" + format + "') AS bucket, " +
		"SUM(used_delta) AS used, COUNT(*) AS snapshots " +
		"FROM resource_package_usage WHERE " + conditions +
		" GROUP BY bucket ORDER BY bucket"

	var rows []rpUsageBucket
	if err := models.DB.Raw(sql, args...).Scan(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "msg": "查询用量失败: " + err.Error()})
		return
	}
	byBucket := make(map[string]rpUsageBucket, len(rows))
	for _, r := range rows {
		byBucket[r.Bucket] = r
	}

	// 补齐空白时间段，方便前端直接画表/图
	now := time.Now()
	out := make([]rpUsageBucket, 0, days+2)
	if granularity == "hour" {
		end := time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
		start := end.Add(-time.Duration(days*24-1) * time.Hour)
		for t := start; !t.After(end); t = t.Add(time.Hour) {
			key := t.Format("2006-01-02 15:00:00")
			if b, ok := byBucket[key]; ok {
				out = append(out, b)
			} else {
				out = append(out, rpUsageBucket{Bucket: key})
			}
		}
	} else {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		for i := days - 1; i >= 0; i-- {
			key := today.AddDate(0, 0, -i).Format("2006-01-02")
			if b, ok := byBucket[key]; ok {
				out = append(out, b)
			} else {
				out = append(out, rpUsageBucket{Bucket: key})
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "success",
		"data": gin.H{"granularity": granularity, "days": days, "list": out},
	})
}
