// Package attach 解析附件在磁盘上的存储路径。
// server（写入）与 claude 插件（发送时读路径）共用。
package attach

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
)

var safeNameRe = regexp.MustCompile(`[^a-zA-Z0-9._-]`)

// Upload 是附件引用（与 contract.Upload 字段一致，避免引 contract 依赖）。
type Upload struct {
	UploadID string
	Name     string
}

func Root() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".termote", "attachments")
}

// Path 返回附件路径：attachments/<sha(sessionID)[:24]>/<uploadId>-<name>。
func Path(sessionID string, u Upload) string {
	sum := sha256.Sum256([]byte(sessionID))
	session := hex.EncodeToString(sum[:])[:24]
	name := safeNameRe.ReplaceAllString(u.Name, "_")
	if len(name) > 120 {
		name = name[len(name)-120:]
	}
	if name == "" {
		name = "attachment"
	}
	return filepath.Join(Root(), session, u.UploadID+"-"+name)
}
