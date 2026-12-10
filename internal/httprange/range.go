// Package httprange 提供**带 Range 的按需读取**，用于对象存储的预签名 GET。
//
// ── 为什么单独一个包 ────────────────────────────────────────────
//
// 本仓有两条「按需读取云端对象」的路径，它们各自需要区间读取：
//
//   - internal/cfmount：CfApi 占位符的 FETCH_DATA 回调（要任意区间）；
//   - internal/spacedav：WebDAV 的 readFile.Seek（视频拖动、大文件定位）。
//
// 两处都需要「拿预签名 URL 发带 Range 的 GET，并处理服务端不支持 Range 的情况」，
// 所以提成共用包，避免两份实现漂移。
//
// ── 为什么客户端加 Range 是可行的 ───────────────────────────────
//
// 控制面签发预签名 URL 时只签了 bucket + key
// （`DriveStorage.presignGetAt` → `getObjectRequest(r -> r.bucket(...).key(...))`），
// **没有把任何请求头纳入签名**。SigV4 的语义是「签名时未列出的头不参与校验」，
// 所以客户端**可以自由添加 `Range` 头**——它不在 SignedHeaders 里，不影响验签。
//
// 因此这件事不需要改 platform-drive：拿到 URL 自己发带 Range 的 GET 即可。
//
// ✅ **前提已于 2026-10-18 活栈实测**：本机 RustFS 上对 3 MB 对象请求首/中/尾三段，
// 均回 `206` 且 `content-range` 与字节数精确（探针 `scripts/diag/presign-range-probe.mjs`，
// 换存储后端时重跑一次）。实现里仍保留**完整回退**：服务端返回 200（忽略 Range）时
// 按整份读取处理——「服务端支持」是性能优化，「不支持」只退回原行为，**不影响正确性**。
package httprange

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// 本文件实现**带 Range 的按需读取**，替掉原先「每次读整份对象」的缺陷。
//
// ── 为什么客户端改就够了 ────────────────────────────────────────
//
// 控制面签发预签名 URL 时只签了 bucket + key
// （`DriveStorage.presignGetAt` → `getObjectRequest(r -> r.bucket(...).key(...))`），
// **没有把任何请求头纳入签名**。SigV4 的语义是「签名时未列出的头不参与校验」，
// 所以客户端**可以自由添加 `Range` 头**——它不在 SignedHeaders 里，不影响验签。
//
// 因此本缺陷不需要改 platform-drive：`drive.Client.PresignGet` 已经是导出方法，
// 本包拿 URL 自己发带 Range 的 GET 即可。这与 `internal/spacedav` 的 `Seek`
// 注释里那句「预签名 URL 没有暴露该能力」相反——**能力是有的，只是先前没试**。
//
// ✅ **前提已于 2026-10-18 活栈实测**：本机 RustFS 上对 3 MB 对象请求首/中/尾三段，
// 均回 `206` 且 `content-range` 与字节数精确（探针 `scripts/diag/presign-range-probe.mjs`，
// 换存储后端时重跑一次）。实现里仍保留**完整回退**：服务端返回 200（忽略 Range）时
// 按整份读取处理——「服务端支持」是性能优化，「不支持」只退回原行为，**不影响正确性**。

// Fetcher 用一个预签名 URL 发带 Range 的 GET。
type Fetcher struct {
	http *http.Client
	// presign 取预签名 URL。签名参数由调用方通过闭包绑定，
	// 这样本包不必知道「控制面/空间/令牌」这些概念。
	presign func(ctx context.Context) (string, error)
	// open 由实际云盘客户端完成授权、内网选择与默认入口回退。
	open func(ctx context.Context, byteRange string) (*http.Response, error)
}

// NewFetcherWithOpen 复用相同的区间校验，不把网络选择散落到每个原生入口。
func NewFetcherWithOpen(open func(ctx context.Context, byteRange string) (*http.Response, error)) *Fetcher {
	return &Fetcher{open: open}
}

// NewFetcher 构造 Range 取数器。
func NewFetcher(presign func(ctx context.Context) (string, error)) *Fetcher {
	return &Fetcher{
		http:    rangeHTTPClient,
		presign: presign,
	}
}

// 各读取器共享连接池；每次水合创建Transport会丢掉连接复用并积累空闲连接。
// 总读取时间由ctx控制，保留标准传输层的拨号、TLS和HTTP/2行为。
var rangeHTTPClient = &http.Client{Transport: func() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.IdleConnTimeout = 30 * time.Second
	return transport
}()}

