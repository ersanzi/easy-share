package desktop

import (
	"context"
	"net/http"
	"net/url"

	"easyshare/internal/knowledge"
)

// KnowledgeRetryJob 传递页面读取的次数，零也是必需的幂等前置条件。
func (client *Client) KnowledgeRetryJob(ctx context.Context, jobID string, expectedRetryCount int) (knowledge.ProcessingJob, error) {
	var result knowledge.ProcessingJob
	if err := knowledge.ValidateRetryRequest(jobID, expectedRetryCount); err != nil {
		return result, err
	}
	path := "/api/knowledge/jobs/" + url.PathEscape(jobID) + "/retry"
	err := client.slowRequest(ctx, http.MethodPost, path, map[string]int{"expected_retry_count": expectedRetryCount}, &result)
	return result, err
}
