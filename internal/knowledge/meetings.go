// 会议听记客户端（/meetings）：与知识问答共用 Client 的鉴权与错误处理基础层。
package knowledge

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

// MeetingSegment 一条发言轮次；Speaker 为引擎输出的序号字符串（"0"/"1"/...），
// 展示名以 SpeakerNames 映射为准（用户改名后与序号解耦）。
type MeetingSegment struct {
	Start   float64 `json:"start"`
	End     float64 `json:"end"`
	Text    string  `json:"text"`
	Speaker string  `json:"speaker"`
}

// MeetingTodo 一条待办（一等实体，对标钉钉 MinutesTodoI：可增删改与勾选完成）。
// ID 由知识服务生成；Source 为 "ai"（随总结刷新）或 "manual"（用户手工，重生成保留）。
type MeetingTodo struct {
	ID        string `json:"id"`
	Task      string `json:"task"`
	OwnerHint string `json:"owner_hint"`
	DueHint   string `json:"due_hint"`
	Done      bool   `json:"done"`
	Source    string `json:"source"`
}

// MeetingSection 模板化总结的小节（title + 段落或列表）。
type MeetingSection struct {
	Title   string   `json:"title"`
	Text    string   `json:"text"`
	Bullets []string `json:"bullets"`
}

// MeetingChapter 智能切片章节（Start/End 为秒；对标钉钉结构化章节，点击可跳转播放）。
type MeetingChapter struct {
	Title string `json:"title"`
	Start int    `json:"start"`
	End   int    `json:"end"`
	Gist  string `json:"gist,omitempty"`
}

// MeetingSummary AI 总结（未生成/LLM 未配置时为 null）。
// 默认模板填 Minutes/KeyPoints；其他模板填 Sections；待办是独立实体，不在这里。
type MeetingSummary struct {
	Minutes   string           `json:"minutes,omitempty"`
	KeyPoints []string         `json:"key_points,omitempty"`
	Sections  []MeetingSection `json:"sections,omitempty"`
	Chapters  []MeetingChapter `json:"chapters,omitempty"`
}

// Meeting 会议听记记录。列表视图时 Segments 为空、SegmentCount 给出条数；
// 详情视图含全部分段。Owner/Error/DurationSeconds/Summary 可为 null。
// Blocks 是各 AI 区块的独立状态（pending/processing/ready/failed/skipped），
// 对标钉钉分任务状态：某块失败只补跑那块。
type Meeting struct {
	ID              string            `json:"id"`
	Title           string            `json:"title"`
	CreatedAt       string            `json:"created_at"`
	Owner           *string           `json:"owner"`
	Status          string            `json:"status"`
	Error           *string           `json:"error"`
	DurationSeconds *float64          `json:"duration_seconds"`
	SpeakerCount    int               `json:"speaker_count"`
	SpeakerNames    map[string]string `json:"speaker_names"`
	Segments        []MeetingSegment  `json:"segments"`
	EditedSegments  []int             `json:"edited_segments"`
	Summary         *MeetingSummary   `json:"summary"`
	Keywords        []string          `json:"keywords"`
	Todos           []MeetingTodo     `json:"todos"`
	Blocks          map[string]string `json:"blocks"`
	BlockErrors     map[string]string `json:"block_errors"`
	Mindmap         *string           `json:"mindmap"`
	TemplateID      *string           `json:"template_id"`
	SegmentCount    int               `json:"segment_count"`
}

// MeetingLiveLine 实时字幕单行（At 为该行起始秒数）。
type MeetingLiveLine struct {
	Text string  `json:"text"`
	At   float64 `json:"at"`
}

// MeetingLiveView 推流会话的当前上屏状态（预览，终态以离线重跑为准）。
// LastLineAt 是最后一行上屏时的录音秒数（0=还没出过字），前端据此显示「N 秒前」；
// ActiveSeconds 表示这一片音频里确实有声音（静音片段还在等，不算卡住）。
type MeetingLiveView struct {
	Lines          []MeetingLiveLine `json:"lines"`
	Current        string            `json:"current"`
	ElapsedSeconds float64           `json:"elapsed_seconds"`
	LastLineAt     float64           `json:"last_line_at"`
	ActiveSeconds  bool              `json:"active_seconds"`
}

// MeetingLiveCheck 会中快检结果（只核对刚上屏的最近几行）。
// Verdict：attention=发现可核对的问题，ok=没问题，unclear=内容不足，
// unavailable=LLM 未配置/调用失败。
type MeetingLiveCheck struct {
	Verdict    string   `json:"verdict"`
	Note       string   `json:"note"`
	Points     []string `json:"points"`
	LastLineAt float64  `json:"last_line_at"`
	CheckedAt  string   `json:"checked_at"`
}

