package cloudcone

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

func TestGetServiceInfo_查询实例流量(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/api/v2/compute/179781/information", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		assert.Equal(t, "cloudcone-secret", r.Header.Get("App-Secret"))
		assert.Equal(t, "cloudcone-hash", r.Header.Get("Hash"))
		assert.NotEmpty(t, r.Header.Get("User-Agent"))

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"status": 1,
			"message": "Instance retrieved",
			"__data": {
				"instances": {
					"bandwidth": {
						"used": 0.59,
						"total": 3
					},
					"next_due": "2020-09-22"
				}
			}
		}`)
	}))
	t.Cleanup(server.Close)

	client := New(base.APIRequestInfo{
		APIID:          "cloudcone-hash: 179781",
		APIKey:         " cloudcone-secret ",
		RequestTimeout: time.Second,
	})
	client.baseURL = server.URL

	info, err := client.GetServiceInfo(t.Context())
	require.NoError(t, err)
	assert.Equal(t, &base.APIResponseInfo{
		Upload:   324355930194,
		Download: 324355930194,
		Total:    3 * bytesize.TB,
	}, info)
}

func TestGetServiceInfo_拒绝带鉴权的重定向(t *testing.T) {
	t.Parallel()

	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("unexpected request to redirect destination")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(destination.Close)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)

	client := New(base.APIRequestInfo{
		APIID:          "cloudcone-hash:179781",
		APIKey:         "cloudcone-secret",
		RequestTimeout: time.Second,
	})
	client.baseURL = server.URL
	info, err := client.GetServiceInfo(t.Context())
	require.ErrorContains(t, err, "status code: 307")
	assert.Nil(t, info)
}

func TestParseServiceInfoResponse_拒绝失败和不完整的实例响应(t *testing.T) {
	t.Parallel()

	info, err := parseServiceInfoResponse([]byte(`{"status":0,"__data":{"errors":"Auth Error"}}`))
	require.ErrorContains(t, err, "status: 0")
	assert.Nil(t, info)

	info, err = parseServiceInfoResponse([]byte(`{"status":1,"__data":{"instances":null}}`))
	require.ErrorContains(t, err, "missing __data.instances")
	assert.Nil(t, info)
}

func TestParseServiceInfoResponse_可用的流量字段照常返回(t *testing.T) {
	t.Parallel()

	info, err := parseServiceInfoResponse([]byte(`{"status":1,"__data":{"instances":{"bandwidth":{"used":2,"total":null}}}}`))
	require.NoError(t, err)
	assert.Equal(t, &base.APIResponseInfo{Upload: bytesize.TB, Download: bytesize.TB}, info)

	info, err = parseServiceInfoResponse([]byte(`{"status":1,"__data":{"instances":{"bandwidth":{"total":3}}}}`))
	require.NoError(t, err)
	assert.Equal(t, &base.APIResponseInfo{Total: 3 * bytesize.TB}, info)
}
