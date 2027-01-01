package server

import (
	"errors"
	"net/http"
	"time"

	"termote/internal/update"
)

// ── 手动更新（GitHub Release）───────────────────────────────────────────────

// handleUpdateCheck 返回版本检查快照；服务端缓存 10 分钟，多设备共用
// 一份 GitHub 请求（未认证限额 60 次/小时）。
func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.updates.Status(r.Context()))
}

// handleUpdateApply 下载并安装最新版本：二进制替换成功即返回（applied 为
// 新版本号），进程延迟 500ms 自行重启。前端轮询 /api/sessions 等新版本
// 上线即可。
func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	// 防重入：下载替换全程只能一个请求在跑。
	if !s.updating.CompareAndSwap(false, true) {
		writeErr(w, http.StatusConflict, errors.New("已有更新在进行"))
		return
	}
	defer s.updating.Store(false)
	rel, err := update.Apply(s.log)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"applied": rel.Tag})
	go func() {
		time.Sleep(500 * time.Millisecond) // 给响应留出写回时间再重启
		update.Restart(s.log)
	}()
}
