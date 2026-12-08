package httprange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
)

type rangeTransport func(*http.Request) (*http.Response, error)

func (f rangeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type observedRangeBody struct {
	remaining int64
	read      int64
	closed    bool
}

func (r *observedRangeBody) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.remaining {
		n = int(r.remaining)
	}
	for i := range p[:n] {
		p[i] = byte((r.read + int64(i)) % 251)
	}
	r.read += int64(n)
	r.remaining -= int64(n)
	return n, nil
}

func (r *observedRangeBody) Close() error { r.closed = true; return nil }

func contractFetcher(response *http.Response) *Fetcher {
	f := NewFetcher(func(context.Context) (string, error) { return "https://range.invalid/object", nil })
	f.http = &http.Client{Transport: rangeTransport(func(*http.Request) (*http.Response, error) { return response, nil })}
	return f
}

func TestRangeRejectsInvalidCoordinatesBeforePresign(t *testing.T) {
	for _, tc := range []struct{ offset, length int64 }{{-1, 1}, {0, 0}, {0, -1}, {math.MaxInt64, 2}, {1, math.MaxInt64}} {
		t.Run(fmt.Sprintf("offset=%d/length=%d", tc.offset, tc.length), func(t *testing.T) {
			called := false
			f := NewFetcher(func(context.Context) (string, error) { called = true; return "", errors.New("不应签发") })
			if _, err := f.Fetch(context.Background(), tc.offset, tc.length); err == nil || called {
				t.Fatalf("无效区间应在网络前拒绝：err=%v called=%v", err, called)
			}
		})
	}
}

func TestRangeFallbackStreamsOnlyRequestedPrefix(t *testing.T) {
	body := &observedRangeBody{remaining: 8 << 20}
	f := contractFetcher(&http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: body, ContentLength: 8 << 20})
	rc, err := f.Fetch(context.Background(), 37, 9)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if body.read != 37 || body.closed {
		t.Fatalf("返回流前只应跳过偏移，不应下载整份或提前关闭：read=%d closed=%v", body.read, body.closed)
	}
	got, err := io.ReadAll(rc)
	if err != nil || len(got) != 9 || body.read != 46 {
		t.Fatalf("只应消费请求区间：bytes=%d consumed=%d err=%v", len(got), body.read, err)
	}
	for i, v := range got {
		if v != byte((37+i)%251) {
			t.Fatalf("返回内容偏移错误：%v", got)
		}
	}
	if err = rc.Close(); err != nil || !body.closed {
		t.Fatalf("关闭返回流必须关闭HTTP正文：%v", err)
	}
}

func TestRangeRejectsWrongPartialResponse(t *testing.T) {
	for _, header := range []string{"", "bytes 0-3/20", "bytes 5-10/20", "bytes 5-8/8", "items 5-8/20", "bytes 8-5/20", "bytes -5-8/20", "bytes 5-8/garbage"} {
		t.Run(header, func(t *testing.T) {
			body := &observedRangeBody{remaining: 4}
			f := contractFetcher(&http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {header}}, Body: body, ContentLength: 4})
			if rc, err := f.Fetch(context.Background(), 5, 4); err == nil {
				rc.Close()
				t.Fatal("错误的Content-Range不能成为成功读取")
			}
			if !body.closed || body.read != 0 {
				t.Fatalf("错误响应应关闭且不得读取正文：read=%d closed=%v", body.read, body.closed)
			}
		})
	}
}

func TestRangePartialClampsAtObjectEnd(t *testing.T) {
	f := contractFetcher(&http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 18-19/20"}}, Body: io.NopCloser(strings.NewReader("ij")), ContentLength: 2})
	rc, err := f.Fetch(context.Background(), 18, 10)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if string(got) != "ij" || err != nil {
		t.Fatalf("合法的EOF截断区间应返回余下两字节：%q %v", got, err)
	}
}

func TestRangePartialCannotReadPastDeclaredInterval(t *testing.T) {
	f := contractFetcher(&http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 5-8/20"}}, Body: io.NopCloser(strings.NewReader("5678extra")), ContentLength: -1})
	rc, err := f.Fetch(context.Background(), 5, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if string(got) != "5678" || err != nil {
		t.Fatalf("返回读取器不能越过请求区间：%q %v", got, err)
	}
}
