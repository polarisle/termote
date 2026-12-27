// setup：安装 launchd LaunchAgent，开机自动启动 termote。
package main

import (
	"fmt"
	"os"
	"path/filepath"
)

const plist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>dev.termote</string>
    <key>ProgramArguments</key>
    <array>
        <string>%s</string>
        <string>--web-dist</string>
        <string>%s</string>
    </array>
    <key>RunAtLoad</key><true/>
    <key>KeepAlive</key><true/>
    <key>StandardOutPath</key><string>%s/termote.log</string>
    <key>StandardErrorPath</key><string>%s/termote.log</string>
</dict>
</plist>
`

func autostart() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	root := filepath.Dir(filepath.Dir(exe)) // bin/ 的上级即项目根
	dist := filepath.Join(root, "web", "dist")
	home, _ := os.UserHomeDir()
	state := filepath.Join(home, ".termote")
	_ = os.MkdirAll(state, 0o700)
	dst := filepath.Join(home, "Library", "LaunchAgents", "dev.termote.plist")
	if err := os.WriteFile(dst, []byte(fmt.Sprintf(plist, exe, dist, state, state)), 0o644); done(err) {
		return err
	}
	_ = run("launchctl", "unload", dst)
	fmt.Println("已安装:", dst)
	fmt.Println(run("launchctl", "load", dst))
	fmt.Println("开机自启已开启（KeepAlive：异常退出也会自动拉起）")
	return nil
}

func done(err error) bool { return err != nil }

func run(args ...string) string {
	out, _ := execOutput(args...)
	return string(out)
}
