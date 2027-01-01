package update

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
)

// AgentLabel 是 launchd LaunchAgent 的标签，与 cmd/termote/setup.go
// 写入 plist 的 Label 保持一致。
const AgentLabel = "dev.termote"

// Restart 重启服务完成更新：
// launchd 托管的实例（本进程即 agent 作业）直接退出，KeepAlive 会拉起
// 磁盘上已替换的新二进制；其余（start 拉起的裸后台进程、前台运行）先脱离
// 终端拉起新二进制再退出——新进程的监听重试（main.go listenRetry）会
// 等到旧进程释放端口。
func Restart(log *slog.Logger) {
	if managedByLaunchd() {
		log.Info("更新完成，退出等待 launchd 拉起新版本")
		os.Exit(0)
	}
	if err := spawnDetached(); err != nil {
		// 拉起失败不退出：当前进程继续跑旧代码（磁盘上已是新版本），
		// 下次 start / 重启自然生效。
		log.Error("拉起新版本失败，继续运行当前版本", "error", err)
		return
	}
	log.Info("更新完成，退出旧进程")
	os.Exit(0)
}

// pidRe 匹配 launchctl list 输出里的 `"PID" = 12345;` 行。
var pidRe = regexp.MustCompile(`"PID"\s*=\s*(\d+)`)

// managedByLaunchd 判断本进程是否就是 launchd 的 AgentLabel 作业：
// launchctl list 输出的 PID 等于自身 pid。其余情形（作业未加载、
// 作业在跑但不是本进程）都按非托管处理。
func managedByLaunchd() bool {
	out, err := exec.Command("launchctl", "list", AgentLabel).CombinedOutput()
	if err != nil {
		return false
	}
	m := pidRe.FindSubmatch(out)
	m2, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return false
	}
	return m2 == os.Getpid()
}

// spawnDetached 脱离终端拉起当前路径上（已替换为新版本的）二进制：独立
// 进程组、输出追加 ~/.termote/termote.log，并透传原命令行参数（--addr 等）。
// 与 cmd/termote/setup.go 的后台启动行为一致。
func spawnDetached() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	home, _ := os.UserHomeDir()
	_ = os.MkdirAll(filepath.Join(home, ".termote"), 0o700)
	logf, err := os.OpenFile(filepath.Join(home, ".termote", "termote.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr = logf, logf
	// 独立进程组：退出终端 / 父进程不影响新实例。
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}
