package knowledge

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ValidateRetryRequest 限制任务标识为单一路径段，并要求明确的重试前置次数。
func ValidateRetryRequest(jobID string, expectedRetryCount int) error {
	if strings.TrimSpace(jobID) == "" || jobID != strings.TrimSpace(jobID) || jobID == "." || jobID == ".." || strings.ContainsAny(jobID, "/\\\r\n") || len(jobID) > 256 || expectedRetryCount < 0 {
		return fmt.Errorf("任务标识或重试次数无效，请刷新知识清单后重试")
	}
	return nil
}

// RetryJob 只请求服务端重试原任务，不接受客户端声明归属或来源。
func (client *Client) RetryJob(ctx context.Context, token, jobID string, expectedRetryCount int) (ProcessingJob, error) {
	var result ProcessingJob
	if err := ValidateRetryRequest(jobID, expectedRetryCount); err != nil {
		return result, err
	}
	path := "/jobs/" + url.PathEscape(jobID) + "/retry"
	err := client.call(ctx, http.MethodPost, path, token, map[string]int{"expected_retry_count": expectedRetryCount}, &result)
	return result, err
}
