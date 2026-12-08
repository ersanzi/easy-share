package delivery

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	base, token string
	http        *http.Client
}

func NewClient(baseURL, token string) *Client {
	return &Client{strings.TrimRight(baseURL, "/"), token, &http.Client{Timeout: 20 * time.Second}}
}

// HTTPError 保留认证与业务失败的边界；错误信息不得包含签名或请求凭据。
type HTTPError struct {
	Status, Code int
	Message      string
}

func (e *HTTPError) Error() string { return e.Message }

func (c *Client) call(ctx context.Context, method, path string, body any, result any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("编码成员收发请求：%w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/easyshare/delivery"+path, reader)
	if err != nil {
		return fmt.Errorf("创建成员收发请求：%w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("clientid", "e5cd7e4891bf95d1d19206ce24a7b32e")
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	response, err := c.http.Do(req)
	if err != nil {
		return &HTTPError{0, 0, "成员收发暂时无法连接，请稍后重试"}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2*1024*1024+1))
	if err != nil || len(data) > 2*1024*1024 {
		return fmt.Errorf("成员收发响应读取失败")
	}
	var envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	decoded := json.Unmarshal(data, &envelope)
	if response.StatusCode != http.StatusOK || decoded != nil || envelope.Code != 200 {
		message := envelope.Msg
		if message == "" {
			message = "成员收发服务暂不可用，请刷新或联系管理员"
		}
		return &HTTPError{response.StatusCode, envelope.Code, message}
	}
	if result != nil {
		if err := json.Unmarshal(envelope.Data, result); err != nil {
			return fmt.Errorf("成员收发数据格式不兼容：%w", err)
		}
	}
	return nil
}

func (c *Client) Members(ctx context.Context, keyword string) ([]Member, error) {
	var list []Member
	err := c.call(ctx, http.MethodGet, "/members?keyword="+url.QueryEscape(keyword), nil, &list)
	return list, err
}
func (c *Client) Send(ctx context.Context, job Outgoing) (Record, error) {
	var record Record
	if job.Source == nil {
		return record, fmt.Errorf("文件上传尚未完成")
	}
	err := c.call(ctx, http.MethodPost, "", struct {
		RecipientID string `json:"recipientId"`
		FileID      string `json:"fileId"`
		Version     int64  `json:"sourceVersion"`
		RequestID   string `json:"requestId"`
		BatchID     string `json:"batchId"`
	}{job.RecipientID, job.Source.FileID, job.Source.Version, job.RequestID, job.BatchID}, &record)
	return record, err
}
func (c *Client) History(ctx context.Context, direction, cursor, keyword string) (Page, error) {
	var page Page
	err := c.call(ctx, http.MethodGet, "/history?limit=40&direction="+url.QueryEscape(direction)+"&cursor="+url.QueryEscape(cursor)+"&keyword="+url.QueryEscape(keyword), nil, &page)
	return page, err
}
func (c *Client) Pending(ctx context.Context) ([]Record, error) {
	var list []Record
	err := c.call(ctx, http.MethodGet, "/pending", nil, &list)
	return list, err
}
func (c *Client) States(ctx context.Context, ids []string) ([]Record, error) {
	var rows []Record
	err := c.call(ctx, http.MethodPost, "/states", ids, &rows)
	return rows, err
}
func (c *Client) Preferences(ctx context.Context) ([]Preference, error) {
	var list []Preference
	err := c.call(ctx, http.MethodGet, "/preferences", nil, &list)
	return list, err
}
func (c *Client) SetPreference(ctx context.Context, sender, mode string) error {
	return c.call(ctx, http.MethodPut, "/preferences", struct {
		Sender string `json:"senderId"`
		Mode   string `json:"mode"`
	}{sender, mode}, nil)
}

func (c *Client) SetDefaultPreference(ctx context.Context, sender, mode string) (string, error) {
	var saved string
	err := c.call(ctx, http.MethodPut, "/preferences", struct {
		Sender      string `json:"senderId"`
		Mode        string `json:"mode"`
		OnlyIfUnset bool   `json:"onlyIfUnset"`
	}{sender, mode, true}, &saved)
	return saved, err
}
func (c *Client) Seen(ctx context.Context, id string) error {
	return c.call(ctx, http.MethodPost, "/"+url.PathEscape(id)+"/seen", nil, nil)
}
func (c *Client) Download(ctx context.Context, id string) (Ticket, error) {
	return c.download(ctx, id, false)
}
func (c *Client) download(ctx context.Context, id string, automatic bool) (Ticket, error) {
	var ticket Ticket
	err := c.call(ctx, http.MethodPost, "/"+url.PathEscape(id)+"/download", struct {
		Automatic bool `json:"automatic"`
	}{automatic}, &ticket)
	return ticket, err
}
func (c *Client) Action(ctx context.Context, id, action string) (Record, error) {
	var record Record
	err := c.call(ctx, http.MethodPost, "/"+url.PathEscape(id)+"/action", struct {
		Action string `json:"action"`
	}{action}, &record)
	return record, err
}
