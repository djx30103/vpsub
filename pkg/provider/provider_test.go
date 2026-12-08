package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/djx30103/vpsub/pkg/provider/base"
	"github.com/djx30103/vpsub/pkg/provider/cloudcone"
	"github.com/djx30103/vpsub/pkg/provider/vmrack"
)

func TestIsValidProvider_识别CloudCone类型(t *testing.T) {
	t.Parallel()

	assert.True(t, IsValidProvider(ProviderType_CloudCone))
}

func TestNewProvider_创建CloudCone客户端(t *testing.T) {
	t.Parallel()

	client, err := NewProvider(base.APIRequestInfo{
		ProviderType: ProviderType_CloudCone,
	})
	require.NoError(t, err)
	assert.IsType(t, (*cloudcone.Client)(nil), client)
}

func TestNewProvider_注册并创建VMRack客户端(t *testing.T) {
	t.Parallel()

	assert.True(t, IsValidProvider("vmrack"))
	client, err := NewProvider(base.APIRequestInfo{
		ProviderType: "vmrack",
		APIID:        "test-access:2013000000000000001",
		APIKey:       "test-signing-key",
	})
	require.NoError(t, err)
	assert.IsType(t, (*vmrack.Client)(nil), client)
}
