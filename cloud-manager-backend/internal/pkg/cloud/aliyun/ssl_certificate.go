package aliyun

// 阿里云数字证书管理服务 CAS（2020-04-07）证书与 CSR 查询。
// 文档:
//   - ListCertificates: https://help.aliyun.com/zh/ssl-certificate/developer-reference/api-cas-2020-04-07-listcertificates
//   - ListCsr:          https://help.aliyun.com/zh/ssl-certificate/developer-reference/api-cas-2020-04-07-listcsr
//
// 说明：
//   - 旧版 2018-07-13 / 2020-06-19 已于 2024-12-31 下线，必须用 2020-04-07。
//   - 分页参数是 CurrentPage / ShowSize（不是 PageNum/PageSize）。
//   - CertificateSource 区分分类：BUY=正式证书, TEST=个人测试证书, UPLOAD=上传证书。
//   - 国内站 endpoint cas.aliyuncs.com；国际站 cas.ap-southeast-1.aliyuncs.com。
//   - 这是账号级实时数据，不落库，按账号遍历后合并返回（与资源包同范式）。

import (
	"fmt"
	"time"

	openapi "github.com/alibabacloud-go/darabonba-openapi/v2/client"
	openapiutil "github.com/alibabacloud-go/openapi-util/service"
	"github.com/alibabacloud-go/tea/tea"
)

const casAPIVersion = "2020-04-07"

// SslCertificateItem 统一后的证书结构（字段对齐 CAS ListCertificates 返回）
type SslCertificateItem struct {
	CertificateID     string   `json:"certificate_id"`
	CertificateName   string   `json:"certificate_name"`
	CertificateSource string   `json:"certificate_source"` // BUY 正式 / TEST 个人测试 / UPLOAD 上传
	Status            string   `json:"status"`             // issued / willExpire / expired / revoked
	Domain            string   `json:"domain"`             // 绑定域名（逗号分隔）
	CommonName        string   `json:"common_name"`
	SubjectAltNames   []string `json:"subject_alt_names"`
	Brand             string   `json:"brand"`             // Issuer，CA 品牌
	CertificateType   string   `json:"certificate_type"`   // DV / OV / EV
	Algorithm         string   `json:"algorithm"`          // RSA / ECC / SM2
	KeySize           int64    `json:"key_size"`
	NotBefore         int64    `json:"not_before"` // 毫秒时间戳
	NotAfter          int64    `json:"not_after"`  // 毫秒时间戳，到期时间
	InstanceID        string   `json:"instance_id"`
	ExistPrivateKey   bool     `json:"exist_private_key"`
	AccountID         string   `json:"account_id"`   // 本平台附加
	AccountName       string   `json:"account_name"` // 本平台附加
	Site              string   `json:"site"`         // cn / intl
}

// CsrItem 统一后的 CSR 结构（字段对齐 CAS ListCsr 返回）
type CsrItem struct {
	CsrID        int64  `json:"csr_id"`
	Name         string `json:"name"`
	CommonName   string `json:"common_name"` // 主域名
	Sans         string `json:"sans"`        // 备用域名，逗号分隔
	Algorithm    string `json:"algorithm"`   // RSA / ECC / SM2
	KeySize      int64  `json:"key_size"`
	CountryCode  string `json:"country_code"`
	Province     string `json:"province"`
	Locality     string `json:"locality"`
	CorpName     string `json:"corp_name"`
	Department   string `json:"department"`
	HasPrivateKey bool  `json:"has_private_key"`
	AccountID    string `json:"account_id"`
	AccountName  string `json:"account_name"`
	Site         string `json:"site"`
}

func casEndpoint(site string) string {
	if site == "intl" {
		return "cas.ap-southeast-1.aliyuncs.com"
	}
	return "cas.aliyuncs.com"
}

