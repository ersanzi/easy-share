package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"sync"
	"time"
)

// Route 只记录实际字节链路，不携带签名、对象键或账号令牌。
type Route struct {
	Method   string
	Route    string
	Fallback bool
	Status   int
}

// Ticket 只包含服务端签发的短期地址，两条地址必须对应同一对象或分片。
type Ticket struct {
	URL    string
	LANURL string
}

// Client 共用字节链路，文件权限、账号和发布确认仍由调用方及控制面处理。
type Client struct {
	Scope   string
	HTTP    *http.Client
	Observe func(Route)
}

// DefaultUploadStall 只判定无进展的上传，不按大文件总耗时取消。
const DefaultUploadStall = 30 * time.Second

type progressReader struct {
	reader io.Reader
	timer  *time.Timer
	stall  time.Duration
}

// WatchReader 返回读取器与停止函数，上传和旧调用入口使用同一停滞判据。
func WatchReader(reader io.Reader, stall time.Duration, onStall func()) (io.Reader, func()) {
	watched := &progressReader{reader: reader, stall: stall, timer: time.AfterFunc(stall, onStall)}
	return watched, func() { watched.timer.Stop() }
}

func (r *progressReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.timer.Reset(r.stall)
	}
	return n, err
}

type transferTarget struct {
	url string
	lan bool
}

// 内网正文断流也要暂避故障路由；主动暂停或账号切换不算链路故障。
type lanDownloadBody struct {
	io.ReadCloser
	ctx      context.Context
	fail     func()
	expected int64
	read     int64
	once     sync.Once
}

func (b *lanDownloadBody) Read(buffer []byte) (int, error) {
	n, err := b.ReadCloser.Read(buffer)
	b.read += int64(n)
	broken := err != nil && err != io.EOF || err == io.EOF && b.expected >= 0 && b.read < b.expected
	if broken {
		b.readFailed()
	}
	return n, err
}

func (b *lanDownloadBody) readFailed() {
	if b.ctx.Err() == nil || errors.Is(context.Cause(b.ctx), io.ErrNoProgress) {
		b.once.Do(b.fail)
	}
}

// ReportReadFailure 由知道对象总长的调用方补报提前 EOF，兼容没有 Content-Length 的正文。
func ReportReadFailure(body io.ReadCloser) {
	if lan, ok := body.(*lanDownloadBody); ok {
		lan.readFailed()
	}
}

// 停止旧请求的读取后才能重建同一正文；避免早到的错误回执与 Seek 重放并发。
type transferRequestBody struct {
	sync.Mutex
	reader io.Reader
	closed bool
}

func (b *transferRequestBody) Read(buffer []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	if b.closed {
		return 0, io.ErrClosedPipe
	}
	return b.reader.Read(buffer)
}

func (b *transferRequestBody) Close() error {
	b.Lock()
	defer b.Unlock()
	b.closed = true
	return nil
}

// 路由失败只暂存地址可达性；不缓存签名 URL，也不跨请求复用文件授权。
var transferCooldown = struct {
	sync.Mutex
	until map[string]time.Time
}{until: make(map[string]time.Time)}

var defaultTransferTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	t.ResponseHeaderTimeout = 30 * time.Second
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		// 私有 IP 或企业内网 DNS 不经环境代理，避免从公网代理回流。
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", r.URL.Hostname())
		private := err == nil && len(ips) != 0
		for _, ip := range ips {
			if !ip.Unmap().IsPrivate() && !ip.IsLoopback() {
				private = false
			}
		}
		if private {
			return nil, nil
		}
		return http.ProxyFromEnvironment(r)
	}
	return t
}()

var lanTransferTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableCompression = true
	t.Proxy = nil
	t.TLSHandshakeTimeout = 3 * time.Second
	t.ResponseHeaderTimeout = 5 * time.Second
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		// DNS 与全部候选拨号共用短预算，内网不可达时及时回退；正文不设短总时限。
		ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		var private []netip.Addr
		for _, ip := range ips {
			ip = ip.Unmap()
			if !ip.IsPrivate() || ip.IsLoopback() {
				continue
			}
			private = append(private, ip)
		}
		deadline, _ := ctx.Deadline()
		for index, ip := range private {
			// 多地址共享余下预算，坏掉的首个地址不能吞掉其余内网地址的机会。
			dialCtx, cancelDial := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(private)-index))
			conn, err := (&net.Dialer{}).DialContext(dialCtx, network, net.JoinHostPort(ip.String(), port))
			cancelDial()
			if err == nil {
				return conn, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = fmt.Errorf("内网入口未解析为非回环私有地址")
		}
		return nil, lastErr
	}
	return t
}()

// PUT 正文发完后保留原有确认余量，不能把慢磁盘确认误判为短连接失败。
var lanUploadTransport = func() *http.Transport {
	t := lanTransferTransport.Clone()
	t.ResponseHeaderTimeout = DefaultUploadStall
	return t
}()

// 同一对象/分片才允许切换；原始路径与非认证查询字段不能被另一条路由改写。
func sameTransferObject(primary, lan string) bool {
	a, aErr := url.Parse(primary)
	b, bErr := url.Parse(lan)
	if aErr != nil || bErr != nil || a.User != nil || b.User != nil || a.Host == "" || b.Host == "" ||
		(a.Scheme != "https" && a.Scheme != "http") || (b.Scheme != "https" && b.Scheme != "http") ||
		a.Fragment != "" || b.Fragment != "" || a.EscapedPath() != b.EscapedPath() {
		return false
	}
	// 自动传输不能把 HTTPS 能力降成明文，避免私有地址重叠时泄露上传正文。
	if a.Scheme == "https" && b.Scheme != "https" {
		return false
	}
	if ip, err := netip.ParseAddr(b.Hostname()); err == nil && (!ip.Unmap().IsPrivate() || ip.IsLoopback()) {
		return false
	}
	aQuery, aErr := url.ParseQuery(a.RawQuery)
	bQuery, bErr := url.ParseQuery(b.RawQuery)
	if aErr != nil || bErr != nil {
		return false
	}
	// 每个签名都有自己的时间与摘要，其他字段（含 uploadId/partNumber）必须一致。
	for _, key := range []string{"X-Amz-Signature", "X-Amz-Date"} {
		aQuery.Del(key)
		bQuery.Del(key)
	}
	return reflect.DeepEqual(aQuery, bQuery)
}

func (c *Client) routeKey(data Ticket) string {
	primary, _ := url.Parse(data.URL)
	lan, _ := url.Parse(data.LANURL)
	if primary == nil || lan == nil {
		return ""
	}
	return c.Scope + "|" + primary.Scheme + "://" + primary.Host + "|" + lan.Scheme + "://" + lan.Host
}

func (c *Client) transferTargets(data Ticket) []transferTarget {
	if data.LANURL == "" || data.LANURL == data.URL || !sameTransferObject(data.URL, data.LANURL) {
		return []transferTarget{{url: data.URL}}
	}
	key := c.routeKey(data)
	transferCooldown.Lock()
	until := transferCooldown.until[key]
	if !until.IsZero() && !time.Now().Before(until) {
		delete(transferCooldown.until, key)
	}
	transferCooldown.Unlock()
	if time.Now().Before(until) {
		return []transferTarget{{url: data.URL}}
	}
	return []transferTarget{{url: data.LANURL, lan: true}, {url: data.URL}}
}

func (c *Client) deferLAN(data Ticket) {
	transferCooldown.Lock()
	defer transferCooldown.Unlock()
	if len(transferCooldown.until) >= 128 {
		for key, until := range transferCooldown.until {
			if !time.Now().Before(until) {
				delete(transferCooldown.until, key)
			}
		}
		if len(transferCooldown.until) >= 128 {
			clear(transferCooldown.until)
		}
	}
	transferCooldown.until[c.routeKey(data)] = time.Now().Add(30 * time.Second)
}

