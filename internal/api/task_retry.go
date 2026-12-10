package api

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"

	"easyshare/internal/task"
)

// registerTaskRetryRoutes 与原有任务列表共用 Store；执行仍由桌面的 drive 客户端承担。
func (server *Server) registerTaskRetryRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/tasks/{id}/abandon", server.auth(http.HandlerFunc(server.abandonTaskAttempt)))
	mux.Handle("POST /api/tasks/{id}/retarget", server.auth(http.HandlerFunc(server.retargetTaskUpload)))
	mux.Handle("POST /api/tasks/resumable", server.auth(http.HandlerFunc(server.createResumableTask)))
	mux.Handle("POST /api/tasks/resumable/batch", server.auth(http.HandlerFunc(server.createResumableTaskBatch)))
	mux.Handle("POST /api/tasks/{id}/retry", server.auth(http.HandlerFunc(server.claimTaskRetry)))
	mux.Handle("PATCH /api/tasks/{id}/attempt", server.auth(http.HandlerFunc(server.patchTaskAttempt)))
}

func (server *Server) controlTask(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		Action task.ControlAction `json:"action"`
	}
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	value, err := server.tasks.RequestControl(r.PathValue("id"), owner, input.Action)
	if err != nil {
		taskRetryError(w, err)
		return
	}
	if value.Kind == task.KindCloudDownload && value.Status == task.StatusCancelled && value.ControlRequested == "" {
		if cleanupErr := task.CleanupDownloadPartial(value); cleanupErr != nil {
			log.Printf("清理已取消下载的片段失败（任务 %s）：%v", value.ID, cleanupErr)
		}
	}
	server.Publish(Event{Type: "transfer.updated", Data: value.Public()})
	writeJSON(w, http.StatusOK, value.Public())
}

func (server *Server) retargetTaskUpload(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		Token string `json:"attemptToken"`
		Key   string `json:"objectKey"`
	}
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	value, err := server.tasks.RetargetUpload(r.PathValue("id"), owner, input.Token, input.Key)
	if err != nil {
		taskRetryError(w, err)
		return
	}
	writeJSON(w, 200, value)
}

func (server *Server) abandonTaskAttempt(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Token string `json:"attemptToken"`
	}
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	// 不返回任务，也不区分任务不存在与凭据过期，避免匿名探测归属。
	_ = server.tasks.AbandonAttempt(r.PathValue("id"), input.Token)
	w.WriteHeader(http.StatusNoContent)
}

func decodeTaskRetry(w http.ResponseWriter, r *http.Request, input any) bool {
	return decodeTaskRetryLimit(w, r, input, 64*1024)
}

func decodeTaskRetryLimit(w http.ResponseWriter, r *http.Request, input any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(input); err != nil {
		writeJSON(w, 400, ErrorResponse{Code: "invalid_request", Message: "任务恢复参数无效"})
		return false
	}
	var tail any
	if decoder.Decode(&tail) != io.EOF {
		writeJSON(w, 400, ErrorResponse{Code: "invalid_request", Message: "任务恢复参数无效"})
		return false
	}
	return true
}

func (server *Server) createResumableTask(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	if owner == "" {
		writeJSON(w, 401, ErrorResponse{Code: "task_account_required", Message: "云任务需要企业账号"})
		return
	}
	var input task.ResumableTaskInput
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	value, err := server.tasks.CreateResumable(resumableTaskValue(owner, input))
	if err != nil {
		taskRetryError(w, err)
		return
	}
	server.Publish(Event{Type: "transfer.updated", Data: value.Public()})
	writeJSON(w, http.StatusCreated, value)
}

func resumableTaskValue(owner string, input task.ResumableTaskInput) task.Task {
	total := input.Resume.Source.Size
	name := filepath.Base(input.Resume.SourcePath)
	direction := task.DirectionSend
	local := ""
	if input.Kind == task.KindCloudDownload {
		total = input.Resume.Remote.Size
		local = input.Resume.TargetPath
		name = filepath.Base(local)
		direction = task.DirectionReceive
	}
	// 整文件指纹由桌面在登记前和实际执行前校验；Core 不重复读大文件，避免 IPC 超时。
	return task.Task{OwnerID: owner, Kind: input.Kind, FileName: name, LocalPath: local, Direction: direction, Peer: "网盘", BatchID: input.BatchID, TotalBytes: total, Resume: &input.Resume}
}

