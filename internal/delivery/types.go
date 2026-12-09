// Package delivery 封装团队成员投递、收发历史和本机接收偏好；控制面负责授权。
package delivery

import "time"

type Member struct {
	UserID   string `json:"userId"`
	UserName string `json:"userName"`
	NickName string `json:"nickName"`
	DeptName string `json:"deptName"`
	Avatar   string `json:"avatar"`
}

type Record struct {
	DeliveryID    string `json:"deliveryId"`
	BatchID       string `json:"batchId"`
	SenderID      string `json:"senderId"`
	RecipientID   string `json:"recipientId"`
	SenderName    string `json:"senderName"`
	RecipientName string `json:"recipientName"`
	FileName      string `json:"fileName"`
	FileSize      int64  `json:"fileSize"`
	ContentMD5    string `json:"contentMd5"`
	State         string `json:"state"`
	CreatedAt     string `json:"createdAt"`
	NotifiedAt    string `json:"notifiedAt"`
	CompletedAt   string `json:"completedAt"`
	ReceiveMode   string `json:"receiveMode"`
	CanDownload   bool   `json:"canDownload"`
	LocalPath     string `json:"localPath"`
	LocalState    string `json:"localState"`
	LocalError    string `json:"localError"`
}

type Page struct {
	Items          []Record   `json:"items"`
	NextCursor     string     `json:"nextCursor"`
	Outgoing       []Outgoing `json:"outgoing"`
	OfflineMessage string     `json:"offlineMessage,omitempty"`
}

type Preference struct {
	SenderID   string `json:"senderId"`
	SenderName string `json:"senderName"`
	Mode       string `json:"mode"`
}

// Settings 不含凭据。首次接收默认询问；自动接收须由用户明确选择。
type Settings struct {
	SaveDir       string `json:"saveDir"`
	ReceiveMode   string `json:"receiveMode"`
	Sound         bool   `json:"sound"`
	Notifications bool   `json:"notifications"`
	QuickSend     bool   `json:"quickSend"`
	Shortcut      string `json:"shortcut"`
}

type Source struct {
	FileID     string `json:"fileId"`
	Version    int64  `json:"sourceVersion"`
	ContentMD5 string `json:"contentMd5"`
}

type Outgoing struct {
	RequestID     string    `json:"requestId"`
	BatchID       string    `json:"batchId"`
	RecipientID   string    `json:"recipientId"`
	RecipientName string    `json:"recipientName"`
	FileName      string    `json:"fileName"`
	LocalPath     string    `json:"localPath"`
	ObjectPath    string    `json:"objectPath"`
	Size          int64     `json:"size"`
	ModifiedAt    time.Time `json:"modifiedAt"`
	Source        *Source   `json:"source,omitempty"`
	State         string    `json:"state"`
	Error         string    `json:"error"`
	CreatedAt     time.Time `json:"createdAt"`
	RetryAt       time.Time `json:"retryAt"`
	Attempts      int       `json:"attempts"`
}

type Ticket struct {
	URL        string `json:"url"`
	LANURL     string `json:"lanUrl"`
	FileName   string `json:"fileName"`
	FileSize   int64  `json:"fileSize"`
	ContentMD5 string `json:"contentMd5"`
}

// Session 仅在进程内使用，不落盘，不进入任何前端返回值。
type Session struct{ BaseURL, Token, UserID, Name string }

func (s Session) Same(other Session) bool {
	return s.BaseURL == other.BaseURL && s.Token == other.Token && s.UserID == other.UserID && s.Token != ""
}
