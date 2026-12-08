//go:build windows || darwin

package desktopapp

import "easyshare/internal/knowledge"

// KnowledgeRetryJob 重试知识入库任务；换号后不交付上一账号的任务结果。
func (a *App) KnowledgeRetryJob(jobID string, expectedRetryCount int) (knowledge.ProcessingJob, error) {
	client, session, err := a.taskClient()
	if err != nil {
		return knowledge.ProcessingJob{}, err
	}
	result, err := client.KnowledgeRetryJob(a.ctx, jobID, expectedRetryCount)
	if !a.taskSessionCurrent(session) {
		return knowledge.ProcessingJob{}, staleProfileError()
	}
	return result, err
}
