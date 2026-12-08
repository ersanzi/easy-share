package delivery

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Options struct {
	Directory string
	Defaults  Settings
	Current   func() Session
	Upload    func(context.Context, Session, Outgoing, func(int64, int64)) (Source, error)
	Emit      func(string, any)
	Notify    func(Record, Settings, bool)
	Error     func(error)
}

// Manager 独立于前端挂载，后台轮询与传输分开；收起主窗不会丢失收发或提醒。
type Manager struct {
	opts       Options
	ctx        context.Context
	cancel     context.CancelFunc
	mu         sync.Mutex
	stores     map[string]*Store
	wake       chan struct{}
	transferMu sync.Mutex
	pollMu     sync.Mutex
	wg         sync.WaitGroup
}

func NewManager(ctx context.Context, opts Options) *Manager {
	ctx, cancel := context.WithCancel(ctx)
	m := &Manager{opts: opts, ctx: ctx, cancel: cancel, stores: map[string]*Store{}, wake: make(chan struct{}, 1)}
	m.wg.Add(2)
	go m.pollLoop()
	go m.workLoop()
	return m
}
func (m *Manager) Close() { m.cancel(); m.wg.Wait() }
func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) current() (Session, *Store, error) {
	session := m.opts.Current()
	if session.Token == "" || session.UserID == "" {
		return session, nil, fmt.Errorf("请先登录并开通网盘和成员收发")
	}
	key := session.BaseURL + "\n" + session.UserID
	m.mu.Lock()
	defer m.mu.Unlock()
	store := m.stores[key]
	if store == nil {
		var err error
		store, err = OpenStore(m.opts.Directory, session, m.opts.Defaults)
		if err != nil {
			return session, nil, err
		}
		m.stores[key] = store
	}
	return session, store, nil
}
func (m *Manager) same(session Session) bool {
	return m.opts.Current().Same(session) && m.ctx.Err() == nil
}
func (m *Manager) emit(session Session, event string, payload any) {
	if m.same(session) && m.opts.Emit != nil {
		m.opts.Emit(event, payload)
	}
}
func (m *Manager) report(err error) {
	if err != nil && m.opts.Error != nil {
		m.opts.Error(err)
	}
}

func (m *Manager) Members(keyword string) ([]Member, error) {
	session, _, err := m.current()
	if err != nil {
		return nil, err
	}
	list, err := NewClient(session.BaseURL, session.Token).Members(m.ctx, keyword)
	if !m.same(session) {
		return nil, fmt.Errorf("账号已切换，请重新选择成员")
	}
	return list, err
}

func (m *Manager) Settings() (Settings, error) {
	_, store, err := m.current()
	if err != nil {
		return Settings{}, err
	}
	return store.snapshot().Settings, nil
}

// LocalRecord 只读取当前账号已见过的记录；本机路径不能由通知或前端传入。
func (m *Manager) LocalRecord(id string) (Record, error) {
	session, store, err := m.current()
	if err != nil {
		return Record{}, err
	}
	row, exists := store.snapshot().Records[id]
	if !m.same(session) || !exists || row.SenderID != session.UserID && row.RecipientID != session.UserID {
		return Record{}, fmt.Errorf("当前账号没有这条本机收发记录")
	}
	return row, nil
}
func (m *Manager) SaveSettings(settings Settings) error {
	session, store, err := m.current()
	if err != nil {
		return err
	}
	if !filepath.IsAbs(settings.SaveDir) || !strings.HasPrefix(strings.TrimSpace(settings.SaveDir), filepath.VolumeName(settings.SaveDir)) {
		return fmt.Errorf("请选择完整的文件保存目录")
	}
	if !oneOf(settings.ReceiveMode, "ask", "manual", "auto") || !oneOf(settings.Shortcut, "Ctrl", "Alt", "Shift", "Command") {
		return fmt.Errorf("接收方式或快捷键无效")
	}
	settings.SaveDir = filepath.Clean(settings.SaveDir)
	if err = os.MkdirAll(settings.SaveDir, 0o700); err != nil {
		return fmt.Errorf("保存目录不可用：%w", err)
	}
	probe, err := os.CreateTemp(settings.SaveDir, ".easyshare-write-check-*")
	if err != nil {
		return fmt.Errorf("保存目录无法写入：%w", err)
	}
	probe.Close()
	os.Remove(probe.Name())
	if !m.same(session) {
		return fmt.Errorf("账号已切换，设置未保存")
	}
	if err = store.update(func(state *localState) { state.Settings = settings }); err != nil {
		return err
	}
	m.emit(session, "delivery:settings", settings)
	m.Wake()
	return nil
}

