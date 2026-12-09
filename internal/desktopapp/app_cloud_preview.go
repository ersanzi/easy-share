//go:build windows || darwin

package desktopapp

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"easyshare/internal/account"
)

type cloudPreviewTicket struct {
	session     *account.Session
	space       string
	key         string
	contentType string
	expires     time.Time
}

// 页面只拿本机临时票据；签名 URL、存储入口和账号令牌都留在桌面进程。
func (a *App) cloudPreviewURL(session *account.Session, space, key, contentType string) (string, error) {
	if !a.taskSessionCurrent(session) {
		return "", staleProfileError()
	}
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", fmt.Errorf("创建预览票据失败：%w", err)
	}
	id := hex.EncodeToString(random[:])
	a.previewMu.Lock()
	defer a.previewMu.Unlock()
	if a.previewTickets == nil {
		a.previewTickets = make(map[string]cloudPreviewTicket)
	}
	for key, ticket := range a.previewTickets {
		if time.Now().After(ticket.expires) || ticket.session != session {
			delete(a.previewTickets, key)
		}
	}
	// 有界保留最近预览，避免用户遍历大量文件后积累整张目录快照。
	if len(a.previewTickets) >= 64 {
		var oldest string
		var expiry time.Time
		for key, ticket := range a.previewTickets {
			if oldest == "" || ticket.expires.Before(expiry) {
				oldest, expiry = key, ticket.expires
			}
		}
		delete(a.previewTickets, oldest)
	}
	a.previewTickets[id] = cloudPreviewTicket{session: session, space: space, key: key,
		contentType: contentType, expires: time.Now().Add(30 * time.Minute)}
	return "/drive-preview/" + id, nil
}

func (a *App) serveCloudPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	a.previewMu.Lock()
	ticket, found := a.previewTickets[r.PathValue("ticket")]
	a.previewMu.Unlock()
	if !found || time.Now().After(ticket.expires) || !a.taskSessionCurrent(ticket.session) {
		http.Error(w, "预览已过期，请重新打开", http.StatusGone)
		return
	}
	byteRange := r.Header.Get("Range")
	if byteRange != "" && (len(byteRange) > 128 || !strings.HasPrefix(byteRange, "bytes=") || strings.Contains(byteRange, ",")) {
		http.Error(w, "不支持此预览区间", http.StatusRequestedRangeNotSatisfiable)
		return
	}
	client, token, err := a.driveClient()
	if err != nil {
		http.Error(w, "请先登录", http.StatusUnauthorized)
		return
	}
	resp, err := client.OpenContent(r.Context(), token, ticket.space, ticket.key, byteRange)
	if err != nil {
		http.Error(w, "文件暂时无法预览，请重新打开", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if !a.taskSessionCurrent(ticket.session) {
		http.Error(w, "账号已变化，请重新打开", http.StatusGone)
		return
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
		http.Error(w, "文件暂时无法预览", http.StatusBadGateway)
		return
	}
	for _, header := range []string{"Content-Length", "Content-Range", "Content-Encoding", "Accept-Ranges", "ETag", "Last-Modified"} {
		if value := resp.Header.Get(header); value != "" {
			w.Header().Set(header, value)
		}
	}
	w.Header().Set("Content-Type", ticket.contentType)
	// SVG 可显示为图片，但直接打开同源票据时不得执行文件内脚本。
	if strings.HasPrefix(ticket.contentType, "image/svg+xml") {
		w.Header().Set("Content-Security-Policy", "sandbox")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": path.Base(ticket.key)}))
	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Content-Length", "0")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method == http.MethodHead || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		return
	}
	_, _ = io.Copy(w, &cloudPreviewReader{app: a, session: ticket.session, reader: resp.Body})
}

// 账号切换后不再把前一账号的新字节写给预览页面。
type cloudPreviewReader struct {
	app     *App
	session *account.Session
	reader  io.Reader
}

func (r *cloudPreviewReader) Read(buffer []byte) (int, error) {
	if !r.app.taskSessionCurrent(r.session) {
		return 0, fmt.Errorf("预览账号已变化")
	}
	n, err := r.reader.Read(buffer)
	if !r.app.taskSessionCurrent(r.session) {
		return 0, fmt.Errorf("预览账号已变化")
	}
	return n, err
}
