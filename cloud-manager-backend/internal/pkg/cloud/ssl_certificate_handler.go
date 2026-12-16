package cloud

// SSL 证书管理接口：实时查询阿里云 CAS（2020-04-07）证书与 CSR，不落库。
// 与资源包同范式：按账号遍历、解密凭证、合并返回，账号级实时数据实时查最准。

import (
	"net/http"

	"cloud-manager-backend/internal/models"
	"cloud-manager-backend/internal/pkg/cloud/aliyun"
	"cloud-manager-backend/pkg/utils"

	"github.com/gin-gonic/gin"
)

type accountOptionItem struct {
	AccountID   string `json:"account_id"`
	AccountName string `json:"account_name"`
	Site        string `json:"site"`
}

// GetSslCertificates GET /api/ssl-certificates?account_id=xxx
// account_id 为空则汇总所有启用的阿里云账号。
func GetSslCertificates(c *gin.Context) {
	accountIDFilter := c.Query("account_id")

	var accounts []models.CloudAccount
	q := models.DB.Where("platform = ? AND enabled = ?", "aliyun", true)
	if accountIDFilter != "" {
		q = q.Where("account_id = ?", accountIDFilter)
	}
	q.Find(&accounts)

	options := make([]accountOptionItem, 0, len(accounts))
	var certificates []aliyun.SslCertificateItem
	var csrs []aliyun.CsrItem
	fetchErrors := make([]gin.H, 0)

	for _, acc := range accounts {
		options = append(options, accountOptionItem{
			AccountID: acc.AccountID, AccountName: acc.Name, Site: acc.Site,
		})

		secret, err := utils.Decrypt(acc.AccessSecret)
		if err != nil {
			fetchErrors = append(fetchErrors, gin.H{"account_name": acc.Name, "site": acc.Site, "error": "账号凭证解密失败"})
			continue
		}

		// 证书：一次性拉全部来源（BUY/TEST/UPLOAD），前端按 certificate_source 分标签
		certs, err := aliyun.QuerySslCertificates(acc.AccessKey, secret, acc.Site, acc.AccountID, acc.Name, "")
		if err != nil {
			fetchErrors = append(fetchErrors, gin.H{"account_name": acc.Name, "site": acc.Site, "error": err.Error()})
		} else {
			certificates = append(certificates, certs...)
		}

		// CSR
		list, err := aliyun.QueryCsrs(acc.AccessKey, secret, acc.Site, acc.AccountID, acc.Name)
		if err != nil {
			fetchErrors = append(fetchErrors, gin.H{"account_name": acc.Name, "site": acc.Site, "error": err.Error()})
		} else {
			csrs = append(csrs, list...)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"code": 0,
		"msg":  "success",
		"data": gin.H{
			"certificates": certificates,
			"csrs":         csrs,
			"accounts":     options,
			"errors":       fetchErrors,
		},
	})
}
