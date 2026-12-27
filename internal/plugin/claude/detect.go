// detect.go：tty → 前台 claude 进程 → session registry → transcript 文件。
// 逻辑移植自 afkterm server/claude-session.ts（MIT）。
package claude

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Process 是 ps 里的一行。
type Process struct {
	PID     int
	TTY     string
	Started string // ps -o lstart= 在 TZ=UTC 下的输出（registry 同格式）
	Command string
}

var psRowRe = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\S+)\s+(-?\d+)\s+(-?\d+)\s+(\w+\s+\w+\s+\d+\s+[\d:]+\s+\d+)\s+(.+?)\s*$`)

const psFields = "pid=,ppid=,tty=,tpgid=,pgid=,lstart=,comm="

// ForegroundClaude 找出某 tty 上前台进程组里的 claude。
func ForegroundClaude(ctx context.Context, tty string) (*Process, error) {
	m := PsForeground(ctx, []string{tty})
	if p, ok := m[tty]; ok {
		return p, nil
	}
	return nil, nil
}

// PsForeground 一次 ps 调用找出多个 tty 上前台进程组里的 claude
// （覆盖 caffeinate 等包装器启动的情况，jobName 看不到 claude）。
func PsForeground(ctx context.Context, ttys []string) map[string]*Process {
	var names []string
	byName := map[string]string{}
	for _, tty := range ttys {
		if !strings.HasPrefix(tty, "/dev/ttys") {
			continue
		}
		name := strings.TrimPrefix(tty, "/dev/")
		if _, done := byName[name]; !done {
			byName[name] = tty
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	args := []string{}
	for _, n := range names {
		args = append(args, "-t", n)
	}
	args = append(args, "-o", psFields)
	cmd := exec.CommandContext(ctx, "/bin/ps", args...)
	cmd.Env = append(os.Environ(), "TZ=UTC")
	out, err := cmd.Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	found := map[string]*Process{}
	for _, line := range strings.Split(string(out), "\n") {
		m := psRowRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		pid, tpgid, pgid := atoi(m[1]), atoi(m[4]), atoi(m[5])
		if pid != tpgid || pid != pgid {
			continue // 不是前台进程组组长
		}
		cmdName := m[7]
		if cmdName != "claude" && !strings.HasSuffix(cmdName, "/claude") {
			continue
		}
		tty, ok := byName[m[3]]
		if !ok {
			continue
		}
		found[tty] = &Process{
			PID:     pid,
			TTY:     tty,
			Started: strings.Join(strings.Fields(m[6]), " "),
			Command: cmdName,
		}
	}
	return found
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return -1
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// ── session registry ─────────────────────────────────────────────────────────

// registry 是 ~/.claude/sessions/<pid>.json，Claude Code 自己写的。
type registry struct {
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	ProcStart string `json:"procStart"`
	Status    string `json:"status"` // busy | idle | shell
}

// configRoot 解析 Claude 配置目录。
// TODO: 读取 claude 进程自身的 CLAUDE_CONFIG_DIR（afkterm 用 sysctl KERN_PROCARGS 读
// 目标进程环境）；v1 用本进程环境 + 默认 ~/.claude。
func configRoot() string {
	if v := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); v != "" {
		if strings.HasPrefix(v, "~/") {
			home, _ := os.UserHomeDir()
			return filepath.Join(home, v[2:])
		}
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude")
}

// RegistryFor 读取并校验某进程的 registry（pid 与启动时间都要对上）。
func RegistryFor(pid int) (*registry, error) {
	root := configRoot()
	if root == "" {
		return nil, fmt.Errorf("no claude config dir")
	}
	data, err := os.ReadFile(filepath.Join(root, "sessions", fmt.Sprintf("%d.json", pid)))
	if err != nil {
		return nil, err
	}
	var r registry
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ── transcript 定位与缓存 ────────────────────────────────────────────────────

type located struct {
	at   time.Time
	path string // 空表示没找到
	id   string
}

var (
	locateMu   sync.Mutex
	locatedMap = map[int]located{} // pid → 最近一次定位结果
)

// Locate 返回该进程的 transcript 路径与会话 ID。定位要 lsof/扫目录，结果缓存 5s。
func Locate(p *Process) (string, string, bool) {
	locateMu.Lock()
	if hit, seen := locatedMap[p.PID]; seen && time.Since(hit.at) < 5*time.Second {
		locateMu.Unlock()
		return hit.path, hit.id, hit.path != ""
	}
	locateMu.Unlock()

	r, err := RegistryFor(p.PID)
	var path, id string
	if err == nil && r.PID == p.PID && normalizeStart(r.ProcStart) == normalizeStart(p.Started) && r.SessionID != "" {
		id = r.SessionID
		// 首选：projects/<cwd 非字母数字替换为 ->/<sessionId>.jsonl
		preferred := filepath.Join(configRoot(), "projects", munge(r.CWD), r.SessionID+".jsonl")
		if _, err := os.Stat(preferred); err == nil {
			path = preferred
		} else {
			path = searchTranscript(r.SessionID)
		}
	}
	locateMu.Lock()
	locatedMap[p.PID] = located{at: time.Now(), path: path, id: id}
	if len(locatedMap) > 64 {
		for k := range locatedMap {
			delete(locatedMap, k)
			break
		}
	}
	locateMu.Unlock()
	return path, id, path != ""
}

func normalizeStart(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func munge(cwd string) string {
	var b strings.Builder
	for _, c := range cwd {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteRune(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func searchTranscript(sessionID string) string {
	projects := filepath.Join(configRoot(), "projects")
	entries, err := os.ReadDir(projects)
	if err != nil {
		return ""
	}
	if len(entries) > 2000 {
		entries = entries[:2000]
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(projects, e.Name(), sessionID+".jsonl")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// TailTranscript 读 transcript 的末尾（最多 2MB），截断到完整行。
func TailTranscript(path string) (text string, version string, partial bool, err error) {
	f, err := os.Stat(path)
	if err != nil {
		return "", "", false, err
	}
	version = fmt.Sprintf("%d:%d", f.Size(), f.ModTime().UnixMilli())
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false, err
	}
	if len(data) > 2*1024*1024 {
		data = data[len(data)-2*1024*1024:]
		if i := strings.IndexByte(string(data), '\n'); i >= 0 {
			data = data[i+1:]
		}
		partial = true
	}
	return string(data), version, partial, nil
}
