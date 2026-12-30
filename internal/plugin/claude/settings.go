// settings.go：读 Claude Code 的 settings.json 解析默认模型。
// 新会话还没有 transcript 记录时从这里兜底：自定义 statusline 的
// 格式因人而异，只有配置文件是通用来源。
package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type ccSettings struct {
	Model string            `json:"model"`
	Env   map[string]string `json:"env"`
}

// modelAlias：模型别名到 env 键的映射。
var modelAlias = map[string]string{
	"opus":   "ANTHROPIC_DEFAULT_OPUS_MODEL",
	"sonnet": "ANTHROPIC_DEFAULT_SONNET_MODEL",
	"haiku":  "ANTHROPIC_DEFAULT_HAIKU_MODEL",
}

// DefaultModel 解析会话的默认模型：全局 → 项目 → 项目 local 的
// settings.json 依次合并（后者覆盖前者）取 model 字段；别名
// （opus/sonnet/haiku）展开成具体模型，settings env 优先、系统 env 兜底。
func DefaultModel(home, cwd string) string {
	paths := []string{
		filepath.Join(home, ".claude", "settings.json"),
		filepath.Join(cwd, ".claude", "settings.json"),
		filepath.Join(cwd, ".claude", "settings.local.json"),
	}
	env := map[string]string{}
	model := ""
	for _, p := range paths {
		s := readSettings(p)
		if s == nil {
			continue
		}
		for k, v := range s.Env {
			env[k] = v
		}
		if s.Model != "" {
			model = s.Model
		}
	}
	model = strings.TrimSpace(model)
	if model == "" {
		return ""
	}
	alias, ok := modelAlias[strings.ToLower(model)]
	if !ok {
		return model
	}
	if v := strings.TrimSpace(env[alias]); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(alias)); v != "" {
		return v
	}
	return model
}

func readSettings(path string) *ccSettings {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var s ccSettings
	if err := json.Unmarshal(b, &s); err != nil {
		return nil
	}
	return &s
}