func (m *Manager) History(direction, cursor, keyword string) (Page, error) {
	if !oneOf(direction, "all", "received", "sent") || len([]rune(keyword)) > 80 {
		return Page{}, fmt.Errorf("收发筛选或搜索内容无效")
	}
	session, store, err := m.current()
	if err != nil {
		return Page{}, err
	}
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	page, err := NewClient(session.BaseURL, session.Token).History(m.ctx, direction, cursor, keyword)
	if !m.same(session) {
		return Page{}, fmt.Errorf("账号已切换，请重新打开历史记录")
	}
	state := store.snapshot()
	// 即使网络断开，当前账号的本机发送队列仍可查看和重试。
	for _, job := range state.Outgoing {
		if job.State != "sent" && direction != "received" {
			page.Outgoing = append(page.Outgoing, job)
		}
	}
	sort.Slice(page.Outgoing, func(i, j int) bool { return page.Outgoing[i].CreatedAt.After(page.Outgoing[j].CreatedAt) })
	if err != nil {
		if !transientSend(err) {
			return Page{}, err
		}
		page = cachedHistory(state, session.UserID, direction, cursor, keyword, page.Outgoing)
		return page, nil
	}
	if page.Items == nil {
		page.Items = []Record{}
	}
	if err = store.update(func(value *localState) {
		for _, row := range page.Items {
			row = mergeRemote(row, value.Records[row.DeliveryID])
			value.Records[row.DeliveryID] = row
		}
	}); err != nil {
		return Page{}, err
	}
	state = store.snapshot()
	for i, row := range page.Items {
		page.Items[i] = state.Records[row.DeliveryID]
	}
	return page, nil
}

// 离线仍可分页查看本机已见过的历史和待发队列；下载资格须等在线重新核验。
func cachedHistory(state localState, userID, direction, cursor, keyword string, outgoing []Outgoing) Page {
	page := Page{Items: []Record{}, Outgoing: outgoing, OfflineMessage: "连接暂不可用，正在显示本机已有的收发记录；恢复连接后可刷新。"}
	var afterTime time.Time
	var afterID string
	if cursor != "" {
		decoded, err := base64.RawURLEncoding.DecodeString(cursor)
		parts := strings.SplitN(string(decoded), "|", 2)
		if err != nil || len(parts) != 2 {
			return page
		}
		afterTime, err = time.Parse(time.RFC3339Nano, parts[0]+"Z")
		if err != nil {
			return page
		}
		afterID = parts[1]
	}
	query := strings.ToLower(strings.TrimSpace(keyword))
	for _, row := range state.Records {
		if row.SenderID != userID && row.RecipientID != userID || direction == "sent" && row.SenderID != userID || direction == "received" && row.RecipientID != userID {
			continue
		}
		if !strings.Contains(strings.ToLower(row.FileName+" "+row.SenderName+" "+row.RecipientName), query) {
			continue
		}
		created, _ := time.Parse(time.RFC3339Nano, row.CreatedAt)
		if !afterTime.IsZero() && (!created.Before(afterTime) && (!created.Equal(afterTime) || row.DeliveryID >= afterID)) {
			continue
		}
		row.CanDownload = false
		page.Items = append(page.Items, row)
	}
	sort.Slice(page.Items, func(i, j int) bool {
		first, _ := time.Parse(time.RFC3339Nano, page.Items[i].CreatedAt)
		second, _ := time.Parse(time.RFC3339Nano, page.Items[j].CreatedAt)
		if first.Equal(second) {
			return page.Items[i].DeliveryID > page.Items[j].DeliveryID
		}
		return first.After(second)
	})
	if len(page.Items) > 40 {
		page.Items = page.Items[:40]
		last := page.Items[len(page.Items)-1]
		page.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(strings.TrimSuffix(last.CreatedAt, "Z") + "|" + last.DeliveryID))
	}
	return page
}
func decorate(row, local Record) Record {
	row.LocalPath = local.LocalPath
	row.LocalState = local.LocalState
	row.LocalError = local.LocalError
	return row
}

