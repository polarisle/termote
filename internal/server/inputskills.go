// inputskills.go：输入框 "/" 建议 —— 扫描个人与项目的 skills/commands。
// 移植自 afkterm server/input-skills.ts（MIT），frontmatter 只取扁平标量，
// 不引 YAML 依赖。
package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"termote/internal/contract"
)

const (
	maxSkillFiles   = 1600
	maxSkills       = 1000
	skillCacheTTL   = 30 * time.Second
)

type frontmatter struct {
	name         string
	description  string
	argumentHint string
	invocableOff bool
}

var fmRe = regexp.MustCompile(`(?m)^([a-zA-Z-]+):\s*(.*)$`)

func parseFrontmatter(text string) (fm frontmatter, body string) {
	m := regexp.MustCompile(`(?s)^---\r?\n(.*?)\r?\n---(?:\r?\n|$)`).FindStringSubmatch(text)
	if m == nil {
		return fm, text
	}
	for _, line := range fmRe.FindAllStringSubmatch(m[1], -1) {
		v := strings.Trim(strings.TrimSpace(line[2]), `"'`)
		switch line[1] {
		case "name":
			fm.name = v
		case "description":
			fm.description = v
		case "argument-hint":
			fm.argumentHint = v
		case "user-invocable":
			if regexp.MustCompile(`(?i)^(false|no|off|0)$`).MatchString(v) {
				fm.invocableOff = true
			}
		}
	}
	return fm, text[len(m[0]):]
}

