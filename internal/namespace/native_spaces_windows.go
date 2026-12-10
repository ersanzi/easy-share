package namespace

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// NativeSpaceCLSID 按原生根身份确定入口，不使用显示名或随机注册标识。
func NativeSpaceCLSID(identity string) (string, error) {
	decoded, err := hex.DecodeString(identity)
	if err != nil || len(decoded) != sha256.Size || strings.ToLower(identity) != identity {
		return "", fmt.Errorf("原生工作区身份无效")
	}
	hash := sha256.Sum256(append([]byte("EasyShare native workspace\x00"), decoded...))
	hash[6] = hash[6]&0x0f | 0x50
	hash[8] = hash[8]&0x3f | 0x80
	return fmt.Sprintf("{%X-%X-%X-%X-%X}", hash[:4], hash[4:6], hash[6:8], hash[8:10], hash[10:16]), nil
}

// NativeSpaceEntry 只为已通过空间/写回能力闸门的协同本机根提供文件系统委托。
func NativeSpaceEntry(icon, identity, root, userID, name, subtitle string, readOnly bool) (Entry, error) {
	clsid, err := NativeSpaceCLSID(identity)
	if err != nil {
		return Entry{}, err
	}
	volume := filepath.VolumeName(root)
	if !filepath.IsAbs(root) || len(volume) != 2 || volume[1] != ':' || filepath.Dir(root) == root || userID == "" || strings.TrimSpace(name) == "" {
		return Entry{}, fmt.Errorf("原生工作区入口必须绑定账号与本机目录")
	}
	return Entry{CLSID: clsid, Name: name, Description: "EasyShare 协同工作区", IconPath: icon,
		TargetPath: root, UserID: userID, Subtitle: subtitle, SortOrderIndex: 65,
		writableFilesystem: !readOnly, nativeIdentity: identity}, nil
}

// OwnedNativeEntries 只发现本数据目录内、带本产品身份标记且标识可复算的入口。
// 启动/登出仅撤去 Shell 入口，不注销 CFAPI 根或删除本机字节。
func OwnedNativeEntries(dataRoot string) ([]Entry, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Classes\CLSID`, registry.ENUMERATE_SUB_KEYS)
	if err == registry.ErrNotExist {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := key.ReadSubKeyNames(-1)
	key.Close()
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, name := range names {
		path := `Software\Classes\CLSID\` + name
		entryKey, err := registry.OpenKey(registry.CURRENT_USER, path, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		identity, _, markerErr := entryKey.GetStringValue("EasyShareWorkspaceIdentity")
		entryKey.Close()
		if markerErr != nil {
			continue
		}
		clsid, err := NativeSpaceCLSID(identity)
		if err != nil || !strings.EqualFold(clsid, name) {
			continue
		}
		bag, err := registry.OpenKey(registry.CURRENT_USER, path+`\Instance\InitPropertyBag`, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		target, _, err := bag.GetStringValue("TargetFolderPath")
		bag.Close()
		if err == nil && strings.EqualFold(filepath.Clean(target), filepath.Join(dataRoot, "cloud-drive", identity)) {
			entries = append(entries, Entry{CLSID: clsid})
		}
	}
	return entries, nil
}