// MeetingLiveSession 录制会话状态（前端轮询兜底：推流断了字也不会停在半路）。
type MeetingLiveSession struct {
	Recording bool              `json:"recording"`
	Lines     []MeetingLiveLine `json:"lines"`
	Current   string            `json:"current"`
	Elapsed   float64           `json:"elapsed_seconds"`
}

// HotwordsResult 热词读写返回（max 为服务端每人上限，供前端显示 N/max）。
type HotwordsResult struct {
	Words []string `json:"words"`
	Max   int      `json:"max"`
}

// MeetingVoiceprint 已登记声纹的元数据（向量本体不出服务端）。
type MeetingVoiceprint struct {
	Name          string  `json:"name"`
	SampleSeconds float64 `json:"sample_seconds"`
	UpdatedAt     string  `json:"updated_at"`
}

// ArchiveResult 会议归档入库的结果。
type ArchiveResult struct {
	DocID    string `json:"doc_id"`
	Filename string `json:"filename"`
	Chunks   int    `json:"chunks"`
	Chars    int    `json:"chars"`
}

// MeetingChatTurn 听记问答历史单轮（role 限 user/assistant）。
type MeetingChatTurn struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// MeetingAskResult 听记问答返回。
type MeetingAskResult struct {
	Answer string `json:"answer"`
}

// MeetingTodoInput 待办新增/编辑入参（指针字段：缺省即不改动）。
type MeetingTodoInput struct {
	Task      *string `json:"task,omitempty"`
	OwnerHint *string `json:"owner_hint,omitempty"`
	DueHint   *string `json:"due_hint,omitempty"`
	Done      *bool   `json:"done,omitempty"`
}

// WarmMeetingStream 让知识服务后台预热流式模型（首次加载约 70s，否则首片卡住上屏）。
func (client *Client) WarmMeetingStream(ctx context.Context, token string) error {
	var ignored map[string]any
	return client.postForm(ctx, "/meetings/stream/warm", token, url.Values{}, &ignored)
}

// OpenMeetingStream 开一场实时录制会话（先落 recording 记录，返回其 id 当推流会话 id）。
func (client *Client) OpenMeetingStream(ctx context.Context, token, title, templateID string) (Meeting, error) {
	var meeting Meeting
	form := url.Values{"title": {title}}
	if templateID != "" {
		form.Set("template_id", templateID)
	}
	err := client.postForm(ctx, "/meetings/stream/session", token, form, &meeting)
	return meeting, err
}

// MeetingStreamChunk 推一片 PCM16/16kHz/单声道，回当前上屏状态。
func (client *Client) MeetingStreamChunk(ctx context.Context, token, id string, pcm []byte) (MeetingLiveView, error) {
	var view MeetingLiveView
	err := client.postRaw(ctx, "/meetings/"+url.PathEscape(id)+"/stream", token, pcm, &view)
	return view, err
}

// MeetingStreamStop 结束推流（冲尾包），回完整实时字幕行。
func (client *Client) MeetingStreamStop(ctx context.Context, token, id string) (MeetingLiveView, error) {
	var view MeetingLiveView
	err := client.postForm(ctx, "/meetings/"+url.PathEscape(id)+"/stream/stop", token, url.Values{}, &view)
	return view, err
}

// MeetingLivePoints 会中要点（LLM 基于已上屏内容归纳，随录随长）。
func (client *Client) MeetingLivePoints(ctx context.Context, token, id string) ([]string, error) {
	var payload struct {
		Points []string `json:"points"`
	}
	err := client.postForm(ctx, "/meetings/"+url.PathEscape(id)+"/live-points", token, url.Values{}, &payload)
	return payload.Points, err
}

// MeetingLiveCheck 会中快检：只核对刚上屏的最近几行（秒级 LLM 调用）。
func (client *Client) MeetingLiveCheck(ctx context.Context, token, id string) (MeetingLiveCheck, error) {
	var result MeetingLiveCheck
	err := client.postForm(ctx, "/meetings/"+url.PathEscape(id)+"/live-check", token, url.Values{}, &result)
	return result, err
}

// MeetingLiveSession 取录制会话当前状态（不推音频也能刷新上屏内容）。
func (client *Client) MeetingLiveSession(ctx context.Context, token, id string) (MeetingLiveSession, error) {
	var view MeetingLiveSession
	err := client.call(ctx, http.MethodGet, "/meetings/"+url.PathEscape(id)+"/stream/live", token, nil, &view)
	return view, err
}