func readSmall(path string, max int64) (string, bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

var commandRe = regexp.MustCompile(`^[a-zA-Z0-9_:./-]{1,180}$`)

func skillMetadata(text, command, source string) *contract.InputSkill {
	fm, body := parseFrontmatter(text)
	if fm.invocableOff {
		return nil
	}
	if !commandRe.MatchString(command) {
		return nil
	}
	label := fm.name
	if label == "" {
		label = command
	}
	desc := fm.description
	if desc == "" {
		for _, l := range strings.Split(body, "\n") {
			if t := strings.TrimSpace(l); t != "" {
				desc = t
				break
			}
		}
	}
	desc = regexp.MustCompile(`^#+\s*`).ReplaceAllString(desc, "")
	if len(label) > 180 {
		label = label[:180]
	}
	if len(desc) > 300 {
		desc = desc[:300]
	}
	if len(fm.argumentHint) > 150 {
		fm.argumentHint = fm.argumentHint[:150]
	}
	return &contract.InputSkill{Command: command, Label: label, Description: desc, Hint: fm.argumentHint, Source: source}
}

// ancestors 返回 cwd 到 git 根（无 git 则到根）的目录链。
func ancestors(cwd string) []string {
	var out []string
	dir := cwd
	for i := 0; i < 32; i++ {
		out = append(out, dir)
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return out
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

type skillsCache struct {
	mu    sync.Mutex
	byCwd map[string]skillsEntry
}

type skillsEntry struct {
	at      time.Time
	skills  []contract.InputSkill
	trunctd bool
}

var sc = &skillsCache{byCwd: map[string]skillsEntry{}}

func InputSkills(ctx context.Context, cwd string) ([]contract.InputSkill, bool) {
	sc.mu.Lock()
	if e, ok := sc.byCwd[cwd]; ok && time.Since(e.at) < skillCacheTTL {
		sc.mu.Unlock()
		return e.skills, e.trunctd
	}
	sc.mu.Unlock()

	home, _ := os.UserHomeDir()
	found := map[string]*contract.InputSkill{}
	visited := 0
	truncated := false

	add := func(path, command, source string) {
		if visited++; visited > maxSkillFiles {
			truncated = true
			return
		}
		// 项目里的 skill 可能是指向私有文件的软链，只信 ~/.claude 里的。
		if source == "Project" && isSymlink(path) {
			return
		}
		text, ok := readSmall(path, 65536)
		if !ok {
			return
		}
		if s := skillMetadata(text, command, source); s != nil {
			if _, dup := found[s.Command]; !dup {
				found[s.Command] = s
			}
		}
	}
	folder := func(root, source string) {
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(entries) > 1000 {
				break
			}
			name := strings.ToLower(e.Name())
			if name == "synced" {
				continue
			}
			if e.IsDir() || (e.Type()&os.ModeSymlink != 0 && source != "Project") {
				add(filepath.Join(root, e.Name(), "SKILL.md"), e.Name(), source)
			}
		}
	}
	var commands func(root, source, prefix string, depth int)
	commands = func(root, source, prefix string, depth int) {
		if depth > 4 || visited > maxSkillFiles {
			return
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			return
		}
		if len(entries) > 500 {
			entries = entries[:500]
		}
		for _, e := range entries {
			if e.IsDir() {
				commands(filepath.Join(root, e.Name()), source, prefix+e.Name()+":", depth+1)
			} else if strings.HasSuffix(e.Name(), ".md") {
				add(filepath.Join(root, e.Name()), prefix+strings.TrimSuffix(e.Name(), ".md"), source)
			}
		}
	}

	dirs := ancestors(cwd)
	folder(filepath.Join(home, ".claude", "skills"), "Personal")
	for _, d := range dirs {
		folder(filepath.Join(d, ".claude", "skills"), "Project")
	}
	commands(filepath.Join(home, ".claude", "commands"), "Personal", "", 0)
	for _, d := range dirs {
		commands(filepath.Join(d, ".claude", "commands"), "Project", "", 0)
	}

	// 启用的插件（installed_plugins.json + settings 链里的 enabledPlugins）。
	enabled := map[string]bool{}
	var chain []string
	chain = append(chain, filepath.Join(home, ".claude", "settings.json"))
	for i := len(dirs) - 1; i >= 0; i-- {
		chain = append(chain, filepath.Join(dirs[i], ".claude", "settings.json"), filepath.Join(dirs[i], ".claude", "settings.local.json"))
	}
	for _, p := range chain {
		if text, ok := readSmall(p, 65536); ok {
			var s struct {
				EnabledPlugins map[string]bool `json:"enabledPlugins"`
			}
			if parseJSONLoose(text, &s) {
				for k, v := range s.EnabledPlugins {
					enabled[k] = v
				}
			}
		}
	}
	if text, ok := readSmall(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"), 1024*1024); ok {
		var idx struct {
			Plugins map[string][]struct {
				Scope       string `json:"scope"`
				ProjectPath string `json:"projectPath"`
				InstallPath string `json:"installPath"`
			} `json:"plugins"`
		}
		if parseJSONLoose(text, &idx) {
			type key struct{ scope, path string }
			for k, entries := range idx.Plugins {
				if !enabled[k] {
					continue
				}
				var pick *struct {
					Scope       string `json:"scope"`
					ProjectPath string `json:"projectPath"`
					InstallPath string `json:"installPath"`
				}
				for i := range entries {
					e := &entries[i]
					abs, err := filepath.Abs(e.ProjectPath)
					if err != nil {
						abs = e.ProjectPath
					}
					inChain := false
					for _, d := range dirs {
						if abs == d {
							inChain = true
							break
						}
					}
					if e.Scope == "user" || e.Scope == "managed" || (e.ProjectPath != "" && inChain) {
						pick = e
						if e.Scope == "local" || e.Scope == "project" {
							break
						}
					}
				}
				if pick == nil && len(entries) > 0 {
					pick = &entries[0]
				}
				if pick == nil {
					continue
				}
				name := strings.SplitN(k, "@", 2)[0]
				folder(filepath.Join(pick.InstallPath, "skills"), name)
				commands(filepath.Join(pick.InstallPath, "commands"), name, name+":", 0)
			}
		}
	}

	out := make([]contract.InputSkill, 0, len(found))
	for _, s := range found {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Command < out[j].Command })
	if len(out) > maxSkills {
		out = out[:maxSkills]
		truncated = true
	}

	sc.mu.Lock()
	sc.byCwd[cwd] = skillsEntry{at: time.Now(), skills: out, trunctd: truncated}
	if len(sc.byCwd) > 64 {
		for k := range sc.byCwd {
			delete(sc.byCwd, k)
			break
		}
	}
	sc.mu.Unlock()
	return out, truncated
}

func parseJSONLoose(s string, v any) bool {
	return json.Unmarshal([]byte(s), v) == nil
}
