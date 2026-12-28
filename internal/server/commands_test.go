package server

import (
	"path/filepath"
	"strings"
	"testing"

	"termote/internal/contract"
)

func TestCustomCommandsSaveLoad(t *testing.T) {
	c := &CustomCommands{path: filepath.Join(t.TempDir(), "commands.json")}
	cmds, err := c.Load() // 文件不存在
	if err != nil || len(cmds) != 0 {
		t.Fatalf("empty load: %v %v", cmds, err)
	}

	in := []contract.CustomCommand{{ID: "a", Label: " 状态 ", Command: " git status "}}
	if err := c.Save(in); err != nil {
		t.Fatal(err)
	}
	// Save 原地去空白。
	if in[0].Label != "状态" || in[0].Command != "git status" {
		t.Fatalf("not normalized: %+v", in)
	}
	cmds, err = c.Load()
	if err != nil || len(cmds) != 1 || cmds[0].Command != "git status" {
		t.Fatalf("reload: %+v %v", cmds, err)
	}
}

func TestCustomCommandsValidate(t *testing.T) {
	c := &CustomCommands{path: filepath.Join(t.TempDir(), "commands.json")}
	bad := []string{"empty command", "too long text", "too long label", "control char"}
	cases := []contract.CustomCommand{
		{ID: "a", Label: "x"},
		{ID: "a", Label: strings.Repeat("字", maxCustomLabel+1), Command: "ls"},
		{ID: "a", Command: strings.Repeat("字", maxCustomText+1)},
		{ID: "a", Command: "ls\x1b"},
	}
	for i, cmd := range cases {
		if err := c.Save([]contract.CustomCommand{cmd}); err == nil {
			t.Fatalf("%s: want error", bad[i])
		}
	}
	if err := c.Save(nil); err != nil {
		t.Fatalf("nil save: %v", err)
	}
}