// 网络响应可能晚于撤回或完成；旧的 pending 不能让终态倒退。
func mergeRemote(row, local Record) Record {
	if local.State == "revoked" || local.State == "rejected" || row.State == "pending" && local.State == "downloaded" {
		row.State = local.State
		row.CompletedAt = local.CompletedAt
		row.CanDownload = local.CanDownload
	}
	return decorate(row, local)
}

func (m *Manager) Inbox() ([]Record, error) {
	session, store, err := m.current()
	if err != nil {
		return nil, err
	}
	if err = m.poll(session, store); err != nil {
		return nil, err
	}
	state := store.snapshot()
	var list []Record
	for _, row := range state.Records {
		if row.RecipientID == session.UserID && row.State == "pending" {
			list = append(list, row)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt < list[j].CreatedAt })
	return list, nil
}
func (m *Manager) Preferences() ([]Preference, error) {
	session, _, err := m.current()
	if err != nil {
		return nil, err
	}
	list, err := NewClient(session.BaseURL, session.Token).Preferences(m.ctx)
	if !m.same(session) {
		return nil, fmt.Errorf("账号已切换")
	}
	return list, err
}
func (m *Manager) SetPreference(sender, mode string) error {
	session, store, err := m.current()
	if err != nil {
		return err
	}
	if !oneOf(mode, "auto", "manual", "blocked") {
		return fmt.Errorf("接收方式无效")
	}
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	if err = NewClient(session.BaseURL, session.Token).SetPreference(m.ctx, sender, mode); err != nil {
		return err
	}
	if !m.same(session) {
		return fmt.Errorf("账号已切换，请刷新接收方式")
	}
	if err = store.update(func(state *localState) {
		for id, row := range state.Records {
			if row.SenderID == sender && row.RecipientID == session.UserID {
				row.ReceiveMode = mode
				if mode == "blocked" {
					row.CanDownload = false
				}
				state.Records[id] = row
			}
		}
	}); err != nil {
		return err
	}
	m.emit(session, "delivery:changed", nil)
	m.Wake()
	return nil
}

func (m *Manager) initialPreference(session Session, store *Store, sender, mode string) (string, error) {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	if !m.same(session) {
		return "", fmt.Errorf("账号已切换")
	}
	saved, err := NewClient(session.BaseURL, session.Token).SetDefaultPreference(m.ctx, sender, mode)
	if err != nil {
		return "", err
	}
	if !m.same(session) {
		return "", fmt.Errorf("账号已切换")
	}
	err = store.update(func(state *localState) {
		for id, row := range state.Records {
			if row.SenderID == sender && row.RecipientID == session.UserID {
				row.ReceiveMode = saved
				if saved == "blocked" {
					row.CanDownload = false
				}
				state.Records[id] = row
			}
		}
	})
	m.emit(session, "delivery:changed", nil)
	return saved, err
}
func (m *Manager) Defer(id string) error {
	session, store, err := m.current()
	if err != nil {
		return err
	}
	if err = NewClient(session.BaseURL, session.Token).Seen(m.ctx, id); err != nil {
		return err
	}
	if !m.same(session) {
		return fmt.Errorf("账号已切换")
	}
	err = store.update(func(state *localState) {
		row := state.Records[id]
		row.LocalState = "deferred"
		state.Records[id] = row
	})
	m.emit(session, "delivery:changed", nil)
	return err
}
func (m *Manager) Action(id, action string) (Record, error) {
	session, store, err := m.current()
	if err != nil {
		return Record{}, err
	}
	if !oneOf(action, "reject", "revoke") {
		return Record{}, fmt.Errorf("收发操作无效")
	}
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	row, err := NewClient(session.BaseURL, session.Token).Action(m.ctx, id, action)
	if err != nil {
		return Record{}, err
	}
	if !m.same(session) {
		return Record{}, fmt.Errorf("账号已切换")
	}
	err = store.update(func(state *localState) { row = mergeRemote(row, state.Records[id]); state.Records[id] = row })
	m.emit(session, "delivery:changed", nil)
	return row, err
}

func (m *Manager) Enqueue(recipient Member, paths []string) (string, error) {
	return m.enqueue(Session{}, recipient, paths)
}

