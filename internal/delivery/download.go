package delivery

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	cloudtransport "easyshare/internal/cloud/transport"
)

type downloadNetworkError struct{ message string }

func (e *downloadNetworkError) Error() string { return e.message }

// 下载只在正文大小与摘要都正确后发布；原生独占提交保留同名文件。
func downloadFile(ctx context.Context, ticket Ticket, directory string, current func() bool, progress func(int64, int64)) (string, error) {
	return downloadFileWithIdleTimeout(ctx, ticket, directory, current, progress, 45*time.Second)
}

func downloadFileWithIdleTimeout(ctx context.Context, ticket Ticket, directory string, current func() bool, progress func(int64, int64), idle time.Duration) (string, error) {
	name, err := safeName(ticket.FileName)
	if err != nil {
		return "", err
	}
	if ticket.FileSize < 0 || len(ticket.ContentMD5) != 32 {
		return "", fmt.Errorf("文件校验信息无效")
	}
	if _, err = hex.DecodeString(ticket.ContentMD5); err != nil {
		return "", fmt.Errorf("文件摘要无效")
	}
	address, err := url.Parse(ticket.URL)
	if err != nil || address.Host == "" || address.User != nil || address.Scheme != "https" && address.Scheme != "http" {
		return "", fmt.Errorf("文件下载地址无效")
	}
	if !filepath.IsAbs(directory) {
		return "", fmt.Errorf("请选择完整的文件保存目录")
	}
	if err = os.MkdirAll(directory, 0o700); err != nil {
		return "", fmt.Errorf("无法创建接收目录：%w", err)
	}
	temporary, err := os.CreateTemp(directory, ".easyshare-receive-*.part")
	if err != nil {
		return "", fmt.Errorf("接收目录无法写入：%w", err)
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// 大文件不设总时长限制；网络长时间没有正文或账号/权限变化时取消阻塞的 Read。
	timer := time.AfterFunc(idle, cancel)
	defer timer.Stop()
	watchDone := make(chan struct{})
	defer close(watchDone)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-watchDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !current() {
					cancel()
					return
				}
			}
		}
	}()
	// 签名地址使用独立 HTTP 客户端，不能携带控制面的账号令牌。
	transfer := &cloudtransport.Client{Scope: "member-delivery"}
	response, err := transfer.Open(ctx, cloudtransport.Ticket{URL: ticket.URL, LANURL: ticket.LANURL}, "")
	if err != nil {
		return "", &downloadNetworkError{"连接中断，恢复后将重新下载"}
	}
	timer.Reset(idle)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return "", &downloadNetworkError{"下载服务暂不可用，恢复后将重新下载"}
		}
		return "", fmt.Errorf("文件下载失败，请重新下载（%d）", response.StatusCode)
	}
	if response.ContentLength >= 0 && response.ContentLength != ticket.FileSize {
		return "", fmt.Errorf("文件大小与发送记录不一致")
	}
	hash := md5.New()
	buffer := make([]byte, 128*1024)
	var received int64
	reader := io.LimitReader(response.Body, ticket.FileSize+1)
	for {
		if !current() {
			return "", fmt.Errorf("账号已切换，下载已停止")
		}
		n, readErr := reader.Read(buffer)
		if n > 0 {
			timer.Reset(idle)
			if _, err = temporary.Write(buffer[:n]); err != nil {
				return "", fmt.Errorf("保存接收文件失败：%w", err)
			}
			hash.Write(buffer[:n])
			received += int64(n)
			if progress != nil {
				progress(received, ticket.FileSize)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", &downloadNetworkError{"连接中断，恢复后将重新下载"}
		}
	}
	if received != ticket.FileSize || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), ticket.ContentMD5) {
		return "", fmt.Errorf("文件校验失败，请重新下载")
	}
	if err = temporary.Sync(); err != nil {
		return "", fmt.Errorf("文件保存未完成：%w", err)
	}
	if err = temporary.Close(); err != nil {
		return "", fmt.Errorf("关闭接收文件失败：%w", err)
	}
	if !current() {
		return "", fmt.Errorf("账号已切换，下载已停止")
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for index := 0; index < 10000; index++ {
		target := filepath.Join(directory, name)
		if index > 0 {
			target = filepath.Join(directory, fmt.Sprintf("%s (%d)%s", base, index, ext))
		}
		if err = publishDownload(temporary.Name(), target); err == nil {
			return target, nil
		}
		if !os.IsExist(err) {
			if _, existsErr := os.Lstat(target); existsErr == nil {
				continue
			}
			return "", fmt.Errorf("保存文件失败，请检查接收目录：%w", err)
		}
	}
	return "", fmt.Errorf("接收目录存在过多同名文件，请更换保存目录")
}

func safeName(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, "/\\") {
		return "", fmt.Errorf("发送文件名无效")
	}
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, value)
	value = strings.TrimRight(value, ". ")
	stem := strings.ToUpper(strings.SplitN(value, ".", 2)[0])
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '1' && stem[3] <= '9' {
		value = "_" + value
	}
	if value == "" || len([]rune(value)) > 220 {
		return "", fmt.Errorf("文件名过长或无效")
	}
	return value, nil
}
