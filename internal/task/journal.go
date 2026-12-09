package task

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

// 进度只追加真实变化；每 512 条或 4 MiB 把完整状态压成一个检查点。
const journalCheckpointRecords = 512
const journalCheckpointBytes = 4 << 20
const journalMaxRecordBytes = 8 << 20

type journalState struct {
	sequence uint64
	records  int
	bytes    int64
}

type journalRecord struct {
	Schema   int             `json:"schema"`
	Sequence uint64          `json:"sequence"`
	Changes  json.RawMessage `json:"changes"`
	Digest   string          `json:"sha256"`
}

var errJournalTail = errors.New("任务日志末尾记录不完整")

func journalDigest(record journalRecord) string {
	hash := sha256.New()
	fmt.Fprintf(hash, "%d:%d:", record.Schema, record.Sequence)
	hash.Write(record.Changes)
	return hex.EncodeToString(hash.Sum(nil))
}

// appendJournalLocked 调用方持有状态锁和持久化锁；成功刷盘前不改变内存。
func (s *Store) appendJournalLocked(changes map[string]*Task) error {
	if s.persistError != nil {
		return s.persistError
	}
	if s.journal.records >= journalCheckpointRecords || s.journal.bytes >= journalCheckpointBytes {
		if err := s.checkpointLocked(); err != nil {
			return fmt.Errorf("任务检查点失败：%w", err)
		}
	}
	payload, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	record := journalRecord{Schema: 1, Sequence: s.journal.sequence + 1, Changes: payload}
	record.Digest = journalDigest(record)
	encoded, err := json.Marshal(record)
	if err != nil {
		return err
	}
	if len(encoded)+1 > journalMaxRecordBytes {
		return fmt.Errorf("任务日志记录超过上限")
	}
	encoded = append(encoded, '\n')
	name := s.persistPath + ".journal"
	file, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	if info.Size() != s.journal.bytes {
		file.Close()
		s.persistError = fmt.Errorf("任务日志被其他进程修改，请重新启动后恢复")
		return s.persistError
	}
	n, writeErr := file.Write(encoded)
	if writeErr == nil && n != len(encoded) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	closeErr := file.Close()
	if writeErr == nil {
		writeErr = closeErr
	}
	if writeErr != nil {
		// 失败记录必须撤掉，否则后续成功变更会被放在一个坏尾巴后面。
		rollbackErr := truncateJournal(name, info.Size())
		if rollbackErr != nil {
			s.persistError = fmt.Errorf("任务日志写入失败且无法回滚：%w", errors.Join(writeErr, rollbackErr))
			return s.persistError
		}
		return writeErr
	}
	s.journal.sequence = record.Sequence
	s.journal.records++
	s.journal.bytes += int64(len(encoded))
	return nil
}

// replayJournalLocked 只接受校验完整且连续的记录；仅裁掉没有换行的崩溃尾部。
// 中间损坏、摘要不符或未知 schema 保留原件并报错，不能偷偷丢任务。
func (s *Store) replayJournalLocked(recovered map[string]Task) error {
	name := s.persistPath + ".journal"
	file, err := os.Open(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), journalMaxRecordBytes)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		if index := bytes.IndexByte(data, '\n'); index >= 0 {
			return index + 1, data[:index], nil
		}
		if atEOF && len(data) > 0 {
			return 0, nil, errJournalTail
		}
		return 0, nil, nil
	})
	var state journalState
	for scanner.Scan() {
		var record journalRecord
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			file.Close()
			return fmt.Errorf("任务日志第 %d 条损坏：%w", state.records+1, err)
		}
		if record.Schema != 1 || record.Sequence != state.sequence+1 || record.Digest != journalDigest(record) {
			file.Close()
			return fmt.Errorf("任务日志第 %d 条校验失败", state.records+1)
		}
		var changes map[string]*Task
		if err := json.Unmarshal(record.Changes, &changes); err != nil || len(changes) == 0 {
			file.Close()
			return fmt.Errorf("任务日志第 %d 条内容无效", state.records+1)
		}
		for id, value := range changes {
			if id == "" || value != nil && (value.ID != id || !validKind(value.Kind) || !validStatus(value.Status) || !validDirection(value.Direction) || !validControlAction(value.ControlRequested) || !validProgress(*value)) {
				file.Close()
				return fmt.Errorf("任务日志第 %d 条任务无效", state.records+1)
			}
			if value == nil {
				delete(recovered, id)
			} else {
				recovered[id] = *value
			}
		}
		state.sequence, state.records = record.Sequence, state.records+1
		state.bytes += int64(len(scanner.Bytes()) + 1)
	}
	readErr := scanner.Err()
	closeErr := file.Close()
	if errors.Is(readErr, errJournalTail) {
		if err := truncateJournal(name, state.bytes); err != nil {
			return fmt.Errorf("修复任务日志不完整尾部失败：%w", err)
		}
	} else if readErr != nil {
		return readErr
	}
	if closeErr != nil {
		return closeErr
	}
	s.journal = state
	return nil
}

func truncateJournal(name string, size int64) error {
	file, err := os.OpenFile(name, os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = file.Truncate(size); err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}