// EnqueueFor 固定原生拖动开始时的账号；旧圆环不能替新登录账号发送文件。
func (m *Manager) EnqueueFor(expected Session, recipient Member, paths []string) (string, error) {
	return m.enqueue(expected, recipient, paths)
}
func (m *Manager) enqueue(expected Session, recipient Member, paths []string) (string, error) {
	session, store, err := m.current()
	if err != nil {
		return "", err
	}
	if expected.Token != "" && !expected.Same(session) {
		return "", fmt.Errorf("账号已切换，请重新拖动文件")
	}
	if recipient.UserID == "" || recipient.UserID == session.UserID || len(paths) == 0 || len(paths) > 100 {
		return "", fmt.Errorf("请选择成员和 1 至 100 个文件")
	}
	batch, err := randomID()
	if err != nil {
		return "", err
	}
	var jobs []Outgoing
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return "", fmt.Errorf("文件路径无效")
		}
		info, err := os.Stat(absolute)
		if err != nil {
			return "", fmt.Errorf("读取文件失败：%w", err)
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("请拖入文件；文件夹可先压缩为 ZIP 后发送")
		}
		name, err := safeName(info.Name())
		if err != nil {
			return "", err
		}
		request, err := randomID()
		if err != nil {
			return "", err
		}
		jobs = append(jobs, Outgoing{RequestID: request, BatchID: batch, RecipientID: recipient.UserID,
			RecipientName: memberName(recipient), FileName: name, LocalPath: absolute,
			ObjectPath: "发送的文件/" + time.Now().Format("2006-01-02") + "/" + request + "/" + name,
			Size:       info.Size(), ModifiedAt: info.ModTime(), State: "queued", CreatedAt: time.Now().UTC()})
	}
	if !m.same(session) {
		return "", fmt.Errorf("账号已切换，文件尚未发送")
	}
	if err = store.update(func(state *localState) {
		for _, job := range jobs {
			state.Outgoing[job.RequestID] = job
		}
	}); err != nil {
		return "", err
	}
	m.emit(session, "delivery:changed", nil)
	m.Wake()
	return batch, nil
}
func (m *Manager) SendSource(recipient string, source Source, fileName string, size int64) (string, error) {
	session, store, err := m.current()
	if err != nil {
		return "", err
	}
	request, err := randomID()
	if err != nil {
		return "", err
	}
	batch, err := randomID()
	if err != nil {
		return "", err
	}
	if recipient == "" || recipient == session.UserID || source.FileID == "" || source.Version < 0 || size < 0 {
		return "", fmt.Errorf("请选择有效成员和文件")
	}
	memberList, err := m.Members("")
	if err != nil {
		return "", err
	}
	recipientName := ""
	for _, member := range memberList {
		if member.UserID == recipient {
			recipientName = memberName(member)
			break
		}
	}
	if recipientName == "" {
		return "", fmt.Errorf("成员不可接收，请刷新后重新选择")
	}
	fileName, err = safeName(fileName)
	if err != nil {
		return "", err
	}
	if !m.same(session) {
		return "", fmt.Errorf("账号已切换")
	}
	job := Outgoing{RequestID: request, BatchID: batch, RecipientID: recipient, RecipientName: recipientName, Source: &source, FileName: fileName, Size: size, State: "queued", CreatedAt: time.Now().UTC()}
	if err = store.update(func(state *localState) { state.Outgoing[request] = job }); err != nil {
		return "", err
	}
	m.emit(session, "delivery:changed", nil)
	m.Wake()
	return batch, nil
}
func (m *Manager) Retry(request string) error {
	session, store, err := m.current()
	if err != nil {
		return err
	}
	job, exists := store.snapshot().Outgoing[request]
	if !exists || job.State == "sent" {
		return fmt.Errorf("这项发送记录不可重试")
	}
	job.State = "queued"
	job.Error = ""
	job.Attempts = 0
	job.RetryAt = time.Time{}
	err = store.update(func(state *localState) { state.Outgoing[request] = job })
	m.emit(session, "delivery:changed", nil)
	m.Wake()
	return err
}
func (m *Manager) Cancel(request string) error {
	session, store, err := m.current()
	if err != nil {
		return err
	}
	m.transferMu.Lock()
	defer m.transferMu.Unlock()
	job, exists := store.snapshot().Outgoing[request]
	if !exists || job.State == "sent" {
		return fmt.Errorf("这项发送已完成，请在历史记录中撤回")
	}
	job.State = "cancelled"
	job.Error = ""
	err = store.update(func(state *localState) { state.Outgoing[request] = job })
	m.emit(session, "delivery:changed", nil)
	return err
}