// MergeMeetingSpeakers 合并两位发言人（同一人被拆成两簇时一键并回）。
func (client *Client) MergeMeetingSpeakers(ctx context.Context, token, id, fromSpeaker, intoSpeaker string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/speakers/merge", token,
		map[string]string{"from_speaker": fromSpeaker, "into_speaker": intoSpeaker}, &meeting)
	return meeting, err
}

// UpdateMeetingSegment 改一句转写正文（句索引以当前 segments 顺序为准）。
func (client *Client) UpdateMeetingSegment(ctx context.Context, token, id string, index int, text string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPatch, "/meetings/"+url.PathEscape(id)+"/segments/"+strconv.Itoa(index), token,
		map[string]string{"text": text}, &meeting)
	return meeting, err
}

// MeetingHotwords 取当前用户热词表。
func (client *Client) MeetingHotwords(ctx context.Context, token string) (HotwordsResult, error) {
	var result HotwordsResult
	err := client.call(ctx, http.MethodGet, "/meetings/hotwords", token, nil, &result)
	if result.Words == nil {
		result.Words = []string{}
	}
	return result, err
}

// AddMeetingHotwords 批量新增热词（服务端校验字符合法性与上限），返回最新词表。
func (client *Client) AddMeetingHotwords(ctx context.Context, token string, words []string) (HotwordsResult, error) {
	var result HotwordsResult
	if words == nil {
		words = []string{}
	}
	err := client.call(ctx, http.MethodPost, "/meetings/hotwords", token, map[string]any{"words": words}, &result)
	if result.Words == nil {
		result.Words = []string{}
	}
	return result, err
}

// DeleteMeetingHotword 删除一条热词，返回最新词表。
func (client *Client) DeleteMeetingHotword(ctx context.Context, token, word string) (HotwordsResult, error) {
	var result HotwordsResult
	err := client.call(ctx, http.MethodDelete, "/meetings/hotwords/"+url.PathEscape(word), token, nil, &result)
	if result.Words == nil {
		result.Words = []string{}
	}
	return result, err
}

// RetranscribeMeeting 重新转写整场（加了热词后重跑全管线），异步受理返回 processing 记录。
func (client *Client) RetranscribeMeeting(ctx context.Context, token, id string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/retranscribe", token, map[string]any{}, &meeting)
	return meeting, err
}

// MeetingVoiceprints 列出当前用户已登记的声纹。
func (client *Client) MeetingVoiceprints(ctx context.Context, token string) ([]MeetingVoiceprint, error) {
	var payload struct {
		Voiceprints []MeetingVoiceprint `json:"voiceprints"`
	}
	err := client.call(ctx, http.MethodGet, "/meetings/voiceprints", token, nil, &payload)
	if payload.Voiceprints == nil {
		payload.Voiceprints = []MeetingVoiceprint{}
	}
	return payload.Voiceprints, err
}

// DeleteMeetingVoiceprint 删除一条声纹（生物特征数据必须可删）。
func (client *Client) DeleteMeetingVoiceprint(ctx context.Context, token, name string) ([]MeetingVoiceprint, error) {
	var payload struct {
		Voiceprints []MeetingVoiceprint `json:"voiceprints"`
	}
	err := client.call(ctx, http.MethodDelete, "/meetings/voiceprints/"+url.PathEscape(name), token, nil, &payload)
	if payload.Voiceprints == nil {
		payload.Voiceprints = []MeetingVoiceprint{}
	}
	return payload.Voiceprints, err
}

// Meetings 拉会议列表（不含分段全文）。
func (client *Client) Meetings(ctx context.Context, token string, limit int) ([]Meeting, error) {
	var payload struct {
		Meetings []Meeting `json:"meetings"`
	}
	err := client.call(ctx, http.MethodGet, fmt.Sprintf("/meetings?limit=%d", limit), token, nil, &payload)
	return payload.Meetings, err
}

// Meeting 拉单条完整记录（含分段与总结），录音完成后前端轮询用。
func (client *Client) Meeting(ctx context.Context, token, id string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodGet, "/meetings/"+url.PathEscape(id), token, nil, &meeting)
	return meeting, err
}

// DeleteMeeting 删除会议记录与音频文件。
func (client *Client) DeleteMeeting(ctx context.Context, token, id string) error {
	return client.call(ctx, http.MethodDelete, "/meetings/"+url.PathEscape(id), token, nil, nil)
}

// RenameMeetingSpeaker 发言人改名。
func (client *Client) RenameMeetingSpeaker(ctx context.Context, token, id, speaker, name string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPatch, "/meetings/"+url.PathEscape(id)+"/speakers", token,
		map[string]string{"speaker": speaker, "name": name}, &meeting)
	return meeting, err
}

