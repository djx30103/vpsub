package vmrack

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/djx30103/vpsub/pkg/bytesize"
	"github.com/djx30103/vpsub/pkg/provider/base"
)

func TestSignRequest_按VM4协议计算签名(t *testing.T) {
	t.Parallel()

	client := New(base.APIRequestInfo{
		APIID:  "test-access:2013000000000000001",
		APIKey: "test-signing-key",
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"https://openapi-la.vmrack.net/v1/cloud/servers/2013000000000000001", nil)
	require.NoError(t, err)

	client.signRequest(req, time.Date(2026, 3, 26, 19, 33, 6, 0, time.FixedZone("UTC+8", 8*60*60)))

	assert.Equal(t, "20260326T113306Z", req.Header.Get("X-VM-Date"))
	assert.Equal(t, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		req.Header.Get("X-VM-Content-Sha256"))
	assert.Equal(t, "VM4-HMAC-SHA256 Credential=test-access/20260326/la/v3/vm4_request, "+
		"SignedHeaders=host;x-vm-content-sha256;x-vm-date, "+
		"Signature=50b263c4436ed609edf71f50c4e34fa2fb4477b9386b3a1a301dbfb4985e03d5",
		req.Header.Get("Authorization"))
}

func TestGetServiceInfo_处理实例流量响应(t *testing.T) {
	t.Parallel()

	const instanceID = "2013000000000000001"
	const resetAt = 1731536000
	cases := []struct {
		name     string
		response string
		status   int
		want     *base.APIResponseInfo
		wantErr  string
	}{
		{
			name:     "读取精确字节数",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":100,"unit":1,"used":"1073741825","reset_at":"1731536000"}}}}}`,
			want: &base.APIResponseInfo{
				Upload:   bytesize.GB / 2,
				Download: bytesize.GB/2 + 1,
				Total:    100 * bytesize.GB,
				Expire:   resetAt,
			},
		},
		{
			name:     "TB配额和数字字节数",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":2,"unit":"2","used":3,"reset_at":"1731536000"}}}}}`,
			want: &base.APIResponseInfo{
				Upload:   1,
				Download: 2,
				Total:    2 * bytesize.TB,
				Expire:   resetAt,
			},
		},
		{
			name: "零字节用量",
			response: `{
				"code":12156200,
				"message":"Success",
				"data":{"server":{"network":{"traffic":{"quota":100,"unit":1,"used":0,"reset_at":"1731536000"}}}}
			}`,
			want: &base.APIResponseInfo{
				Total:  100 * bytesize.GB,
				Expire: resetAt,
			},
		},
		{
			name:     "无限配额和未知重置时间",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":0,"unit":1,"used":"2147483648","reset_at":null}}}}}`,
			want: &base.APIResponseInfo{
				Upload:   bytesize.GB,
				Download: bytesize.GB,
			},
		},
		{
			name:     "缺少流量数据",
			response: `{"code":12156200,"data":{"server":{"network":{}}}}`,
			want:     &base.APIResponseInfo{},
		},
		{
			name:     "缺少配额",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"used":"2147483648"}}}}}`,
			want: &base.APIResponseInfo{
				Upload:   bytesize.GB,
				Download: bytesize.GB,
			},
		},
		{
			name:     "字节用量为空时忽略旧字段",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":1,"unit":1,"used":null,"used_gb":"2"}}}}}`,
			want:     &base.APIResponseInfo{Total: bytesize.GB},
		},
		{
			name:     "未知配额单位",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":1,"unit":"0","used":"128849018880","reset_at":1731536000}}}}}`,
			want: &base.APIResponseInfo{
				Upload:   60 * bytesize.GB,
				Download: 60 * bytesize.GB,
				Expire:   resetAt,
			},
		},
		{
			name:     "缺少实例详情",
			response: `{"code":12156200,"data":{}}`,
			wantErr:  "missing data.server",
		},
		{
			name:     "HTTP 200鉴权失败",
			response: `{"code":12156426,"reason":"","message":"Missing x-amz-date or x-vm-date.","metadata":null}`,
			wantErr:  "API error code 12156426",
		},
		{
			name:     "用量格式错误",
			response: `{"code":12156200,"data":{"server":{"network":{"traffic":{"quota":100,"unit":1,"used":"bad"}}}}}`,
			wantErr:  "decode vmrack service info",
		},
		{
			name:    "上游鉴权失败",
			status:  http.StatusUnauthorized,
			wantErr: "status code: 401",
		},
		{
			name:    "签名请求拒绝重定向",
			status:  http.StatusTemporaryRedirect,
			wantErr: "status code: 307",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/v1/cloud/servers/"+instanceID, r.URL.Path)
				assert.Empty(t, r.URL.RawQuery)
				assert.Contains(t, r.Header.Get("Authorization"), "VM4-HMAC-SHA256 Credential=test-access/")
				assert.NotEmpty(t, r.Header.Get("X-VM-Date"))
				assert.NotEmpty(t, r.Header.Get("X-VM-Content-Sha256"))
				if tc.status == http.StatusTemporaryRedirect {
					http.Redirect(w, r, "/other-host-path", tc.status)
					return
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.response)
			}))
			t.Cleanup(server.Close)

			client := New(base.APIRequestInfo{
				APIID:          "test-access:" + instanceID,
				APIKey:         "test-signing-key",
				RequestTimeout: time.Second,
			})
			client.baseURL = server.URL

			info, err := client.GetServiceInfo(t.Context())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.Nil(t, info)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, info)
		})
	}
}