func (m *Manager) pollLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-ticker.C:
			if session, store, err := m.current(); err == nil {
				m.report(m.poll(session, store))
			}
		}
	}
}
func (m *Manager) poll(session Session, store *Store) error {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	rows, err := NewClient(session.BaseURL, session.Token).Pending(m.ctx)
	if err != nil {
		return err
	}
	if !m.same(session) {
		return nil
	}
	before := store.snapshot()
	ids := make([]string, 0)
	for id, row := range before.Records {
		if row.State == "pending" && len(ids) < 100 {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		updated, stateErr := NewClient(session.BaseURL, session.Token).States(m.ctx, ids)
		if stateErr == nil {
			rows = append(rows, updated...)
		}
	}
	if !m.same(session) {
		return nil
	}
	needsSave := false
	for _, row := range rows {
		if decorate(row, before.Records[row.DeliveryID]) != before.Records[row.DeliveryID] || !before.Noticed[row.DeliveryID] {
			needsSave = true
			break
		}
	}
	if !needsSave {
		return nil
	}
	var notices []Record
	changed := false
	err = store.update(func(state *localState) {
		for _, row := range rows {
			row = mergeRemote(row, state.Records[row.DeliveryID])
			if row != state.Records[row.DeliveryID] {
				changed = true
			}
			state.Records[row.DeliveryID] = row
			if !state.Noticed[row.DeliveryID] {
				changed = true
				state.Noticed[row.DeliveryID] = true
				if row.State == "pending" && row.NotifiedAt == "" && row.RecipientID == session.UserID && row.CanDownload {
					notices = append(notices, row)
				}
			}
		}
	})
	if err != nil {
		return err
	}
	settings := store.snapshot().Settings
	announced := map[string]bool{}
	for id, row := range before.Records {
		if before.Noticed[id] {
			announced[noticeKey(row)] = true
		}
	}
	for _, row := range notices {
		row = store.snapshot().Records[row.DeliveryID]
		if row.State != "pending" || !row.CanDownload {
			continue
		}
		if announced[noticeKey(row)] {
			continue
		}
		announced[noticeKey(row)] = true
		if m.same(session) && m.opts.Notify != nil {
			m.opts.Notify(row, settings, row.ReceiveMode == "" && settings.ReceiveMode == "ask")
		}
		m.emit(session, "delivery:received", row)
	}
	if changed {
		m.emit(session, "delivery:changed", nil)
		m.Wake()
	}
	return nil
}

func noticeKey(row Record) string {
	if row.BatchID == "" {
		return row.DeliveryID
	}
	return row.SenderID + "\n" + row.BatchID
}
func (m *Manager) workLoop() {
	defer m.wg.Done()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-ticker.C:
		}
		session, store, err := m.current()
		if err != nil {
			continue
		}
		state := store.snapshot()
		jobs := make([]Outgoing, 0, len(state.Outgoing))
		for _, job := range state.Outgoing {
			if job.State == "queued" || job.State == "waiting_network" && time.Now().After(job.RetryAt) {
				jobs = append(jobs, job)
			}
		}
		sort.Slice(jobs, func(i, j int) bool { return jobs[i].CreatedAt.Before(jobs[j].CreatedAt) })
		for _, job := range jobs {
			if !m.same(session) {
				break
			}
			m.sendJob(session, store, job)
		}
		if !m.same(session) {
			continue
		}
		state = store.snapshot()
		for _, row := range state.Records {
			if !m.same(session) {
				break
			}
			if row.State != "pending" || row.RecipientID != session.UserID {
				continue
			}
			mode := row.ReceiveMode
			if mode == "" {
				mode = state.Settings.ReceiveMode
			}
			if row.ReceiveMode == "" && oneOf(mode, "auto", "manual") {
				if mode, err = m.initialPreference(session, store, row.SenderID, mode); err != nil {
					m.report(err)
					continue
				}
			}
			row = store.snapshot().Records[row.DeliveryID]
			retry := store.snapshot().Downloads[row.DeliveryID]
			if row.LocalState == "waiting_network" && time.Now().Before(retry.RetryAt) {
				continue
			}
			requestedRetry := row.LocalState == "waiting_network" && !retry.Automatic
			if row.LocalState == "saved" && mode != "blocked" || (mode == "auto" || requestedRetry) && row.CanDownload && row.LocalState != "failed" && row.LocalState != "downloaded" {
				_, err = m.download(session, store, row.DeliveryID, mode == "auto" && !requestedRetry)
				m.report(err)
			}
		}
	}
}
func (m *Manager) sendJob(session Session, store *Store, job Outgoing) {
	m.transferMu.Lock()
	defer m.transferMu.Unlock()
	current := store.snapshot().Outgoing[job.RequestID]
	if current.State != "queued" && current.State != "waiting_network" {
		return
	}
	job = current
	job.State = "uploading"
	job.Error = ""
	if err := store.update(func(state *localState) { state.Outgoing[job.RequestID] = job }); err != nil {
		m.report(err)
		return
	}
	m.emit(session, "delivery:changed", nil)
	var err error
	if job.Source == nil {
		info, statErr := os.Stat(job.LocalPath)
		if statErr != nil || info.Size() != job.Size || !info.ModTime().Equal(job.ModifiedAt) {
			err = fmt.Errorf("文件已移动或修改，请重新选择文件发送")
		} else if m.opts.Upload == nil {
			err = fmt.Errorf("文件上传能力不可用")
		} else {
			var source Source
			source, err = m.opts.Upload(m.ctx, session, job, m.progress(session, "send", job.RequestID))
			if err == nil {
				job.Source = &source
				err = store.update(func(state *localState) { state.Outgoing[job.RequestID] = job })
			}
		}
	}
	if !m.same(session) {
		job.State = "queued"
		m.report(store.update(func(state *localState) { state.Outgoing[job.RequestID] = job }))
		return
	}
	var row Record
	if err == nil {
		row, err = NewClient(session.BaseURL, session.Token).Send(m.ctx, job)
	}
	if err != nil {
		job.State = "failed"
		job.Error = err.Error()
		job.Attempts++
		if transientSend(err) && job.Attempts < 6 {
			job.State = "waiting_network"
			job.RetryAt = time.Now().Add(time.Duration(15*(1<<min(job.Attempts-1, 5))) * time.Second)
		}
	} else {
		job.State = "sent"
		job.Error = ""
	}
	if saveErr := store.update(func(state *localState) {
		state.Outgoing[job.RequestID] = job
		if err == nil {
			state.Records[row.DeliveryID] = row
		}
	}); saveErr != nil {
		m.report(saveErr)
	}
	m.emit(session, "delivery:changed", nil)
}

