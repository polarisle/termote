// setup：launchd 开机自启与服务启停（autostart on/off、start/stop）。
package main

import (
	"fmt"
	"os"
	"path/filepath"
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

// serviceStart 加载 LaunchAgent，本会话立即启动服务；需已 autostart on。
func serviceStart() error {
	dst := agentPath()
	if _, err := os.Stat(dst); err != nil {
		return fmt.Errorf("未安装开机自启，先执行 termote autostart on")
	}
	if agentLoaded() {
		fmt.Println("已在运行，无需启动")
		return nil
	}
	fmt.Println(run("launchctl", "load", dst))
	return nil
}

// serviceStop 卸载当前会话的 LaunchAgent 并停止服务；plist 仍在，重启后照常自启。
func serviceStop() error {
	if !agentLoaded() {
		fmt.Println("未在运行")
		return nil
	}
	fmt.Println(run("launchctl", "unload", agentPath()))
	return nil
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
