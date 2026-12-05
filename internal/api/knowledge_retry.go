package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"easyshare/internal/knowledge"
)

// knowledgeRetryJob 保留任务身份及幂等前置次数，实际权限由知识服务实时核验。
func (server *Server) knowledgeRetryJob(writer http.ResponseWriter, request *http.Request) {
	if server.knowledgeUnavailable(writer) {
		return
	}
	session, ok := server.knowledgeSession(writer)
	if !ok {
		return
	}
	// 桌面请求固定发起账号，防止旧页面的重试落在新 SSO 会话上。
	if token := request.Header.Get(taskAccountHeader); session.Mode == knowledge.ModeSSO && token != session.Token {
		writeJSON(writer, http.StatusConflict, ErrorResponse{Code: "knowledge_session_changed", Message: "知识账号状态已变化，请刷新后重试"})
		return
	}
	var input struct {
		ExpectedRetryCount *int `json:"expected_retry_count"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(writer, request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.ExpectedRetryCount == nil {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "请提供清单中的重试次数"})
		return
	}
	jobID := request.PathValue("jobID")
	if decoder.Decode(&struct{}{}) != io.EOF || knowledge.ValidateRetryRequest(jobID, *input.ExpectedRetryCount) != nil {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "任务标识或重试次数无效，请刷新知识清单后重试"})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 25*time.Second)
	defer cancel()
	job, err := knowledge.NewClient(session.ServerURL).RetryJob(ctx, session.Token, jobID, *input.ExpectedRetryCount)
	// 错误正文也可能包含旧账号信息，需在错误映射之前检查代际。
	if !server.knowledgeSessionCurrent(writer, session) {
		return
	}
	if err != nil {
		server.writeKnowledgeDocumentError(writer, "retry job", err, session)
		return
	}
	server.writeKnowledgeJSON(writer, session, http.StatusAccepted, job)
}