func (server *Server) createResumableTaskBatch(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	if owner == "" {
		writeJSON(w, 401, ErrorResponse{Code: "task_account_required", Message: "云任务需要企业账号"})
		return
	}
	var input task.ResumableTaskBatch
	if !decodeTaskRetryLimit(w, r, &input, task.ResumableTaskBatchBytes) {
		return
	}
	if len(input.Tasks) == 0 || len(input.Tasks) > task.ResumableTaskBatchLimit {
		taskRetryError(w, task.ErrInvalidTask)
		return
	}
	values := make([]task.Task, len(input.Tasks))
	for i, item := range input.Tasks {
		values[i] = resumableTaskValue(owner, item)
	}
	created, err := server.tasks.CreateResumableMany(values)
	if err != nil {
		taskRetryError(w, err)
		return
	}
	// 无正文的失效通知只触发按当前账号过滤的快照，不挤占任务进度槽。
	server.Publish(Event{Type: "tasks.changed"})
	writeJSON(w, http.StatusCreated, created)
}

func (server *Server) claimTaskRetry(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	var input struct {
		Process   task.ProcessIdentity `json:"process"`
		Automatic bool                 `json:"automatic,omitempty"`
	}
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	id := r.PathValue("id")
	value, found := server.tasks.Get(id)
	if !found || owner == "" || !value.VisibleTo(owner) || value.OwnerID != owner {
		taskRetryError(w, task.ErrTaskNotFound)
		return
	}
	if value.Resume == nil {
		taskRetryError(w, task.ErrNotRetryable)
		return
	}
	// 先领取再由执行器校验文件，避免整文件哈希期间占用 Core 请求和重复读盘。
	var lease task.AttemptLease
	var err error
	if input.Automatic {
		lease, err = server.tasks.BeginQueuedAttempt(id, owner, input.Process)
	} else {
		lease, err = server.tasks.BeginAttempt(id, owner, input.Process)
	}
	if err != nil {
		taskRetryError(w, err)
		return
	}
	server.Publish(Event{Type: "transfer.updated", Data: lease.Task.Public()})
	writeJSON(w, 200, lease)
}

func (server *Server) patchTaskAttempt(w http.ResponseWriter, r *http.Request) {
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return
	}
	var input task.AttemptUpdate
	if !decodeTaskRetry(w, r, &input) {
		return
	}
	value, err := server.tasks.UpdateAttempt(r.PathValue("id"), owner, input)
	if err != nil {
		taskRetryError(w, err)
		return
	}
	server.Publish(Event{Type: "transfer.updated", Data: value.Public()})
	writeJSON(w, 200, value.Public())
}

// patchManagedTask 拦截旧的无轮次 PATCH，防止旧 goroutine 或旧 UI 改写本轮执行状态。
func (server *Server) patchManagedTask(w http.ResponseWriter, r *http.Request) bool {
	value, found := server.tasks.Get(r.PathValue("id"))
	if !found || value.Resume == nil {
		return false
	}
	owner, ok := server.requestTaskOwner(w, r)
	if !ok {
		return true
	}
	if owner == "" || !value.VisibleTo(owner) || value.OwnerID != owner {
		taskRetryError(w, task.ErrTaskNotFound)
	} else {
		taskRetryError(w, task.ErrManagedTask)
	}
	return true
}

func taskRetryError(w http.ResponseWriter, err error) {
	status, code, message := http.StatusConflict, "task_retry_failed", "任务恢复失败，请重试"
	switch {
	case errors.Is(err, task.ErrTaskNotFound):
		status, code, message = 404, "task_not_found", "任务不存在"
	case errors.Is(err, task.ErrTaskBusy):
		code, message = "task_busy", err.Error()
	case errors.Is(err, task.ErrTaskNotQueued):
		code, message = "task_not_queued", err.Error()
	case errors.Is(err, task.ErrControlRequested):
		code, message = "task_control_requested", err.Error()
	case errors.Is(err, task.ErrNotRetryable):
		code, message = "task_not_retryable", err.Error()
	case errors.Is(err, task.ErrStaleAttempt):
		code, message = "task_stale_attempt", err.Error()
	case errors.Is(err, task.ErrManagedTask):
		code, message = "task_attempt_required", err.Error()
	case errors.Is(err, task.ErrSourceChanged):
		code, message = "task_source_changed", err.Error()
	case errors.Is(err, task.ErrTargetChanged):
		code, message = "task_target_changed", err.Error()
	case errors.Is(err, task.ErrInvalidTask), errors.Is(err, task.ErrInvalidProgress), errors.Is(err, task.ErrInvalidTransition):
		status, code, message = 400, "invalid_task", err.Error()
	}
	writeJSON(w, status, ErrorResponse{Code: code, Message: message})
}
