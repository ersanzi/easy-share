package transfer

import (
	"context"
	"easyshare/internal/task"
	"net"
	"time"
)

const handshakeTimeout = 70 * time.Second
const stallTimeout = 60 * time.Second

// 每次流读写刷新期限，取消上下文立即关闭已建立连接。
type boundedConn struct {
	net.Conn
	timeout time.Duration
}

func (c boundedConn) idle() time.Duration {
	if c.timeout > 0 {
		return c.timeout
	}
	return stallTimeout
}

func (c boundedConn) Read(p []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(c.idle()))
	return c.Conn.Read(p)
}
func (c boundedConn) Write(p []byte) (int, error) {
	_ = c.SetWriteDeadline(time.Now().Add(c.idle()))
	return c.Conn.Write(p)
}
func bindConnection(ctx context.Context, conn net.Conn) func() {
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	return func() { stop() }
}

type cleanupConn struct {
	net.Conn
	stop func()
}

func (c cleanupConn) Close() error { c.stop(); return c.Conn.Close() }

type lanExecutionConn struct {
	net.Conn
	store *task.Store
	id    string
}

func (c lanExecutionConn) Close() error {
	err := c.Conn.Close()
	c.store.EndLANExecution(c.id)
	return err
}
