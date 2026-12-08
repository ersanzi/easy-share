package desktop

import (
	"easyshare/internal/api"
	"encoding/json"
	"fmt"
	"net/http"
)

// HTTPError 保留 Core 的稳定错误码，调用方不再按错误文案猜测是否应重新认证。
type HTTPError struct {
	Status  int
	Code    string
	Message string
}

func (err *HTTPError) Error() string {
	if err.Message != "" {
		return err.Message
	}
	return fmt.Sprintf("Core 返回状态 %d", err.Status)
}
func responseError(response *http.Response) error {
	var detail api.ErrorResponse
	_ = json.NewDecoder(response.Body).Decode(&detail)
	return &HTTPError{Status: response.StatusCode, Code: detail.Code, Message: detail.Message}
}
