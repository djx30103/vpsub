package vmrack

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/djx30103/vpsub/pkg/bytesize"
	"github.com/djx30103/vpsub/pkg/provider/base"
)

const (
	region        = "la"
	endpoint      = "https://openapi-la.vmrack.net"
	algorithm     = "VM4-HMAC-SHA256"
	service       = "v3"
	scopeSuffix   = "vm4_request"
	signedHeaders = "host;x-vm-content-sha256;x-vm-date"
	successCode   = 12156200
)

type Client struct {
	accessKey  string
	secretKey  string
	instanceID string

	baseURL string
	httpCli *http.Client
}

type trafficInfo struct {
	Quota   float64     `json:"quota"`
	Unit    json.Number `json:"unit"`
	UsedGB  json.Number `json:"used_gb"`
	ResetAt json.Number `json:"reset_at"`
}

// New 用于根据账号信息创建 VMRack API 客户端。
// 参数含义：info 为认证信息和请求超时配置，其中 APIID 格式为“AccessKey:实例ID”。
// 返回值：返回初始化完成的客户端。
func New(info base.APIRequestInfo) *Client {
	accessKey, instanceID, _ := strings.Cut(info.APIID, ":")

	return &Client{
		accessKey:  strings.TrimSpace(accessKey),
		secretKey:  strings.TrimSpace(info.APIKey),
		instanceID: strings.TrimSpace(instanceID),
		baseURL:    endpoint,
		httpCli: &http.Client{
			Timeout: info.RequestTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// VM4 签名绑定原请求的主机和路径。
				return http.ErrUseLastResponse
			},
		},
	}
}

// GetServiceInfo 用于查询 VMRack 当前实例的流量使用情况。
// 参数含义：ctx 为本次请求的上下文，用于控制超时和取消。
// 返回值：返回统一格式的流量信息，配置、请求或解析失败时返回错误。
func (c *Client) GetServiceInfo(ctx context.Context) (*base.APIResponseInfo, error) {
	if c.accessKey == "" || c.instanceID == "" || strings.Contains(c.instanceID, ":") {
		return nil, errors.New("vmrack api_id must be AccessKey:instanceID")
	}
	if c.secretKey == "" {
		return nil, errors.New("vmrack api_key must contain the SecretKey")
	}

	requestURL := c.baseURL + "/v1/cloud/servers/" + url.PathEscape(c.instanceID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create vmrack service info request: %w", err)
	}
	c.signRequest(req, time.Now())

	body, err := base.DoRequest(c.httpCli, req)
	if err != nil {
		return nil, fmt.Errorf("get vmrack service info: %w", err)
	}

	return parseServiceInfoResponse(body)
}

func parseServiceInfoResponse(body []byte) (*base.APIResponseInfo, error) {
	var detail struct {
		Code int64 `json:"code"`
		Data struct {
			Server *struct {
				Network struct {
					Traffic trafficInfo `json:"traffic"`
				} `json:"network"`
			} `json:"server"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		return nil, fmt.Errorf("decode vmrack service info: %w", err)
	}
	// VMRack 可能用 HTTP 200 返回 OpenAPI 错误。
	if detail.Code != successCode {
		return nil, fmt.Errorf("vmrack service info: API error code %d", detail.Code)
	}
	if detail.Data.Server == nil {
		return nil, errors.New("vmrack service info is missing data.server")
	}

	traffic := detail.Data.Server.Network.Traffic
	var quotaUnit int64
	switch traffic.Unit {
	case "1":
		quotaUnit = bytesize.GB
	case "2":
		quotaUnit = bytesize.TB
	}
	totalBytes := math.Round(traffic.Quota * float64(quotaUnit))
	if (quotaUnit != 0 && traffic.Quota < 0) || totalBytes >= 1<<63 {
		return nil, errors.New("vmrack traffic quota is out of byte range")
	}

	var usedGB float64
	if traffic.UsedGB != "" {
		var err error
		usedGB, err = traffic.UsedGB.Float64()
		if err != nil {
			return nil, fmt.Errorf("parse vmrack used_gb: %w", err)
		}
	}
	usedBytes := math.Round(usedGB * float64(bytesize.GB))
	if usedGB < 0 || usedBytes >= 1<<63 {
		return nil, errors.New("vmrack used_gb is out of byte range")
	}

	var expire int64
	if traffic.ResetAt != "" {
		resetAt, err := traffic.ResetAt.Int64()
		if err != nil {
			return nil, fmt.Errorf("parse vmrack reset_at: %w", err)
		}
		if resetAt < 0 {
			return nil, errors.New("vmrack reset_at cannot be negative")
		}
		expire = resetAt
	}

	// 接口仅提供合计用量，拆分后保留完整的字节数。
	used := int64(usedBytes)
	upload := used / 2
	return &base.APIResponseInfo{
		Upload:   upload,
		Download: used - upload,
		Total:    int64(totalBytes),
		Expire:   expire,
	}, nil
}

func (c *Client) signRequest(req *http.Request, now time.Time) {
	now = now.UTC()
	requestDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	emptyBodyHash := sha256.Sum256(nil)
	payloadHash := hex.EncodeToString(emptyBodyHash[:])
	req.Header.Set("X-VM-Date", requestDate)
	req.Header.Set("X-VM-Content-Sha256", payloadHash)

	canonicalRequest := strings.Join([]string{
		req.Method,
		req.URL.EscapedPath(),
		req.URL.RawQuery,
		"host:" + req.Host,
		"x-vm-content-sha256:" + payloadHash,
		"x-vm-date:" + requestDate,
		"",
		signedHeaders,
		payloadHash,
	}, "\n")

	scope := strings.Join([]string{dateStamp, region, service, scopeSuffix}, "/")
	canonicalHash := sha256.Sum256([]byte(canonicalRequest))
	stringToSign := strings.Join([]string{algorithm, requestDate, scope, hex.EncodeToString(canonicalHash[:])}, "\n")

	dateKey := hmacSHA256([]byte("VM4"+c.secretKey), dateStamp)
	regionKey := hmacSHA256(dateKey, region)
	serviceKey := hmacSHA256(regionKey, service)
	signingKey := hmacSHA256(serviceKey, scopeSuffix)
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	req.Header.Set("Authorization", fmt.Sprintf("%s Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		algorithm, c.accessKey, scope, signedHeaders, signature))
}

func hmacSHA256(key []byte, message string) []byte {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(message))
	return mac.Sum(nil)
}
