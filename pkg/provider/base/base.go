package base

import "time"

type APIResponseInfo struct {
	Upload   int64
	Download int64
	Total    int64 // 流量配额（字节）。无法取得配额或不限流量时为 0。
	Expire   int64 // 流量重置时间戳，0 表示未知。
}

type APIRequestInfo struct {
	APIID          string
	APIKey         string
	ProviderType   string
	RequestTimeout time.Duration
}
