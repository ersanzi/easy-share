package drive

import (
	"context"
	cloudtransport "easyshare/internal/cloud/transport"
	"easyshare/internal/httprange"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// TransferRoute 复用云盘与成员投递的安全诊断字段，不包含短期签名。
type TransferRoute = cloudtransport.Route

func (c *Client) cloudTransport() *cloudtransport.Client {
	return &cloudtransport.Client{Scope: c.baseURL, HTTP: c.transfer, Observe: c.OnTransfer}
}

func (c *Client) downloadTargets(ctx context.Context, token, space, path string) (presignData, error) {
	body, err := json.Marshal(map[string]string{"space": normalizeSpace(space), "path": path})
	if err != nil {
		return presignData{}, err
	}
	var data presignData
	if err = c.call(ctx, http.MethodPost, "/easyshare/drive/presign-get", token, body, &data); err != nil {
		return presignData{}, err
	}
	if data.URL == "" {
		return presignData{}, fmt.Errorf("控制面未返回下载地址")
	}
	return data, nil
}

func (c *Client) downloadResponse(ctx context.Context, token, space, path, byteRange string) (*http.Response, error) {
	data, err := c.downloadTargets(ctx, token, space, path)
	if err != nil {
		return nil, err
	}
	return c.cloudTransport().Open(ctx, cloudtransport.Ticket{URL: data.URL, LANURL: data.LANURL}, byteRange)
}

// OpenContent 用于本机预览网关；保留存储的状态、长度和区间头，不把签名交给页面。
func (c *Client) OpenContent(ctx context.Context, token, space, path, byteRange string) (*http.Response, error) {
	return c.downloadResponse(ctx, token, space, path, byteRange)
}

// OpenRange 原生入口仍核对 Range，内网失败由同一下载器回退默认地址。
func (c *Client) OpenRange(ctx context.Context, token, space, path string, offset, length int64) (io.ReadCloser, error) {
	return httprange.NewFetcherWithOpen(func(ctx context.Context, byteRange string) (*http.Response, error) {
		return c.downloadResponse(ctx, token, space, path, byteRange)
	}).Fetch(ctx, offset, length)
}

func (c *Client) putTransferTargets(ctx context.Context, data presignData, size int64, bodyFn func() io.Reader, retries int, requireETag bool) (string, error) {
	return c.cloudTransport().Put(ctx, cloudtransport.Ticket{URL: data.URL, LANURL: data.LANURL}, size, bodyFn, retries, requireETag)
}