func transientSend(err error) bool {
	var remote *HTTPError
	var connection *url.Error
	return errors.As(err, &connection) || errors.As(err, &remote) && (remote.Status == 0 || remote.Status == 429 || remote.Status >= 500 && remote.Code == 0)
}
func (m *Manager) progress(session Session, kind, id string) func(int64, int64) {
	var last time.Time
	return func(done, total int64) {
		if done != total && time.Since(last) < 200*time.Millisecond {
			return
		}
		last = time.Now()
		m.emit(session, "delivery:progress", map[string]any{"kind": kind, "id": id, "done": done, "total": total})
	}
}

func (m *Manager) Download(id string) (Record, error) {
	session, store, err := m.current()
	if err != nil {
		return Record{}, err
	}
	if err = store.update(func(state *localState) { delete(state.Downloads, id) }); err != nil {
		return Record{}, err
	}
	return m.download(session, store, id, false)
}

func (m *Manager) download(session Session, store *Store, id string, automatic bool) (Record, error) {
	m.transferMu.Lock()
	defer m.transferMu.Unlock()
	if !m.same(session) {
		return Record{}, fmt.Errorf("账号已切换，下载已停止")
	}
	row, exists := store.snapshot().Records[id]
	if !exists || row.RecipientID != session.UserID {
		return Record{}, fmt.Errorf("请刷新历史记录后再下载")
	}
	if !oneOf(row.State, "pending", "downloaded") || row.ReceiveMode == "blocked" || automatic && row.ReceiveMode != "auto" {
		return row, fmt.Errorf("接收方式或文件状态已经变化，请刷新记录")
	}
	client := NewClient(session.BaseURL, session.Token)
	if row.LocalPath != "" && (row.LocalState == "downloaded" || row.LocalState == "saved") {
		if info, statErr := os.Stat(row.LocalPath); statErr == nil && info.Size() == row.FileSize {
			if row.State == "downloaded" {
				return row, nil
			}
			return m.complete(session, store, client, row)
		}
	}
	ticket, err := client.download(m.ctx, id, automatic)
	if err != nil {
		return m.downloadFailed(session, store, id, automatic, err)
	}
	if !m.same(session) {
		return row, fmt.Errorf("账号已切换，下载已停止")
	}
	if err = store.update(func(state *localState) {
		row = state.Records[id]
		row.LocalState = "downloading"
		row.LocalError = ""
		state.Records[id] = row
	}); err != nil {
		return row, err
	}
	m.emit(session, "delivery:changed", nil)
	allowed := func() bool {
		latest := store.snapshot().Records[id]
		return m.same(session) && oneOf(latest.State, "pending", "downloaded") && latest.ReceiveMode != "blocked" && (!automatic || latest.ReceiveMode == "auto")
	}
	path, err := downloadFile(m.ctx, ticket, store.snapshot().Settings.SaveDir, allowed, m.progress(session, "receive", id))
	if err != nil {
		if !allowed() {
			err = fmt.Errorf("账号、接收方式或文件状态已变化，下载已停止")
		}
		return m.downloadFailed(session, store, id, automatic, err)
	}
	if err = store.update(func(state *localState) {
		row = state.Records[id]
		row.LocalPath = path
		row.LocalState = "saved"
		row.LocalError = ""
		state.Records[id] = row
		delete(state.Downloads, id)
	}); err != nil {
		os.Remove(path)
		return row, err
	}
	return m.complete(session, store, client, row)
}

