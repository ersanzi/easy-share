// Package ruoyi 封装 EasyShare 各 Go 客户端访问 RuoYi-Vue-Plus 控制面的统一协议层。
//
// 所有访问控制面的客户端（account、drive、plugin、update）共用本包的客户端标识、
// 鉴权头设置与统一响应信封解码，避免在多个包里平行维护同一协议细节。
package ruoyi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

// PCClientID 是 RuoYi 内置 PC 客户端标识（sys_client 表，grant_type 含 password）。
const PCClientID = "e5cd7e4891bf95d1d19206ce24a7b32e"

// Envelope 是 RuoYi 控制面统一响应包装 {code, msg, data}。
type Envelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

// SetAuthHeaders 为发往 RuoYi 控制面的请求写入 Sa-Token Bearer 令牌与 clientid 头。
func SetAuthHeaders(req *http.Request, token string) {
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("clientid", PCClientID)
}

// DecodeEnvelope 限量读取响应体并解码为 RuoYi 统一信封。
// maxBytes <= 0 时默认限制为 1 MiB。
func DecodeEnvelope(body io.Reader, maxBytes int64) (Envelope, error) {
	if maxBytes <= 0 {
		maxBytes = 1 << 20
	}
	raw, err := io.ReadAll(io.LimitReader(body, maxBytes))
	if err != nil {
		return Envelope{}, fmt.Errorf("read ruoyi response: %w", err)
	}
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return Envelope{}, fmt.Errorf("decode ruoyi envelope: %w", err)
	}
	return env, nil
}

// HasData 判断信封中的 data 字段是否非空且非 JSON null。
func (e Envelope) HasData() bool {
	trimmed := bytes.TrimSpace(e.Data)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

// UnmarshalData 在 out 非 nil 且存在有效 data 时反序列化到 out。
func (e Envelope) UnmarshalData(out any) error {
	if out == nil || !e.HasData() {
		return nil
	}
	return json.Unmarshal(e.Data, out)
}
