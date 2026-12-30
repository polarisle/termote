package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultModel(t *testing.T) {
	home := t.TempDir()
	cwd := t.TempDir()
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(p), 0755)
		os.WriteFile(p, []byte(s), 0644)
	}
	// 全局：别名 + settings env 展开。
	write(filepath.Join(home, ".claude", "settings.json"),
		`{"model":"opus","env":{"ANTHROPIC_DEFAULT_OPUS_MODEL":"glm-5.3[1m]"}}`)
	if m := DefaultModel(home, cwd); m != "glm-5.3[1m]" {
		t.Fatalf("model: %q", m)
	}
	// 项目覆盖全局（别名走项目自己的 env）。
	write(filepath.Join(cwd, ".claude", "settings.json"),
		`{"model":"sonnet","env":{"ANTHROPIC_DEFAULT_SONNET_MODEL":"glm-5.3-flash[1m]"}}`)
	if m := DefaultModel(home, cwd); m != "glm-5.3-flash[1m]" {
		t.Fatalf("project model: %q", m)
	}
	// 项目 local 覆盖项目；非别名时原样返回。
	write(filepath.Join(cwd, ".claude", "settings.local.json"), `{"model":"glm-5.4[1m]"}`)
	if m := DefaultModel(home, cwd); m != "glm-5.4[1m]" {
		t.Fatalf("local model: %q", m)
	}
	// 项目只有 env、没有 model 时沿用全局别名。
	cwd2 := t.TempDir()
	write(filepath.Join(cwd2, ".claude", "settings.json"), `{"env":{"K":"V"}}`)
	if m := DefaultModel(home, cwd2); m != "glm-5.3[1m]" {
		t.Fatalf("global fallback: %q", m)
	}
	// 什么都没配置时返回空。
	if m := DefaultModel(t.TempDir(), t.TempDir()); m != "" {
		t.Fatalf("should be empty: %q", m)
	}
}
