// Package jxa 通过 osascript(JXA) 与 iTerm2 通信。
// 目前只用于一件事：api-auth，即向 iTerm 请求 API 访问的 cookie/key。
// 输入经 stdin 传入，绝不拼进命令行。
package jxa

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const script = `ObjC.import('Foundation');
function run() {
  var data = $.NSFileHandle.fileHandleWithStandardInput.readDataToEndOfFile;
  var input = JSON.parse(ObjC.unwrap($.NSString.alloc.initWithDataEncoding(data, $.NSUTF8StringEncoding)));
  var app = Application('com.googlecode.iterm2');
  if (input.method === 'api-auth') {
    var credentials = app.requestCookie({andKeyForAppNamed: input.name}).split(' ');
    return JSON.stringify({cookie: credentials[0], key: credentials[1]});
  }
  if (!app.running()) {
    throw Error('iTerm2 is not running.');
  }
  if (input.method === 'new-window') {
    return JSON.stringify({sessionId: app.createWindowWithDefaultProfile().currentSession().id()});
  }
  // 会话级操作：先定位 session 所属的 window/tab/session。
  var windows = app.windows();
  var found = null;
  outer:
  for (var wi = 0; wi < windows.length; wi++) {
    var tabs = windows[wi].tabs();
    for (var ti = 0; ti < tabs.length; ti++) {
      var sessions = tabs[ti].sessions();
      for (var si = 0; si < sessions.length; si++) {
        var s = sessions[si];
        var id;
        try { id = s.id(); } catch (e) { continue; }
        if (id === input.sessionId) {
          found = {w: windows[wi], t: tabs[ti], s: s};
          break outer;
        }
      }
    }
  }
  if (!found) throw Error('Session no longer exists.');
  switch (input.method) {
    case 'new-tab':
      return JSON.stringify({sessionId: found.w.createTabWithDefaultProfile().currentSession().id()});
    case 'split': {
      var split = input.direction === 'vertical'
        ? found.s.splitVerticallyWithDefaultProfile()
        : found.s.splitHorizontallyWithDefaultProfile();
      return JSON.stringify({sessionId: split.id()});
    }
    case 'close':
      found.s.close();
      return JSON.stringify({sessionId: null});
    case 'close-tab':
      found.t.close();
      return JSON.stringify({sessionId: null});
    case 'rename':
      try { found.t.title = input.name; }
      catch (e) { found.s.name = input.name; }
      return JSON.stringify({sessionId: input.sessionId});
  }
  throw Error('unsupported method: ' + input.method);
}`

type authResult struct {
	Cookie string `json:"cookie"`
	Key    string `json:"key"`
}

type actionResult struct {
	SessionID *string `json:"sessionId"`
}

// Run 执行一个 JXA 方法（api-auth / new-window / close）。输入经 stdin 传入。
func Run(ctx context.Context, input any) (json.RawMessage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-e", script)
	cmd.Stdin = bytes.NewReader(data)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("osascript: %s", strings.TrimSpace(stderr.String()))
	}
	return json.RawMessage(out), nil
}

// RequestCookie 请求 iTerm 签发 API 凭据。首次运行 macOS 会弹自动化权限确认。
func RequestCookie(ctx context.Context, appName string) (cookie, key string, err error) {
	out, err := Run(ctx, map[string]string{"method": "api-auth", "name": appName})
	if err != nil {
		return "", "", err
	}
	var r authResult
	if err := json.Unmarshal(out, &r); err != nil {
		return "", "", fmt.Errorf("unexpected osascript output: %w", err)
	}
	return r.Cookie, r.Key, nil
}

// NewWindow 用默认 profile 开一个新窗口，返回新会话 ID。
func NewWindow(ctx context.Context) (string, error) {
	out, err := Run(ctx, map[string]string{"method": "new-window"})
	if err != nil {
		return "", err
	}
	var r actionResult
	if err := json.Unmarshal(out, &r); err != nil || r.SessionID == nil {
		return "", fmt.Errorf("unexpected osascript output: %s", string(out))
	}
	return *r.SessionID, nil
}

// CloseSession 关闭指定会话所在的 session（不动整个 tab）。
func CloseSession(ctx context.Context, sessionID string) error {
	_, err := Run(ctx, map[string]string{"method": "close", "sessionId": sessionID})
	return err
}

// NewTab 在会话所在窗口开一个新 tab。
func NewTab(ctx context.Context, sessionID string) (string, error) {
	return RunSessionAction(ctx, map[string]string{"method": "new-tab", "sessionId": sessionID})
}

// Split 在会话旁边分屏。
func Split(ctx context.Context, sessionID, direction string) (string, error) {
	return RunSessionAction(ctx, map[string]string{"method": "split", "sessionId": sessionID, "direction": direction})
}

// CloseTab 关闭会话所在的整个 tab。
func CloseTab(ctx context.Context, sessionID string) error {
	_, err := Run(ctx, map[string]string{"method": "close-tab", "sessionId": sessionID})
	return err
}

// Rename 重命名会话所在 tab。
func Rename(ctx context.Context, sessionID, name string) error {
	_, err := Run(ctx, map[string]string{"method": "rename", "sessionId": sessionID, "name": name})
	return err
}

// RunSessionAction 执行一个返回 sessionId 的 JXA 方法（new-tab / split）。
func RunSessionAction(ctx context.Context, input map[string]string) (string, error) {
	out, err := Run(ctx, input)
	if err != nil {
		return "", err
	}
	var r actionResult
	if err := json.Unmarshal(out, &r); err != nil || r.SessionID == nil {
		return "", fmt.Errorf("unexpected osascript output: %s", string(out))
	}
	return *r.SessionID, nil
}
