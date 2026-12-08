package cloudcone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	"github.com/djx30103/vpsub/pkg/bytesize"
	"github.com/djx30103/vpsub/pkg/provider/base"
)

type Client struct {
	apiHash    string
	instanceID string
	apiSecret  string

	baseURL string
	httpCli *http.Client
}

type serviceInfoResponse struct {
	Status int `json:"status"`
	Data   struct {
		Instance *instanceInfo `json:"instances"`
	} `json:"__data"`
}

type instanceInfo struct {
	Bandwidth struct {
		Used  float64 `json:"used"`
		Total float64 `json:"total"`
	} `json:"bandwidth"`
}

// New 用于根据账号信息创建 CloudCone API 客户端。
// 参数含义：info 为调用接口所需的认证信息和请求超时配置；其中 APIID 约定为“apiHash:instanceID”。
// 返回值：返回初始化完成的客户端。
func New(info base.APIRequestInfo) *Client {
	apiHash, instanceID, _ := strings.Cut(info.APIID, ":")

	return &Client{
		apiHash:    strings.TrimSpace(apiHash),
		instanceID: strings.TrimSpace(instanceID),
		apiSecret:  strings.TrimSpace(info.APIKey),
		baseURL:    "https://api.cloudcone.com",
		httpCli: &http.Client{
			Timeout: info.RequestTimeout,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				// CloudCone 使用自定义鉴权头，避免将密钥转发到重定向目标。
				return http.ErrUseLastResponse
			},
		},
	}
}

// GetServiceInfo 用于查询 CloudCone 当前实例的流量使用情况。
// 参数含义：ctx 为本次请求的上下文，用于控制超时和取消。
// 返回值：返回统一格式的流量信息；若请求、解析或字段校验失败则返回错误。
func (c *Client) GetServiceInfo(ctx context.Context) (*base.APIResponseInfo, error) {
	if c.apiHash == "" || c.instanceID == "" || strings.Contains(c.instanceID, ":") {
		return nil, errors.New("cloudcone api_id must be apiHash:instanceID")
	}
	if c.apiSecret == "" {
		return nil, errors.New("cloudcone api_key is required")
	}

	requestURL := c.baseURL + "/api/v2/compute/" + url.PathEscape(c.instanceID) + "/information"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create service info request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("App-Secret", c.apiSecret)
	req.Header.Set("Hash", c.apiHash)

	body, err := base.DoRequest(c.httpCli, req)
	if err != nil {
		return nil, err
	}
	return parseServiceInfoResponse(body)
}

// parseServiceInfoResponse 用于解析 CloudCone 实例详情响应中的流量信息。
// 参数含义：body 为 CloudCone 返回的原始响应体。
// 返回值：返回统一格式的流量信息；若接口返回失败、缺少实例详情或数据非法则返回错误。
func parseServiceInfoResponse(body []byte) (*base.APIResponseInfo, error) {
	resp := new(serviceInfoResponse)
	if err := json.Unmarshal(body, resp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal service info: %w", err)
	}
	if resp.Status != 1 {
		return nil, fmt.Errorf("failed to get cloudcone service info, status: %d", resp.Status)
	}
	if resp.Data.Instance == nil {
		return nil, errors.New("cloudcone service info is missing __data.instances")
	}

	// 官方示例的 bandwidth.total 为 3，对应套餐带宽 3072 GB。
	bandwidth := resp.Data.Instance.Bandwidth
	totalBytes := math.Round(bandwidth.Total * float64(bytesize.TB))
	usedBytes := math.Round(bandwidth.Used * float64(bytesize.TB))
	if bandwidth.Total < 0 || bandwidth.Used < 0 || totalBytes >= 1<<63 || usedBytes >= 1<<63 {
		return nil, errors.New("cloudcone bandwidth is out of byte range")
	}

	used := int64(usedBytes)
	upload := used / 2
	return &base.APIResponseInfo{
		Upload:   upload,
		Download: used - upload,
		Total:    int64(totalBytes),
		// next_due 为账单日期，实例详情未提供流量重置时间。
		Expire: 0,
	}, nil
}
