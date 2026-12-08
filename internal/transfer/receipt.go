package transfer

import (
	"context"
	"net"
	"time"
)

func receiptError(success bool) string {
	if success {
		return ""
	}
	return "接收文件未成功提交"
}

// 落盘心跳与最终回执只有一个写协程，结束时等待退出，不留下竞争写帧。
func startReceiptPump(ctx context.Context, cancel context.CancelFunc, c net.Conn, interval time.Duration) func(bool) {
	if interval <= 0 {
		interval = 5 * time.Second
	}
	final := make(chan bool)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case success := <-final:
				if writeMessage(c, response{Allowed: success, Error: receiptError(success)}) != nil {
					cancel()
				}
				return
			case <-ticker.C:
				if writeMessage(c, response{Processing: true}) != nil {
					cancel()
					return
				}
			}
		}
	}()
	return func(success bool) {
		select {
		case final <- success:
		case <-done:
		}
		<-done
	}
}
