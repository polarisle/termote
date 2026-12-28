// 自定义指令的存取：~/.termote/commands.json（autostart 建的状态目录）。
// 与会话无关，全设备共享一份，GET/PUT 全量读写。
package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"termote/internal/contract"
)

const (
	maxCustomCommands = 64  // 条数上限
	maxCustomLabel    = 40  // 名称字数上限
	maxCustomText     = 400 // 指令内容字数上限
)

// CustomCommands 串行化自定义指令文件的读写。
type CustomCommands struct {
	mu   sync.Mutex
	path string
}

// NewCustomCommands 指向 ~/.termote/commands.json。
func NewCustomCommands() *CustomCommands {
	home, _ := os.UserHomeDir()
	return &CustomCommands{path: filepath.Join(home, ".termote", "commands.json")}
}

// Load 读全部指令；文件不存在视为空列表。
func (c *CustomCommands) Load() ([]contract.CustomCommand, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return readCommands(c.path)
}

// Save 校验并全量覆写（先写临时文件再原子改名）。
func (c *CustomCommands) Save(cmds []contract.CustomCommand) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !filepath.IsAbs(c.path) {
		return errors.New("无法定位用户主目录")
	}
	if err := validateCommands(cmds); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cmds, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func readCommands(path string) ([]contract.CustomCommand, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("无法定位用户主目录")
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []contract.CustomCommand{}, nil
	}
	if err != nil {
		return nil, err
	}
	var cmds []contract.CustomCommand
	if err := json.Unmarshal(data, &cmds); err != nil {
		return nil, fmt.Errorf("commands.json 解析失败: %w", err)
	}
	return cmds, nil
}

// validateCommands 就地去空白并校验长度与控制字符
// （claude 发送管线拒绝含 \x00\x1b 的文本）。
func validateCommands(cmds []contract.CustomCommand) error {
	if len(cmds) > maxCustomCommands {
		return fmt.Errorf("自定义指令最多 %d 条", maxCustomCommands)
	}
	for i := range cmds {
		cmds[i].Label = strings.TrimSpace(cmds[i].Label)
		cmds[i].Command = strings.TrimSpace(cmds[i].Command)
		if cmds[i].Command == "" {
			return errors.New("指令内容不能为空")
		}
		if len([]rune(cmds[i].Command)) > maxCustomText {
			return fmt.Errorf("指令内容最长 %d 字", maxCustomText)
		}
		if len([]rune(cmds[i].Label)) > maxCustomLabel {
			return fmt.Errorf("名称最长 %d 字", maxCustomLabel)
		}
		if strings.ContainsAny(cmds[i].Command, "\x00\x1b") {
			return errors.New("指令内容不能包含控制字符")
		}
	}
	return nil
}
