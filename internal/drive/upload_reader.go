package drive

import (
	"context"
	"io"
)

// 上传缓冲阶段也服从任务取消。
type uploadContextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *uploadContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

type uploadReadError struct{ err error }

func (r uploadReadError) Read([]byte) (int, error) { return 0, r.err }
