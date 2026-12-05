package drive

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// NewScopedSessionStore 以控制面和不可变账号 ID 隔离断点；旧无归属快照不会被认领。
func NewScopedSessionStore(dir, authority, subject string) *SessionStore {
	if strings.TrimSpace(subject) == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(strings.TrimRight(authority, "/") + "\x00" + subject))
	return NewSessionStore(filepath.Join(dir, hex.EncodeToString(sum[:])))
}
