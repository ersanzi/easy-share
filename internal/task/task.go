package task

import (
	"errors"
	"math"
	"time"
)

// Kind 区分任务来源，统一展示在任务中心。
type Kind string

const (
	KindLANSend       Kind = "lan_send"
	KindLANReceive    Kind = "lan_receive"
	KindCloudUpload   Kind = "cloud_upload"
	KindCloudDownload Kind = "cloud_download"
	// 预留：后续里程碑扩展
	KindSync  Kind = "sync"
	KindParse Kind = "parse"
)

type Status string

const (
	// 原有状态（局域网传输使用）
	StatusPending   Status = "pending"   // 等待用户确认（接收方）
	StatusAccepted  Status = "accepted"  // 已接受，准备传输
	StatusRunning   Status = "running"   // 传输中
	StatusCompleted Status = "completed" // 完成
	StatusRejected  Status = "rejected"  // 用户拒绝
	StatusFailed    Status = "failed"    // 失败

	// 扩展状态（统一任务模型）
	StatusQueued         Status = "queued"          // 排队等待
	StatusPaused         Status = "paused"          // 用户暂停
	StatusWaitingNetwork Status = "waiting_network" // 等待网络恢复
	StatusCancelled      Status = "cancelled"       // 用户取消
	StatusInterrupted    Status = "interrupted"     // 执行进程已退出，等待用户重试
)

type Direction string

const (
	DirectionSend    Direction = "send"
	DirectionReceive Direction = "receive"
)

var (
	ErrTaskNotFound      = errors.New("task not found")
	ErrImmutableID       = errors.New("task ID is immutable")
	ErrInvalidTransition = errors.New("invalid task status transition")
	ErrInvalidProgress   = errors.New("invalid task progress")
	ErrInvalidTask       = errors.New("invalid task")
	ErrImmutableField    = errors.New("task field is immutable")
)

type Task struct {
	// Resume 只保存重建传输所需的信息，不保存登录令牌或预签名地址。
	Resume      *ResumeIntent `json:"resumeIntent,omitempty"`
	Execution   *Execution    `json:"execution,omitempty"`
	Attempt     uint64        `json:"attempt,omitempty"`
	Retryable   bool          `json:"retryable"`
	RetryMode   string        `json:"retryMode,omitempty"`
	RetryReason string        `json:"retryReason,omitempty"`
	// 控制请求保留领取权，直到真实执行器停止后确认，避免暂停后出现两个写入者。
	ControlRequested ControlAction `json:"controlRequested,omitempty"`
	Controllable     bool          `json:"controllable,omitempty"`
	// Hidden 隐藏历史但保留下载归属，清历史不能解除路径保护。
	Hidden bool `json:"hidden,omitempty"`
	// OwnerID 是控制面与稳定账号的组合标识；无归属的历史云任务不能被认领。
	OwnerID          string    `json:"ownerId,omitempty"`
	ID               string    `json:"id"`
	Kind             Kind      `json:"kind"`
	FileName         string    `json:"fileName"`
	LocalPath        string    `json:"localPath,omitempty"`
	Direction        Direction `json:"direction"`
	Peer             string    `json:"peer"`
	BatchID          string    `json:"batchId,omitempty"`
	TotalBytes       int64     `json:"totalBytes"`
	TransferredBytes int64     `json:"transferredBytes"`
	Speed            float64   `json:"speed"`
	Status           Status    `json:"status"`
	Error            string    `json:"error,omitempty"`
	// 错误三件套（路线图切片 7，对标钉盘 TEC_* 与 WPS 的
	// errorCode + errorMsg + winErrorCode）：失败时同时给出
	//   ErrorCode    业务码（稳定、可检索、供支持与埋点用，如 CLOUD_QUOTA_EXCEEDED）
	//   Error        人读文本（上面那个字段，直接展示给用户）
	//   SystemCode   系统码（HTTP 状态 / OS 错误号；无则空）
	// 三者缺一，用户看到的就只是「失败」两个字。
	ErrorCode  string    `json:"errorCode,omitempty"`
	SystemCode string    `json:"systemCode,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

func validTransition(current, next Status) bool {
	// 终态不可再变更（failed 允许重试→queued）
	if terminal(current) {
		return current == StatusFailed && next == StatusQueued
	}
	if current == next {
		return true
	}
	switch current {
	case StatusPending:
		return next == StatusAccepted || next == StatusRejected || next == StatusFailed || next == StatusCancelled
	case StatusAccepted:
		return next == StatusRunning || next == StatusFailed || next == StatusCancelled
	case StatusQueued:
		return next == StatusRunning || next == StatusFailed || next == StatusCancelled || next == StatusWaitingNetwork
	case StatusRunning:
		return next == StatusCompleted || next == StatusFailed || next == StatusPaused || next == StatusWaitingNetwork || next == StatusCancelled
	case StatusPaused:
		return next == StatusRunning || next == StatusQueued || next == StatusCancelled || next == StatusFailed
	case StatusWaitingNetwork:
		return next == StatusRunning || next == StatusQueued || next == StatusFailed || next == StatusCancelled
	case StatusInterrupted:
		return next == StatusQueued || next == StatusRunning || next == StatusFailed || next == StatusCancelled
	default:
		return false
	}
}

func validStatus(value Status) bool {
	switch value {
	case StatusPending, StatusAccepted, StatusRunning, StatusCompleted,
		StatusRejected, StatusFailed, StatusQueued, StatusPaused,
		StatusWaitingNetwork, StatusCancelled, StatusInterrupted:
		return true
	default:
		return false
	}
}

func validKind(value Kind) bool {
	switch value {
	case KindLANSend, KindLANReceive, KindCloudUpload, KindCloudDownload,
		KindSync, KindParse, "":
		return true
	default:
		return false
	}
}

func terminal(value Status) bool {
	return value == StatusCompleted || value == StatusRejected || value == StatusFailed || value == StatusCancelled
}

func validDirection(value Direction) bool {
	return value == "" || value == DirectionSend || value == DirectionReceive
}

func validProgress(value Task) bool {
	if value.TotalBytes < 0 || value.TransferredBytes < 0 || value.TransferredBytes > value.TotalBytes {
		return false
	}
	if math.IsNaN(value.Speed) || math.IsInf(value.Speed, 0) || value.Speed < 0 {
		return false
	}
	return value.Status != StatusCompleted || value.TransferredBytes == value.TotalBytes
}
