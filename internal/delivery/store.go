package delivery

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type downloadRetry struct {
	Attempts  int       `json:"attempts"`
	RetryAt   time.Time `json:"retryAt"`
	Automatic bool      `json:"automatic"`
}

type localState struct {
	Settings  Settings                 `json:"settings"`
	Records   map[string]Record        `json:"records"`
	Noticed   map[string]bool          `json:"noticed"`
	Outgoing  map[string]Outgoing      `json:"outgoing"`
	Downloads map[string]downloadRetry `json:"downloads"`
}
type Store struct {
	mu    sync.RWMutex
	path  string
	state localState
}

// 每个控制面与账号使用不同历史文件；令牌和密码不参与持久化。
func OpenStore(directory string, session Session, defaults Settings) (*Store, error) {
	hash := sha256.Sum256([]byte(session.BaseURL + "\n" + session.UserID))
	path := filepath.Join(directory, "member-delivery", hex.EncodeToString(hash[:])+".json")
	state := localState{Settings: defaults}
	data, err := os.ReadFile(path)
	if err == nil {
		if err = json.Unmarshal(data, &state); err != nil {
			return nil, fmt.Errorf("读取收发历史：%w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取收发历史：%w", err)
	}
	if state.Settings.ReceiveMode == "" {
		state.Settings.ReceiveMode = "ask"
	}
	if state.Settings.SaveDir == "" {
		state.Settings.SaveDir = defaults.SaveDir
	}
	if state.Settings.Shortcut == "" {
		state.Settings.Shortcut = defaults.Shortcut
	}
	if state.Records == nil {
		state.Records = map[string]Record{}
	}
	if state.Noticed == nil {
		state.Noticed = map[string]bool{}
	}
	if state.Outgoing == nil {
		state.Outgoing = map[string]Outgoing{}
	}
	if state.Downloads == nil {
		state.Downloads = map[string]downloadRetry{}
	}
	// 重启不能把正在下载当作已经完成；已发布的本机路径保留以便回执重试。
	for id, row := range state.Records {
		if row.LocalState == "downloading" {
			row.LocalState = "interrupted"
			row.LocalError = "上次下载被中断，可以重新下载"
			state.Records[id] = row
		}
	}
	for id, job := range state.Outgoing {
		if job.State == "uploading" {
			job.State = "queued"
			state.Outgoing[id] = job
		}
	}
	return &Store{path: path, state: state}, nil
}

func (s *Store) snapshot() localState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	value := s.state
	value.Records = copyMap(value.Records)
	value.Noticed = copyMap(value.Noticed)
	value.Outgoing = copyMap(value.Outgoing)
	value.Downloads = copyMap(value.Downloads)
	return value
}
func copyMap[T any](source map[string]T) map[string]T {
	result := make(map[string]T, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

// 先持久化完整新状态，再替换内存；磁盘失败不能让界面报告偏好已保存。
func (s *Store) update(change func(*localState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	value := s.state
	value.Records = copyMap(value.Records)
	value.Noticed = copyMap(value.Noticed)
	value.Outgoing = copyMap(value.Outgoing)
	value.Downloads = copyMap(value.Downloads)
	change(&value)
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("编码收发历史：%w", err)
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("创建收发历史目录：%w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(s.path), ".delivery-*.tmp")
	if err != nil {
		return fmt.Errorf("保存收发历史：%w", err)
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("写入收发历史：%w", err)
	}
	if err = os.Rename(temp, s.path); err != nil {
		return fmt.Errorf("发布收发历史：%w", err)
	}
	s.state = value
	return nil
}
