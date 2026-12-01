// 会议听记网关代理（/api/knowledge/meetings/* → 远端 /meetings）。
package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"easyshare/internal/knowledge"
)

// knowledgeMeetingByID 取路径中的会议 ID。
func knowledgeMeetingByID(request *http.Request) string {
	return request.PathValue("id")
}

// knowledgeMeetingCreate 代理会议音频上传（multipart 流式透传，不落内存）。
// 远端只落盘即返回 202，转写在远端异步执行，前端轮询详情。
func (server *Server) knowledgeMeetingCreate(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	contentType := request.Header.Get("Content-Type")
	if !strings.HasPrefix(contentType, "multipart/form-data") {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "expected multipart/form-data"})
		return
	}
	clearDeadlines(writer, true, true)
	ctx, cancel := context.WithTimeout(request.Context(), knowledgeUploadTimeout)
	defer cancel()

	meeting, err := knowledge.NewClient(session.ServerURL).UploadMeeting(ctx, session.Token, contentType, request.Body)
	if err != nil {
		writeKnowledgeError(writer, "meeting upload", err)
		return
	}
	server.writeKnowledgeJSON(writer, session, http.StatusAccepted, meeting)
}

// knowledgeMeetings 代理会议列表（不含分段全文）。
func (server *Server) knowledgeMeetings(writer http.ResponseWriter, request *http.Request) {
	limit := 50
	if raw := request.URL.Query().Get("limit"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 && value <= 200 {
			limit = value
		}
	}
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meetings",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			meetings, err := client.Meetings(ctx, session.Token, limit)
			return map[string]any{"meetings": meetings}, err
		})
}

// knowledgeMeeting 代理单条完整记录（分段 + 总结），前端受理后轮询此接口。
func (server *Server) knowledgeMeeting(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.Meeting(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingDelete 代理删除会议记录与音频。
func (server *Server) knowledgeMeetingDelete(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting delete",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			err := client.DeleteMeeting(ctx, session.Token, knowledgeMeetingByID(request))
			return map[string]bool{"deleted": true}, err
		})
}