// RegenerateMeetingSummary 按记录登记的模板重新生成总结（LLM 调用，较慢）。
func (client *Client) RegenerateMeetingSummary(ctx context.Context, token, id, templateID string) (Meeting, error) {
	var meeting Meeting
	body := map[string]string{"template_id": templateID}
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/summary", token, body, &meeting)
	return meeting, err
}

// MeetingAsk 对本条听记提问（纪要+转写全文进上下文，LLM 调用，较慢）。
func (client *Client) MeetingAsk(ctx context.Context, token, id, question string, history []MeetingChatTurn) (MeetingAskResult, error) {
	var result MeetingAskResult
	// nil 切片会序列化成 null，对端 pydantic 拒收显式 null，这里归一为空列表
	if history == nil {
		history = []MeetingChatTurn{}
	}
	body := map[string]any{"question": question, "history": history}
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/ask", token, body, &result)
	return result, err
}

// RegenerateMeetingKeywords 单独补跑关键词区块（LLM 调用，较慢），返回完整记录。
func (client *Client) RegenerateMeetingKeywords(ctx context.Context, token, id string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/keywords", token, map[string]any{}, &meeting)
	return meeting, err
}

// AddMeetingTodo 手工新增待办，返回更新后的完整记录。
func (client *Client) AddMeetingTodo(ctx context.Context, token, id string, input MeetingTodoInput) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/todos", token, input, &meeting)
	return meeting, err
}

// UpdateMeetingTodo 编辑待办（内容/负责人/期限/完成态），返回更新后的完整记录。
func (client *Client) UpdateMeetingTodo(ctx context.Context, token, id, todoID string, input MeetingTodoInput) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPatch, "/meetings/"+url.PathEscape(id)+"/todos/"+url.PathEscape(todoID), token, input, &meeting)
	return meeting, err
}

// DeleteMeetingTodo 删除一条待办，返回更新后的完整记录。
func (client *Client) DeleteMeetingTodo(ctx context.Context, token, id, todoID string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodDelete, "/meetings/"+url.PathEscape(id)+"/todos/"+url.PathEscape(todoID), token, nil, &meeting)
	return meeting, err
}

// RegenerateMeetingMindmap 重新生成思维导图大纲（LLM 调用，较慢）。
func (client *Client) RegenerateMeetingMindmap(ctx context.Context, token, id string) (Meeting, error) {
	var meeting Meeting
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/mindmap", token, nil, &meeting)
	return meeting, err
}

// ArchiveMeeting 把纪要与转写归档进知识库。
func (client *Client) ArchiveMeeting(ctx context.Context, token, id string) (ArchiveResult, error) {
	var result ArchiveResult
	err := client.call(ctx, http.MethodPost, "/meetings/"+url.PathEscape(id)+"/archive", token, nil, &result)
	return result, err
}

// UploadMeeting 转发 multipart 上传体到 /meetings/transcribe（流式，不整体落内存）。
func (client *Client) UploadMeeting(ctx context.Context, token, contentType string, body io.Reader) (Meeting, error) {
	var meeting Meeting
	err := client.doAuthJSON(ctx, http.MethodPost, "/meetings/transcribe", token, contentType, body, &meeting)
	return meeting, err
}

// StreamMeetingAudio 把会议音频响应流式写入 writer（网关透传，不落内存）。
func (client *Client) StreamMeetingAudio(ctx context.Context, token, id string, writer http.ResponseWriter) error {
	response, err := client.doAuthRequest(ctx, http.MethodGet, "/meetings/"+url.PathEscape(id)+"/audio", token, "", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	writer.Header().Set("Content-Type", "audio/wav")
	if response.ContentLength > 0 {
		writer.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}
	writer.WriteHeader(http.StatusOK)
	_, err = io.Copy(writer, response.Body)
	return err
}

// StreamMeetingExport 把会议导出文件（format: markdown|docx）流式透传到 writer，
// 透传 Content-Type 与 Content-Disposition（内含下载文件名）。
func (client *Client) StreamMeetingExport(ctx context.Context, token, id, format string, writer http.ResponseWriter) error {
	path := "/meetings/" + url.PathEscape(id) + "/export/" + url.PathEscape(format)
	response, err := client.doAuthRequest(ctx, http.MethodGet, path, token, "", nil)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if contentType := response.Header.Get("Content-Type"); contentType != "" {
		writer.Header().Set("Content-Type", contentType)
	}
	if disposition := response.Header.Get("Content-Disposition"); disposition != "" {
		writer.Header().Set("Content-Disposition", disposition)
	}
	if response.ContentLength > 0 {
		writer.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}
	writer.WriteHeader(http.StatusOK)
	_, err = io.Copy(writer, response.Body)
	return err
}