func transientDownload(err error) bool {
	var network *downloadNetworkError
	var remote *HTTPError
	return errors.As(err, &network) || errors.As(err, &remote) && (remote.Status == 0 || remote.Status == 429 || remote.Status >= 500 && remote.Code == 0)
}

func (m *Manager) downloadFailed(session Session, store *Store, id string, automatic bool, cause error) (Record, error) {
	var row Record
	err := store.update(func(state *localState) {
		row = state.Records[id]
		row.LocalState = "failed"
		row.LocalError = cause.Error()
		retry := state.Downloads[id]
		retry.Attempts++
		retry.Automatic = automatic
		if m.same(session) && row.State == "pending" && row.ReceiveMode != "blocked" && transientDownload(cause) && retry.Attempts < 6 {
			row.LocalState = "waiting_network"
			retry.RetryAt = time.Now().Add(time.Duration(15*(1<<min(retry.Attempts-1, 5))) * time.Second)
		} else if transientDownload(cause) {
			row.LocalError = "下载多次中断，请检查网络后重新下载"
		}
		state.Records[id] = row
		state.Downloads[id] = retry
	})
	m.report(err)
	m.emit(session, "delivery:changed", nil)
	return row, cause
}

func (m *Manager) complete(session Session, store *Store, client *Client, row Record) (Record, error) {
	m.pollMu.Lock()
	defer m.pollMu.Unlock()
	if !m.same(session) {
		return row, fmt.Errorf("账号已切换，完成状态将在下次登录时同步")
	}
	remote, err := client.Action(m.ctx, row.DeliveryID, "complete")
	if err != nil {
		m.report(store.update(func(state *localState) {
			row = state.Records[row.DeliveryID]
			row.LocalState = "saved"
			row.LocalError = "文件已保存，完成状态待同步"
			state.Records[row.DeliveryID] = row
		}))
		m.emit(session, "delivery:changed", nil)
		return row, err
	}
	if err = store.update(func(state *localState) {
		row = mergeRemote(remote, state.Records[remote.DeliveryID])
		row.LocalState = "downloaded"
		row.LocalError = ""
		state.Records[row.DeliveryID] = row
		delete(state.Downloads, row.DeliveryID)
	}); err != nil {
		return row, err
	}
	_ = client.Seen(m.ctx, row.DeliveryID)
	m.emit(session, "delivery:completed", row)
	m.emit(session, "delivery:changed", nil)
	if m.same(session) && m.opts.Notify != nil {
		m.opts.Notify(row, store.snapshot().Settings, false)
	}
	return row, nil
}

func randomID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("创建发送标识：%w", err)
	}
	return hex.EncodeToString(value), nil
}
func oneOf(value string, values ...string) bool {
	for _, candidate := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
func memberName(member Member) string {
	if member.NickName != "" {
		return member.NickName
	}
	return member.UserName
}