// knowledgeMeetingRename 代理发言人改名。
func (server *Server) knowledgeMeetingRename(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input struct {
		Speaker string `json:"speaker"`
		Name    string `json:"name"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.Speaker == "" || input.Name == "" {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "speaker and name required"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting rename",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.RenameMeetingSpeaker(ctx, session.Token, knowledgeMeetingByID(request), input.Speaker, input.Name)
		})
}

// knowledgeMeetingArchive 代理归档入库（含 embedding，放宽到 120s）。
func (server *Server) knowledgeMeetingArchive(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeQueryTimeout, http.StatusOK, false, false, "meeting archive",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.ArchiveMeeting(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingAudio 代理音频回放（流式透传，解除读写期限）。
func (server *Server) knowledgeMeetingAudio(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	clearDeadlines(writer, true, true)
	guarded := &knowledgeResponseWriter{ResponseWriter: writer, service: server.knowledge, session: session}
	if err := knowledge.NewClient(session.ServerURL).StreamMeetingAudio(request.Context(), session.Token, knowledgeMeetingByID(request), guarded); err != nil {
		server.finishKnowledgeStream(guarded, "meeting audio", err)
	}
}

// knowledgeMeetingMindmap 代理思维导图重新生成（LLM 链路，慢）。
func (server *Server) knowledgeMeetingMindmap(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeQueryTimeout, http.StatusOK, true, true, "meeting mindmap",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.RegenerateMeetingMindmap(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingSummaryRegen 代理按模板重新生成总结（harness/LLM 慢链路）。
func (server *Server) knowledgeMeetingSummaryRegen(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var summaryBody struct {
		TemplateID string `json:"template_id"`
	}
	_ = json.NewDecoder(request.Body).Decode(&summaryBody)
	server.proxyKnowledgeWithSession(writer, request, session, knowledgeQueryTimeout, http.StatusOK, true, true, "meeting summary regen",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.RegenerateMeetingSummary(ctx, session.Token, knowledgeMeetingByID(request), summaryBody.TemplateID)
		})
}

// knowledgeMeetingAsk 代理听记 AI 问答（纪要+转写全文进上下文，LLM 慢链路）。
func (server *Server) knowledgeMeetingAsk(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var askBody struct {
		Question string                      `json:"question"`
		History  []knowledge.MeetingChatTurn `json:"history"`
	}
	if err := json.NewDecoder(request.Body).Decode(&askBody); err != nil {
		writeKnowledgeError(writer, "meeting ask decode", err)
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, knowledgeQueryTimeout, http.StatusOK, true, true, "meeting ask",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.MeetingAsk(ctx, session.Token, knowledgeMeetingByID(request), askBody.Question, askBody.History)
		})
}

// knowledgeMeetingKeywordsRegen 代理关键词区块补跑（LLM 慢链路）。
func (server *Server) knowledgeMeetingKeywordsRegen(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeQueryTimeout, http.StatusOK, true, true, "meeting keywords regen",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.RegenerateMeetingKeywords(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// --- 待办（一等实体的增删改，对标钉钉 MinutesTodoI；快链路，沿用全局 30s 期限） ---

// knowledgeMeetingTodoAdd 手工新增待办。
func (server *Server) knowledgeMeetingTodoAdd(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input knowledge.MeetingTodoInput
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
		writeKnowledgeError(writer, "meeting todo add decode", err)
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting todo add",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.AddMeetingTodo(ctx, session.Token, knowledgeMeetingByID(request), input)
		})
}

// knowledgeMeetingTodoUpdate 编辑待办内容/负责人/期限或勾选完成。
func (server *Server) knowledgeMeetingTodoUpdate(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input knowledge.MeetingTodoInput
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
		writeKnowledgeError(writer, "meeting todo update decode", err)
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting todo update",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.UpdateMeetingTodo(ctx, session.Token, knowledgeMeetingByID(request), request.PathValue("todoId"), input)
		})
}

// knowledgeMeetingTodoDelete 删除一条待办。
func (server *Server) knowledgeMeetingTodoDelete(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting todo delete",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.DeleteMeetingTodo(ctx, session.Token, knowledgeMeetingByID(request), request.PathValue("todoId"))
		})
}

// --- 实时上屏（推流边说边出字；预览性质，终态仍由整段离线重跑给出） ---

// knowledgeMeetingStreamWarm 触发知识服务后台预热流式模型（听记页一打开就调）。
func (server *Server) knowledgeMeetingStreamWarm(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusAccepted, false, false, "meeting stream warm",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			err := client.WarmMeetingStream(ctx, session.Token)
			return map[string]bool{"warming": true}, err
		})
}

// knowledgeMeetingStreamOpen 开实时会话，先落一条 recording 记录。
func (server *Server) knowledgeMeetingStreamOpen(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input struct {
		Title      string `json:"title"`
		TemplateID string `json:"templateId"`
	}
	_ = json.NewDecoder(request.Body).Decode(&input)
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusCreated, false, false, "meeting stream open",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.OpenMeetingStream(ctx, session.Token, input.Title, input.TemplateID)
		})
}

// knowledgeMeetingStreamChunk 转发一片 PCM 给知识服务，回当前上屏字幕。
// 首片可能触发流式模型冷加载（GB 级权重），因此解除 30s 写超时、上下文给到 120s。
func (server *Server) knowledgeMeetingStreamChunk(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	body, err := io.ReadAll(io.LimitReader(request.Body, streamChunkMaxBytes+1))
	if err != nil || len(body) == 0 {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "推流片段为空或读取失败"})
		return
	}
	if len(body) > streamChunkMaxBytes {
		writeJSON(writer, http.StatusRequestEntityTooLarge, ErrorResponse{Code: "stream_chunk_too_large", Message: "推流片段过大"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, knowledgeQueryTimeout, http.StatusOK, false, true, "meeting stream chunk",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.MeetingStreamChunk(ctx, session.Token, knowledgeMeetingByID(request), body)
		})
}

// knowledgeMeetingStreamStop 结束推流会话，回完整实时字幕行。
func (server *Server) knowledgeMeetingStreamStop(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeQueryTimeout, http.StatusOK, false, true, "meeting stream stop",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.MeetingStreamStop(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingLivePoints 会中要点（LLM 慢链路，随录随长）。
func (server *Server) knowledgeMeetingLivePoints(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeQueryTimeout, http.StatusOK, false, true, "meeting live points",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			points, err := client.MeetingLivePoints(ctx, session.Token, knowledgeMeetingByID(request))
			return map[string]any{"points": points}, err
		})
}

// knowledgeMeetingLiveCheck 会中快检（只看最近几行，LLM 快链路；上游不可用时降级返回）。
func (server *Server) knowledgeMeetingLiveCheck(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, knowledgeLiveCheckTimeout, http.StatusOK, false, true, "meeting live check",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.MeetingLiveCheck(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingLiveSession 取录制会话当前状态（前端轮询兜底：推流断了字也不停在半路）。
func (server *Server) knowledgeMeetingLiveSession(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting live session",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.MeetingLiveSession(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// knowledgeMeetingSpeakerMerge 合并两位发言人（快链路）。
func (server *Server) knowledgeMeetingSpeakerMerge(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input struct {
		FromSpeaker string `json:"from_speaker"`
		IntoSpeaker string `json:"into_speaker"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.FromSpeaker == "" || input.IntoSpeaker == "" {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "from_speaker and into_speaker required"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting speaker merge",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.MergeMeetingSpeakers(ctx, session.Token, knowledgeMeetingByID(request), input.FromSpeaker, input.IntoSpeaker)
		})
}

