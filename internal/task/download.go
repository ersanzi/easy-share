package task

import (
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"time"
)

// 下载检查点只记录已刷盘的前缀，不保存令牌、签名地址或可任意改写的目标路径。
type downloadCheckpoint struct {
	Schema   int    `json:"schema"`
	Identity string `json:"identity"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	ETag     string `json:"etag,omitempty"`
}

// DownloadPartial 由同一任务领取者独占，检查点绑定完整意图和稳定账号归属。
type DownloadPartial struct {
	file       *os.File
	name       string
	checkpoint string
	identity   string
	target     string
	parent     string
	total      int64
	written    int64
	saved      int64
	etag       string
	sha        hash.Hash
	md5        hash.Hash
	savedAt    time.Time
	verified   bool
	verifiedNS int64
}

const downloadCheckpointBytes = 8 << 20
const downloadCheckpointInterval = 2 * time.Second

var ErrDownloadPartialChanged = errors.New("下载片段已变化，请重新下载")
var errDownloadCheckpointInvalid = errors.New("下载检查点无效")

func downloadPaths(value Task) (name, checkpoint, identity string, err error) {
	name, checkpoint, identity, err = downloadArtifactPaths(value)
	if err != nil {
		return "", "", "", err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(value.Resume.TargetPath))
	if err != nil {
		return "", "", "", err
	}
	if parent != value.Resume.TargetParent {
		return "", "", "", ErrTargetChanged
	}
	return name, checkpoint, identity, nil
}

// 纯路径派生供权限检查共用，不能因目录暂不可达而把缓存错误降级为无归属。
func downloadArtifactPaths(value Task) (name, checkpoint, identity string, err error) {
	if value.Kind != KindCloudDownload || value.Resume == nil || value.ID == "" || value.OwnerID == "" {
		return "", "", "", ErrInvalidTask
	}
	if err = value.Resume.Validate(value.Kind, value.TotalBytes); err != nil {
		return "", "", "", err
	}
	data, err := json.Marshal(struct {
		ID     string       `json:"id"`
		Owner  string       `json:"owner"`
		Intent ResumeIntent `json:"intent"`
	}{value.ID, value.OwnerID, *value.Resume})
	if err != nil {
		return "", "", "", err
	}
	sum := sha256.Sum256(data)
	identity = hex.EncodeToString(sum[:])
	name = filepath.Join(value.Resume.TargetParent, ".easyshare-download-"+identity[:32]+".part")
	return name, name + ".json", identity, nil
}

// DownloadArtifactPaths 只供 Core 关联下载归属，不能将元数据地址直接交给页面。
func DownloadArtifactPaths(value Task) ([]string, error) {
	name, checkpoint, _, err := downloadArtifactPaths(value)
	if err != nil {
		return nil, err
	}
	return []string{name, checkpoint}, nil
}

// 打开后还要比较路径身份；既有符号链接或非普通文件不能作为下载临时正文。
func openDownloadFile(name string, flags int) (*os.File, error) {
	before, err := os.Lstat(name)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if before != nil && !before.Mode().IsRegular() {
		return nil, fmt.Errorf("下载临时路径不是普通文件")
	}
	file, err := os.OpenFile(name, flags, 0600)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	current, pathErr := os.Lstat(name)
	if err != nil || pathErr != nil || !after.Mode().IsRegular() || !current.Mode().IsRegular() || !os.SameFile(after, current) || before != nil && !os.SameFile(before, after) {
		file.Close()
		return nil, fmt.Errorf("下载临时路径已变化")
	}
	return file, nil
}

func readDownloadCheckpoint(name, identity string, total int64) (downloadCheckpoint, error) {
	file, err := openDownloadFile(name, os.O_RDONLY)
	if err != nil {
		return downloadCheckpoint{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil {
		return downloadCheckpoint{}, err
	}
	var value downloadCheckpoint
	if len(data) > 4096 || json.Unmarshal(data, &value) != nil || value.Schema != 1 || value.Identity != identity || value.Bytes < 0 || value.Bytes > total || !validDigest(value.SHA256, 32) {
		return downloadCheckpoint{}, errDownloadCheckpointInvalid
	}
	return value, nil
}

// OpenDownloadPartial 重算已确认前缀的摘要；崩溃后多出的未确认尾部一律丢弃。
// 检查点缺失、过时或前缀损坏时安全从零开始，不能根据临时文件长度猜测续传位置。
func OpenDownloadPartial(ctx context.Context, value Task) (*DownloadPartial, error) {
	name, checkpoint, identity, err := downloadPaths(value)
	if err != nil {
		return nil, err
	}
	file, err := openDownloadFile(name, os.O_RDWR|os.O_CREATE)
	if err != nil {
		return nil, fmt.Errorf("打开下载片段：%w", err)
	}
	partial := &DownloadPartial{file: file, name: name, checkpoint: checkpoint, identity: identity,
		target: value.Resume.TargetPath, parent: value.Resume.TargetParent, total: value.TotalBytes, sha: sha256.New(), md5: md5.New(), savedAt: time.Now()}
	state, stateErr := readDownloadCheckpoint(checkpoint, identity, partial.total)
	if stateErr != nil && !errors.Is(stateErr, os.ErrNotExist) && !errors.Is(stateErr, errDownloadCheckpointInvalid) {
		file.Close()
		return nil, fmt.Errorf("读取下载检查点：%w", stateErr)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	valid := stateErr == nil && info.Size() >= state.Bytes
	if valid {
		_, err = io.CopyN(io.MultiWriter(partial.sha, partial.md5), &contextReader{ctx: ctx, reader: file}, state.Bytes)
		if err != nil {
			file.Close()
			return nil, fmt.Errorf("核验下载片段：%w", err)
		}
		valid = hex.EncodeToString(partial.sha.Sum(nil)) == state.SHA256
	}
	if !valid {
		state = downloadCheckpoint{}
		partial.sha.Reset()
		partial.md5.Reset()
	}
	if err = ctx.Err(); err != nil {
		file.Close()
		return nil, err
	}
	if err = file.Truncate(state.Bytes); err == nil {
		_, err = file.Seek(state.Bytes, io.SeekStart)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	partial.written, partial.saved, partial.etag = state.Bytes, state.Bytes, state.ETag
	if err = partial.Checkpoint(); err != nil {
		file.Close()
		return nil, err
	}
	return partial, nil
}

func (p *DownloadPartial) Offset() int64        { return p.written }
func (p *DownloadPartial) Total() int64         { return p.total }
func (p *DownloadPartial) ETag() string         { return p.etag }
func (p *DownloadPartial) PrefixSHA256() string { return hex.EncodeToString(p.sha.Sum(nil)) }
func (p *DownloadPartial) MD5() string          { return hex.EncodeToString(p.md5.Sum(nil)) }

// SetETag 在接收正文前保存存储验证器，后续 Range 不能拼到另一份正文上。
func (p *DownloadPartial) SetETag(value string) error {
	if p.etag == value {
		return nil
	}
	p.etag = value
	return p.Checkpoint()
}

func (p *DownloadPartial) Write(buffer []byte) (int, error) {
	if int64(len(buffer)) > p.total-p.written {
		return 0, fmt.Errorf("下载内容超过预期长度")
	}
	n, err := p.file.Write(buffer)
	if n > 0 {
		p.verified = false
		p.sha.Write(buffer[:n])
		p.md5.Write(buffer[:n])
		p.written += int64(n)
	}
	if err == nil && n != len(buffer) {
		err = io.ErrShortWrite
	}
	if err == nil && (p.written-p.saved >= downloadCheckpointBytes || time.Since(p.savedAt) >= downloadCheckpointInterval) {
		err = p.Checkpoint()
	}
	return n, err
}

// 先同步正文，再原子替换元数据；电源中断只会回退到上次确认的前缀。
func (p *DownloadPartial) Checkpoint() error {
	if err := p.checkPath(); err != nil {
		return err
	}
	if err := p.file.Sync(); err != nil {
		return fmt.Errorf("保存下载正文：%w", err)
	}
	state := downloadCheckpoint{Schema: 1, Identity: p.identity, Bytes: p.written, SHA256: p.PrefixSHA256(), ETag: p.etag}
	data, err := json.Marshal(state)
	if err == nil {
		err = writeAtomic(p.checkpoint, ".easyshare-download-checkpoint-*.tmp", data)
	}
	if err != nil {
		return fmt.Errorf("保存下载检查点：%w", err)
	}
	p.saved, p.savedAt = p.written, time.Now()
	return nil
}

func (p *DownloadPartial) Close() error { return p.file.Close() }

func (p *DownloadPartial) checkPath() error {
	parent, err := filepath.EvalSymlinks(filepath.Dir(p.name))
	if err != nil || parent != p.parent {
		return ErrTargetChanged
	}
	current, err := os.Lstat(p.name)
	opened, openErr := p.file.Stat()
	if err != nil || openErr != nil || !current.Mode().IsRegular() || !os.SameFile(current, opened) {
		return ErrDownloadPartialChanged
	}
	return nil
}

// Verify 在落位前读取实际磁盘正文，避免传输期间对临时文件的外部修改漏过流式摘要。
func (p *DownloadPartial) Verify(ctx context.Context) error {
	if err := p.checkPath(); err != nil {
		return err
	}
	fingerprint, err := Fingerprint(ctx, p.name)
	if err != nil {
		if errors.Is(err, ErrSourceChanged) {
			return ErrDownloadPartialChanged
		}
		return err
	}
	if fingerprint.Size != p.total || fingerprint.SHA256 != p.PrefixSHA256() {
		return ErrDownloadPartialChanged
	}
	if err := p.checkPath(); err != nil {
		return err
	}
	p.verified, p.verifiedNS = true, fingerprint.ModifiedNS
	return nil
}

// Commit 在调用方重新核验权限和目标后原子落位；回执确认前保留完整检查点。
func (p *DownloadPartial) Commit() error {
	if p.written != p.total {
		return fmt.Errorf("下载尚未完整，不能落位")
	}
	current, err := p.file.Stat()
	if err != nil {
		return err
	}
	if !p.verified || current.Size() != p.total || current.ModTime().UnixNano() != p.verifiedNS {
		return ErrDownloadPartialChanged
	}
	if err := p.Checkpoint(); err != nil {
		return err
	}
	if err := p.file.Close(); err != nil {
		return err
	}
	if err := replaceHistoryFile(p.name, p.target); err != nil {
		return fmt.Errorf("落位下载文件：%w", err)
	}
	return nil
}

// DownloadCommitted 处理落位成功但任务完成回执丢失，旧对象没有 MD5 时也能核验。
func DownloadCommitted(ctx context.Context, value Task) (bool, error) {
	_, checkpoint, identity, err := downloadPaths(value)
	if err != nil {
		return false, err
	}
	state, err := readDownloadCheckpoint(checkpoint, identity, value.TotalBytes)
	if err != nil || state.Bytes != value.TotalBytes {
		return false, nil
	}
	fingerprint, err := Fingerprint(ctx, value.Resume.TargetPath)
	return err == nil && fingerprint.Exists && fingerprint.Size == state.Bytes && fingerprint.SHA256 == state.SHA256, err
}

// CleanupDownloadPartial 只删这项持久意图派生出的两条路径，保留已落位的用户文件。
func CleanupDownloadPartial(value Task) error {
	name, checkpoint, _, err := downloadPaths(value)
	if err != nil {
		return err
	}
	var failures []error
	for _, path := range []string{name, checkpoint} {
		if err = os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// CleanupEndedDownloadPartials 供启动和清历史使用，活执行者及用户暂停的片段仍保留。
func (s *Store) CleanupEndedDownloadPartials() error {
	if err := s.PersistenceError(); err != nil {
		return err
	}
	s.mutex.RLock()
	var values []Task
	for _, value := range s.tasks {
		if value.Kind == KindCloudDownload && value.Resume != nil && value.ControlRequested == "" &&
			(value.Hidden || value.Status == StatusCompleted || value.Status == StatusCancelled) {
			values = append(values, cloneTask(value))
		}
	}
	s.mutex.RUnlock()
	var failures []error
	for _, value := range values {
		if !executionAlive(value) {
			if err := CleanupDownloadPartial(value); err != nil {
				failures = append(failures, fmt.Errorf("任务 %s：%w", value.ID, err))
			}
		}
	}
	return errors.Join(failures...)
}
