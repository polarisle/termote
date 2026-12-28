// setup：launchd 开机自启与服务启停（autostart on/off、start/stop）。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// LaunchAgent 配置模板：RunAtLoad 开机启动，KeepAlive 异常退出自动拉起，
// 输出落 ~/.termote/termote.log。三个 %s 依次为二进制路径与日志目录。
const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>dev.termote</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
    </array>
    <key>RunAtLoad</key><true/>
    <key>KeepAlive</key><true/>
    <key>StandardOutPath</key><string>%s/termote.log</string>
    <key>StandardErrorPath</key><string>%s/termote.log</string>
</dict>
</plist>
`

// autostartOn 安装 launchd LaunchAgent（~/Library/LaunchAgents/dev.termote.plist），
// 指向当前二进制并立即加载。先 unload 再 load，重装时旧实例即刻被替换。
func autostartOn() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	home, _ := os.UserHomeDir()
	state := filepath.Join(home, ".termote")
	_ = os.MkdirAll(state, 0o700)
	dst := filepath.Join(home, "Library", "LaunchAgents", "dev.termote.plist")
	if err := os.WriteFile(dst, []byte(fmt.Sprintf(plist, exe, state, state)), 0o644); done(err) {
		return err
	}
	_ = run("launchctl", "unload", dst)
	fmt.Println("已安装:", dst)
	fmt.Println(run("launchctl", "load", dst))
	fmt.Println("开机自启已开启（KeepAlive：异常退出也会自动拉起）")
	return nil
}

// autostartOff 卸载 LaunchAgent：停止当前实例并删除 plist，重启后不再自启。
func autostartOff() error {
	dst := agentPath()
	if _, err := os.Stat(dst); err != nil {
		fmt.Println("未安装开机自启，无需取消")
		return nil
	}
	fmt.Println(run("launchctl", "unload", dst))
	if err := os.Remove(dst); done(err) {
		return err
	}
	fmt.Println("已取消开机自启并停止：", dst)
	return nil
}

// serviceStart 启动后台服务：已装自启时走 launchd load（KeepAlive 生效），
// 未装时直接把二进制拉成 detached 后台进程，不依赖任何安装。
func serviceStart() error {
	if agentLoaded() || len(termotePIDs()) > 0 {
		fmt.Println("已在运行，无需启动")
		return nil
	}
	dst := agentPath()
	if _, err := os.Stat(dst); err == nil {
		fmt.Println(run("launchctl", "load", dst))
		return nil
	}
	return spawnBackground()
}

// spawnBackground 把当前二进制脱离终端拉起：独立进程组（终端退出不影响），
// 输出追加到 ~/.termote/termote.log。
func spawnBackground() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	_ = os.MkdirAll(filepath.Join(home, ".termote"), 0o700)
	logf, err := os.OpenFile(filepath.Join(home, ".termote", "termote.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(exe)
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	fmt.Println("已后台启动：", exe, "（日志 ~/.termote/termote.log）")
	return nil
}

// serviceStop 停止后台服务：launchd 加载的卸载之（plist 仍在，重启后照常自启），
// 裸后台进程则发 SIGTERM。
func serviceStop() error {
	if agentLoaded() {
		fmt.Println(run("launchctl", "unload", agentPath()))
		return nil
	}
	pids := termotePIDs()
	if len(pids) == 0 {
		fmt.Println("未在运行")
		return nil
	}
	for _, pid := range pids {
		if err := syscall.Kill(pid, syscall.SIGTERM); err == nil {
			fmt.Println("已停止进程", pid)
		}
	}
	return nil
}

// termotePIDs 返回本机所有名为 termote 的进程，排除 stop 命令自身。
func termotePIDs() []int {
	out, _ := execOutput("pgrep", "-x", "termote")
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		n, err := strconv.Atoi(f)
		if err == nil && n != os.Getpid() {
			pids = append(pids, n)
		}
	}
	return pids
}

// agentLoaded 判断 LaunchAgent 当前会话是否已加载。
func agentLoaded() bool {
	_, err := execOutput("launchctl", "list", "dev.termote")
	return err == nil
}

// agentPath 返回 LaunchAgent plist 的安装路径。
func agentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", "dev.termote.plist")
}

// done 判断 err 非空，用于 if done(err) 的紧凑写法。
func done(err error) bool { return err != nil }

// run 执行外部命令并返回输出（忽略错误，供 launchctl 这类幂等操作用）。
func run(args ...string) string {
	out, _ := execOutput(args...)
	return string(out)
}
