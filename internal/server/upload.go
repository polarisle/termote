// upload.go：附件上传。文件落在 Mac 上（~/.termote/attachments），发送时由
// claude 插件把路径贴进消息（Claude 按路径读取）。一周后自动清理。
package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"termote/internal/attach"
	"termote/internal/contract"
)

const maxUploadBytes = 20 * 1024 * 1024

var (
	uploadMu    sync.Mutex
	lastCleanup time.Time
)

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	sessionID := r.FormValue("sessionId")
	if sessionID == "" {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("missing sessionId"))
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer file.Close()

	ref := contract.Upload{UploadID: randomID(), Name: header.Filename}
	if len(ref.Name) > 255 {
		ref.Name = ref.Name[:255]
	}
	path := attach.Path(sessionID, attach.Upload{UploadID: ref.UploadID, Name: ref.Name})
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	n, err := io.Copy(out, io.LimitReader(file, maxUploadBytes+1))
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(path)
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if n > maxUploadBytes {
		_ = os.Remove(path)
		writeErr(w, http.StatusBadRequest, fmt.Errorf("每个附件最大 20 MiB"))
		return
	}
	cleanupOld()
	writeJSON(w, http.StatusOK, map[string]any{"uploadId": ref.UploadID, "name": ref.Name})
}

func cleanupOld() {
	uploadMu.Lock()
	if time.Since(lastCleanup) < time.Hour {
		uploadMu.Unlock()
		return
	}
	lastCleanup = time.Now()
	uploadMu.Unlock()
	root := attach.Root()
	sessions, err := os.ReadDir(root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-7 * 24 * time.Hour)
	for _, se := range sessions {
		if !se.IsDir() {
			continue
		}
		files, err := os.ReadDir(filepath.Join(root, se.Name()))
		if err != nil {
			continue
		}
		for _, f := range files {
			info, err := f.Info()
			if err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(root, se.Name(), f.Name()))
			}
		}
	}
}