// QuerySslCertificates 查询单个阿里云账号下的全部证书（自动翻页）。
// source 传空表示全部；否则传 BUY/TEST/UPLOAD。
func QuerySslCertificates(accessKeyID, accessKeySecret, site, accountID, accountName, source string) ([]SslCertificateItem, error) {
	endpoint := casEndpoint(site)
	page := 1
	pageSize := 100 // CAS ListCertificates ShowSize 最大 100
	var all []SslCertificateItem

	for {
		params := CreateCommonAPIParams("ListCertificates", casAPIVersion)
		queries := map[string]any{
			"CurrentPage": tea.Int(page),
			"ShowSize":    tea.Int(pageSize),
		}
		if source != "" {
			queries["CertificateSource"] = tea.String(source)
		}
		request := &openapi.OpenApiRequest{Query: openapiutil.Query(queries)}

		jsondata, err := RequestCommonAPI(accessKeyID, accessKeySecret, endpoint, params, request)
		if err != nil {
			return all, fmt.Errorf("调用 ListCertificates 失败: %w", err)
		}

		list := jsondata.Get("body.CertificateList").Array()
		for _, item := range list {
			sans := make([]string, 0)
			for _, s := range item.Get("SubjectAlternativeNames").Array() {
				sans = append(sans, s.String())
			}
			all = append(all, SslCertificateItem{
				CertificateID:     item.Get("CertificateId").String(),
				CertificateName:   item.Get("CertificateName").String(),
				CertificateSource: item.Get("CertificateSource").String(),
				Status:            item.Get("CertificateStatus").String(),
				Domain:            item.Get("Domain").String(),
				CommonName:        item.Get("CommonName").String(),
				SubjectAltNames:   sans,
				Brand:             item.Get("Issuer").String(),
				CertificateType:   item.Get("CertificateType").String(),
				Algorithm:         item.Get("Algorithm").String(),
				KeySize:           item.Get("KeySize").Int(),
				NotBefore:         item.Get("NotBefore").Int(),
				NotAfter:          item.Get("NotAfter").Int(),
				InstanceID:        item.Get("InstanceId").String(),
				ExistPrivateKey:   item.Get("ExistPrivateKey").Bool(),
				AccountID:         accountID,
				AccountName:       accountName,
				Site:              site,
			})
		}

		total := int(jsondata.Get("body.TotalCount").Int())
		if len(list) < pageSize || page*pageSize >= total {
			break
		}
		page++
	}
	return all, nil
}

// QueryCsrs 查询单个阿里云账号下的全部 CSR（自动翻页）。
func QueryCsrs(accessKeyID, accessKeySecret, site, accountID, accountName string) ([]CsrItem, error) {
	endpoint := casEndpoint(site)
	page := 1
	pageSize := 100
	var all []CsrItem

	for {
		params := CreateCommonAPIParams("ListCsr", casAPIVersion)
		queries := map[string]any{
			"CurrentPage": tea.Int(page),
			"ShowSize":    tea.Int(pageSize),
		}
		request := &openapi.OpenApiRequest{Query: openapiutil.Query(queries)}

		jsondata, err := RequestCommonAPI(accessKeyID, accessKeySecret, endpoint, params, request)
		if err != nil {
			return all, fmt.Errorf("调用 ListCsr 失败: %w", err)
		}

		list := jsondata.Get("body.CsrList").Array()
		for _, item := range list {
			all = append(all, CsrItem{
				CsrID:         item.Get("CsrId").Int(),
				Name:          item.Get("Name").String(),
				CommonName:    item.Get("CommonName").String(),
				Sans:          item.Get("Sans").String(),
				Algorithm:     item.Get("Algorithm").String(),
				KeySize:       item.Get("KeySize").Int(),
				CountryCode:   item.Get("CountryCode").String(),
				Province:      item.Get("Province").String(),
				Locality:      item.Get("Locality").String(),
				CorpName:      item.Get("CorpName").String(),
				Department:    item.Get("Department").String(),
				HasPrivateKey: item.Get("HasPrivateKey").Bool(),
				AccountID:     accountID,
				AccountName:   accountName,
				Site:          site,
			})
		}

		total := int(jsondata.Get("body.TotalCount").Int())
		if len(list) < pageSize || page*pageSize >= total {
			break
		}
		page++
	}
	return all, nil
}

// CertDaysLeft 由到期毫秒时间戳算剩余天数（向下取整，负数表示已过期）。
func CertDaysLeft(notAfterMs int64) int {
	if notAfterMs <= 0 {
		return 0
	}
	expire := time.UnixMilli(notAfterMs)
	return int(time.Until(expire).Hours() / 24)
}
