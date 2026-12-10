package drive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	cloudtransport "easyshare/internal/cloud/transport"
	"easyshare/internal/httprange"
	"easyshare/internal/task"
)

var ErrDownloadChanged = errors.New("云端正文已变化，请重新发起下载")
var ErrDownloadIntegrity = errors.New("下载内容校验失败，请重试")

const downloadAttempts = 3
const downloadStall = 30 * time.Second

// 强验证器必须是带引号的单个 ETag；弱 ETag 不能确认两个 Range 来自同一正文。
func strongETag(value string) bool {
	if len(value) < 2 || value[0] != '"' || value[len(value)-1] != '"' {
		return false
	}
	for i := 1; i < len(value)-1; i++ {
		if value[i] < 0x21 || value[i] == '"' || value[i] == 0x7f {
			return false
		}
	}
	return true
}

// OpenDownload 每次重连重新授权。没有强验证器时请求整份正文，再核验旧前缀。
func (c *Client) OpenDownload(ctx context.Context, token, space, path string, offset int64, etag string) (*http.Response, error) {
	if offset < 0 {
		return nil, fmt.Errorf("下载续传位置无效")
	}
	data, err := c.downloadTargets(ctx, token, space, path)
	if err != nil {
		return nil, err
	}
	byteRange, condition := "", ""
	if offset > 0 && strongETag(etag) {
		byteRange, condition = fmt.Sprintf("bytes=%d-", offset), etag
	}
	return c.cloudTransport().OpenConditional(ctx, cloudtransport.Ticket{URL: data.URL, LANURL: data.LANURL}, byteRange, condition)
}

// DownloadOpen 固定任务的空间和对象；签名由实际客户端取得，不进入持久检查点。
type DownloadOpen func(context.Context, int64, string) (*http.Response, error)

// DownloadToPartial 在同一领取内短重连，失败或暂停前刷盘；不自动恢复已暂停的任务。
func DownloadToPartial(ctx context.Context, partial *task.DownloadPartial, expectedMD5 string, open DownloadOpen, current func() error, report ProgressFunc) error {
	if open == nil {
		return fmt.Errorf("下载取数器未配置")
	}
	if current == nil {
		current = ctx.Err
	}
	if err := current(); err != nil {
		return err
	}
	if report != nil {
		report(partial.Offset(), partial.Total())
	}
	var lastErr error
	for attempt := 0; partial.Offset() < partial.Total() && attempt < downloadAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return errors.Join(err, partial.Checkpoint())
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return errors.Join(ctx.Err(), partial.Checkpoint())
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		retry, err := downloadPartialAttempt(ctx, partial, open, current, report)
		if checkpointErr := partial.Checkpoint(); checkpointErr != nil {
			return errors.Join(err, checkpointErr)
		}
		if err == nil {
			lastErr = nil
			break
		}
		lastErr = err
		if !retry || ctx.Err() != nil {
			return err
		}
	}
	if partial.Offset() != partial.Total() {
		return fmt.Errorf("下载中断，已保存 %d 字节，可继续下载：%w", partial.Offset(), lastErr)
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(err, partial.Checkpoint())
	}
	if err := current(); err != nil {
		return err
	}
	if expectedMD5 != "" && !strings.EqualFold(partial.MD5(), expectedMD5) {
		return ErrDownloadIntegrity
	}
	if err := partial.Checkpoint(); err != nil {
		return err
	}
	return partial.Verify(ctx)
}

// 区间、长度、编码和验证器在写入前核验；200 兼容响应必须先重算并匹配旧前缀。
func downloadPartialAttempt(ctx context.Context, partial *task.DownloadPartial, open DownloadOpen, current func() error, report ProgressFunc) (bool, error) {
	if err := current(); err != nil {
		return false, err
	}
	attemptCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	offset := partial.Offset()
	response, err := open(attemptCtx, offset, partial.ETag())
	if err != nil {
		return true, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusPreconditionFailed || response.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return false, ErrDownloadChanged
	}
	if response.StatusCode != http.StatusOK && response.StatusCode != http.StatusPartialContent {
		return response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500,
			fmt.Errorf("对象存储返回 HTTP %d", response.StatusCode)
	}
	if response.Uncompressed || response.Header.Get("Content-Encoding") != "" && !strings.EqualFold(response.Header.Get("Content-Encoding"), "identity") {
		return false, fmt.Errorf("下载正文使用了不支持续传的内容编码")
	}
	expectedLength := partial.Total()
	if response.StatusCode == http.StatusPartialContent {
		start, end, total, ok := httprange.ParseContentRange(response.Header.Get("Content-Range"))
		if !ok || start != offset || end != partial.Total()-1 || total != partial.Total() {
			return false, fmt.Errorf("下载响应区间与原文件不一致")
		}
		expectedLength -= offset
		if offset > 0 && (!strongETag(partial.ETag()) || response.Header.Get("ETag") != partial.ETag()) {
			return false, ErrDownloadChanged
		}
	}
	if response.ContentLength >= 0 && response.ContentLength != expectedLength {
		return false, fmt.Errorf("下载响应长度与原文件不一致")
	}
	etag := response.Header.Get("ETag")
	if offset > 0 && strongETag(partial.ETag()) && etag != "" && etag != partial.ETag() {
		return false, ErrDownloadChanged
	}
	reader, stop := cloudtransport.WatchReader(response.Body, downloadStall, func() { cancel(io.ErrNoProgress) })
	defer stop()
	if response.StatusCode == http.StatusOK && offset > 0 {
		prefix := sha256.New()
		if _, err := io.CopyN(prefix, &downloadContextReader{ctx: attemptCtx, reader: reader, current: current}, offset); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				cloudtransport.ReportReadFailure(response.Body)
			}
			return true, fmt.Errorf("重新核验下载前缀中断：%w", err)
		}
		if hex.EncodeToString(prefix.Sum(nil)) != partial.PrefixSHA256() {
			return false, ErrDownloadChanged
		}
	}
	if strongETag(etag) {
		if err := partial.SetETag(etag); err != nil {
			return false, err
		}
	}
	buffer := make([]byte, 256*1024)
	for {
		if err := attemptCtx.Err(); err != nil {
			return true, err
		}
		n, readErr := reader.Read(buffer)
		if err := current(); err != nil {
			return false, err
		}
		if n > 0 {
			if int64(n) > partial.Total()-partial.Offset() {
				return false, fmt.Errorf("下载正文超过预期长度：%w", ErrDownloadIntegrity)
			}
			if _, err := partial.Write(buffer[:n]); err != nil {
				return false, fmt.Errorf("保存下载片段：%w", err)
			}
			if report != nil {
				report(partial.Offset(), partial.Total())
			}
		}
		if readErr == io.EOF {
			if partial.Offset() != partial.Total() {
				cloudtransport.ReportReadFailure(response.Body)
				return true, io.ErrUnexpectedEOF
			}
			return false, nil
		}
		if readErr != nil {
			return true, fmt.Errorf("下载正文中断：%w", readErr)
		}
	}
}

type downloadContextReader struct {
	ctx     context.Context
	reader  io.Reader
	current func() error
}

func (r *downloadContextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if err := r.current(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}