// Fetch 取 [offset, offset+length) 区间，返回其读取器。
//
// 返回的reader只覆盖请求区间；200回退按流跳过前缀，不将整个对象装入内存。
func (r *Fetcher) Fetch(ctx context.Context, offset, length int64) (io.ReadCloser, error) {
	if offset < 0 || length <= 0 || offset > math.MaxInt64-length {
		return nil, fmt.Errorf("httprange: 无效区间 %d+%d", offset, length)
	}
	byteRange := fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
	var resp *http.Response
	var err error
	if r.open != nil {
		resp, err = r.open(ctx, byteRange)
	} else {
		if r.presign == nil {
			return nil, fmt.Errorf("httprange: 未配置取数器")
		}
		var target string
		target, err = r.presign(ctx)
		if err != nil {
			return nil, fmt.Errorf("httprange: 取预签名 URL 失败: %w", err)
		}
		var req *http.Request
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Range", byteRange)
		resp, err = r.http.Do(req)
	}
	if err != nil {
		return nil, fmt.Errorf("httprange: Range 请求失败: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusPartialContent:
		start, end, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		wantedEnd := offset + length - 1
		if ok && total >= 0 && wantedEnd >= total {
			wantedEnd = total - 1
		}
		if !ok || start != offset || end != wantedEnd {
			resp.Body.Close()
			return nil, fmt.Errorf("httprange: 响应区间与请求不符（%q，请求 %d+%d）", resp.Header.Get("Content-Range"), offset, length)
		}
		// 以服务端声明且已经核验的区间为准，合法的对象末尾可以少于请求长度。
		return &countingReadCloser{rc: resp.Body, expect: end - start + 1}, nil

	case http.StatusOK:
		if _, err := io.CopyN(io.Discard, resp.Body, offset); err != nil {
			resp.Body.Close()
			return nil, fmt.Errorf("httprange: 跳过对象前缀 %d 失败: %w", offset, err)
		}
		return &limitedReadCloser{Reader: io.LimitReader(resp.Body, length), closer: resp.Body}, nil

	case http.StatusRequestedRangeNotSatisfiable:
		// 区间越界：这是合法结果（例如文件被截短），如实报出而不当异常。
		resp.Body.Close()
		return nil, fmt.Errorf("httprange: 区间 %d+%d 越界（对象可能已变更）", offset, length)

	default:
		resp.Body.Close()
		return nil, fmt.Errorf("httprange: 对象存储返回 HTTP %d", resp.StatusCode)
	}
}

type limitedReadCloser struct {
	io.Reader
	closer io.Closer
}

func (r *limitedReadCloser) Close() error { return r.closer.Close() }

// countingReadCloser 包装 206 响应的 body，并在读到预期长度前就结束时报错。
//
// 为什么要额外检查：S3 兼容实现若返回 206 但 body 短于 Content-Range 声称的长度，
// 上层会拿到静默截断的数据。宁可报错，也不要让用户读到半个文件。
type countingReadCloser struct {
	rc     io.ReadCloser
	expect int64
	read   int64
}

func (c *countingReadCloser) Read(p []byte) (int, error) {
	if c.read == c.expect {
		return 0, io.EOF
	}
	if int64(len(p)) > c.expect-c.read {
		p = p[:c.expect-c.read]
	}
	n, err := c.rc.Read(p)
	c.read += int64(n)
	if err == io.EOF && c.read < c.expect {
		return n, fmt.Errorf("httprange: 响应体提前结束（拿到 %d，期望 %d）: %w",
			c.read, c.expect, io.ErrUnexpectedEOF)
	}
	return n, err
}

func (c *countingReadCloser) Close() error { return c.rc.Close() }

// ParseContentRangeTotal 从 Content-Range 头解析对象总大小（诊断用）。
//
// 格式：`bytes 0-1023/2048`。解析失败返回 0,false。
func ParseContentRangeTotal(v string) (int64, bool) {
	_, _, total, ok := parseContentRange(v)
	if !ok || total < 0 {
		return 0, false
	}
	return total, true
}

// ParseContentRange 让持久下载复用原生入口的单区间解析，未知总长仍返回 -1。
func ParseContentRange(v string) (start, end, total int64, ok bool) {
	return parseContentRange(v)
}

// parseContentRange只接受单个合法字节区间；未知总长用-1表达，不能推断成空文件。
func parseContentRange(v string) (start, end, total int64, ok bool) {
	fields := strings.Fields(v)
	if len(fields) != 2 || !strings.EqualFold(fields[0], "bytes") {
		return 0, 0, 0, false
	}
	interval, size, found := strings.Cut(fields[1], "/")
	left, right, rangeFound := strings.Cut(interval, "-")
	start, startErr := strconv.ParseInt(left, 10, 64)
	end, endErr := strconv.ParseInt(right, 10, 64)
	if !found || !rangeFound || startErr != nil || endErr != nil || start < 0 || end < start || end-start == math.MaxInt64 {
		return 0, 0, 0, false
	}
	if size == "*" {
		return start, end, -1, true
	}
	total, err := strconv.ParseInt(size, 10, 64)
	return start, end, total, err == nil && total > end
}