func (c *Client) doTransfer(req *http.Request, target transferTarget, fallback bool) (*http.Response, error) {
	client := http.Client{}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	if client.Transport == nil {
		client.Transport = defaultTransferTransport
		if target.lan {
			client.Transport = lanTransferTransport
			if req.Method == http.MethodPut {
				client.Transport = lanUploadTransport
			}
		}
	}
	// 签名能力和 PUT 正文不能被重定向交给另一个主机。
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if c.Observe != nil {
		route := "default"
		if target.lan {
			route = "lan"
		}
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		c.Observe(Route{Method: req.Method, Route: route, Fallback: fallback, Status: status})
	}
	if err != nil {
		// net/http 的 url.Error 含完整签名查询串，错误透出前必须拆掉 URL。
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("对象存储连接失败：%w", err)
	}
	return resp, nil
}

// Open 直接取正文；内网失败只回退同一签名对象，不重新调用授权或创建任务。
func (c *Client) Open(ctx context.Context, data Ticket, byteRange string) (*http.Response, error) {
	return c.OpenConditional(ctx, data, byteRange, "")
}

// OpenConditional 在所有同对象路由上保留 Range 与正文验证器，回退不能解除续传条件。
func (c *Client) OpenConditional(ctx context.Context, data Ticket, byteRange, etag string) (*http.Response, error) {
	for index, target := range c.transferTargets(data) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.url, nil)
		if err != nil {
			return nil, fmt.Errorf("下载地址无效")
		}
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		if etag != "" {
			req.Header.Set("If-Match", etag)
		}
		resp, err := c.doTransfer(req, target, index > 0)
		if !target.lan {
			return resp, err
		}
		if err == nil && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent) {
			resp.Body = &lanDownloadBody{ReadCloser: resp.Body, ctx: ctx, expected: resp.ContentLength, fail: func() { c.deferLAN(data) }}
			return resp, nil
		}
		if resp != nil {
			resp.Body.Close()
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// 文件不存在或签名过期不能把整台内网服务器标为不可达。
		if err != nil || resp.StatusCode >= 500 || resp.StatusCode >= 300 && resp.StatusCode < 400 {
			c.deferLAN(data)
		}
	}
	return nil, fmt.Errorf("下载链路不可用")
}

// Put 每条链路重建正文，停止旧请求读取后才重放；分片必须取得有效 ETag。
func (c *Client) Put(ctx context.Context, data Ticket, size int64, bodyFn func() io.Reader, retries int, requireETag bool) (string, error) {
	var lastErr error
	for attempt := 0; attempt < retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			}
		}
		for index, target := range c.transferTargets(data) {
			attemptCtx, cancel := context.WithCancel(ctx)
			guard, stop := WatchReader(bodyFn(), DefaultUploadStall, cancel)
			req, err := http.NewRequestWithContext(attemptCtx, http.MethodPut, target.url, guard)
			if err != nil {
				stop()
				cancel()
				return "", fmt.Errorf("上传地址无效")
			}
			req.ContentLength = size
			req.Body = &transferRequestBody{reader: guard}
			if size == 0 {
				req.Body = http.NoBody
			}
			resp, err := c.doTransfer(req, target, index > 0)
			if resp != nil {
				// PUT 只读状态和 ETag，不等待不可信的无限回执正文。
				resp.Body.Close()
			}
			cancel()
			req.Body.Close()
			stop()
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			if err == nil && resp.StatusCode/100 == 2 {
				etag := resp.Header.Get("ETag")
				if !requireETag || etag != "" {
					return etag, nil
				}
				err = fmt.Errorf("对象存储未返回分片 ETag")
			}
			if err == nil {
				err = fmt.Errorf("对象存储返回 HTTP %d", resp.StatusCode)
			}
			lastErr = err
			// 留到此处的 2xx 表示缺失分片回执；403/404 不影响其他文件的内网选择。
			if target.lan && (resp == nil || resp.StatusCode/100 == 2 || resp.StatusCode >= 500 || resp.StatusCode >= 300 && resp.StatusCode < 400) {
				c.deferLAN(data)
			}
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("上传未成功")
	}
	return "", lastErr
}