// knowledgeMeetingSegmentUpdate 改一句转写正文（快链路）。
func (server *Server) knowledgeMeetingSegmentUpdate(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	index, convErr := strconv.Atoi(request.PathValue("index"))
	if convErr != nil {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "invalid segment index"})
		return
	}
	var input struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "invalid body"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting segment update",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.UpdateMeetingSegment(ctx, session.Token, knowledgeMeetingByID(request), index, input.Text)
		})
}

// --- 个性化热词与重新转写（对标钉钉 hotwords / retranscribe） ---

// knowledgeMeetingHotwords 读当前用户热词表。
func (server *Server) knowledgeMeetingHotwords(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting hotwords list",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.MeetingHotwords(ctx, session.Token)
		})
}

// knowledgeMeetingHotwordsAdd 批量新增热词（校验在知识服务，错误文案直达）。
func (server *Server) knowledgeMeetingHotwordsAdd(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	var input struct {
		Words []string `json:"words"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
		writeKnowledgeError(writer, "meeting hotwords add decode", err)
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting hotwords add",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.AddMeetingHotwords(ctx, session.Token, input.Words)
		})
}

// knowledgeMeetingHotwordDelete 删除一条热词。
func (server *Server) knowledgeMeetingHotwordDelete(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	word := request.PathValue("word")
	if word == "" {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "缺少热词"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting hotword delete",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			return client.DeleteMeetingHotword(ctx, session.Token, word)
		})
}

// knowledgeMeetingRetranscribe 重新转写整场（异步受理，前端轮询详情）。
func (server *Server) knowledgeMeetingRetranscribe(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusAccepted, false, false, "meeting retranscribe",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			return client.RetranscribeMeeting(ctx, session.Token, knowledgeMeetingByID(request))
		})
}

// --- 声纹（生物特征数据：可查可删） ---

// knowledgeMeetingVoiceprints 列出当前用户已登记声纹（仅元数据）。
func (server *Server) knowledgeMeetingVoiceprints(writer http.ResponseWriter, request *http.Request) {
	server.proxyKnowledge(writer, request, 15*time.Second, http.StatusOK, false, false, "meeting voiceprints list",
		func(ctx context.Context, client *knowledge.Client, session knowledge.Session) (any, error) {
			items, err := client.MeetingVoiceprints(ctx, session.Token)
			return map[string]any{"voiceprints": items}, err
		})
}

// knowledgeMeetingVoiceprintDelete 删除一条声纹。
func (server *Server) knowledgeMeetingVoiceprintDelete(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	name := request.PathValue("name")
	if name == "" {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "缺少声纹名称"})
		return
	}
	server.proxyKnowledgeWithSession(writer, request, session, 15*time.Second, http.StatusOK, false, false, "meeting voiceprint delete",
		func(ctx context.Context, client *knowledge.Client) (any, error) {
			items, err := client.DeleteMeetingVoiceprint(ctx, session.Token, name)
			return map[string]any{"voiceprints": items}, err
		})
}

// knowledgeMeetingExport 代理备忘录导出文件（markdown|docx，流式透传）。
func (server *Server) knowledgeMeetingExport(writer http.ResponseWriter, request *http.Request) {
	session, ok := server.requireKnowledgeSession(writer)
	if !ok {
		return
	}
	format := request.PathValue("format")
	if format != "markdown" && format != "docx" {
		writeJSON(writer, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "unsupported export format"})
		return
	}
	clearDeadlines(writer, true, true)
	guarded := &knowledgeResponseWriter{ResponseWriter: writer, service: server.knowledge, session: session}
	if err := knowledge.NewClient(session.ServerURL).StreamMeetingExport(request.Context(), session.Token, knowledgeMeetingByID(request), format, guarded); err != nil {
		server.finishKnowledgeStream(guarded, "meeting export", err)
	}
}
