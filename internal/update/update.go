// Package update 实现基于 GitHub Release 的手动自更新：
// 检查最新版本（结果缓存，GitHub 未认证限额 60 次/小时）、比较版本号；
// 应用更新时下载当前架构压缩包、sha256 校验、解出二进制原子替换当前
// 可执行文件，然后按运行方式重启（launchd 托管退出等拉起，其余自拉新进程）。
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 仓库坐标（Release API 与资产下载地址由此拼出）。
const (
	repoOwner = "polarisle"
	repoName  = "termote"
)

// Release 是一次 GitHub Release 检查的最小画像。
type Release struct {
	Tag   string // tag 名，如 v0.1.3（也是安装后的版本号）
	Notes string // release body（markdown 发布说明）
	URL   string // release 页面链接
	// Assets 是资产名 → 下载地址，apply 时用。
	Assets map[string]string
}

// Status 是 /api/update 的响应：当前版本 + 最新 release 概况。
// 检查失败时 Error 带原因（Newer 为 false，角标不出现）。
type Status struct {
	Current string `json:"current"`
	Latest  string `json:"latest,omitempty"`
	Notes   string `json:"notes,omitempty"`
	URL     string `json:"url,omitempty"`
	Newer   bool   `json:"newer"`
	Error   string `json:"error,omitempty"`
}

// Checker 检查最新 release 并缓存，多设备前端共用一份 GitHub 请求。
type Checker struct {
	current string
	log     *slog.Logger

	mu      sync.Mutex
	rel     *Release
	lastErr error
	checked time.Time
}

// checkInterval 是两次 GitHub 检查的最小间隔；失败也按此退避。
const checkInterval = 10 * time.Minute

func New(current string, log *slog.Logger) *Checker {
	return &Checker{current: current, log: log}
}

// Status 返回检查快照；缓存过期时同步拉一次（首个请求慢几百毫秒，
// 换来打开页面即见角标）。
func (c *Checker) Status(ctx context.Context) Status {
	c.mu.Lock()
	if time.Since(c.checked) < checkInterval {
		defer c.mu.Unlock()
		return c.snapshot()
	}
	c.mu.Unlock()

	rel, err := fetchLatest(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()
	c.checked = time.Now()
	c.rel, c.lastErr = rel, err
	return c.snapshot()
}

// snapshot 由已持锁的调用方使用。
func (c *Checker) snapshot() Status {
	st := Status{Current: c.current}
	if c.lastErr != nil {
		st.Error = c.lastErr.Error()
	}
	if c.rel != nil {
		st.Latest, st.Notes, st.URL = c.rel.Tag, c.rel.Notes, c.rel.URL
		st.Newer = isNewer(c.rel.Tag, c.current)
	}
	return st
}

// fetchLatest 拉 GitHub 的最新 release（非 draft / 非 prerelease 的最新一个）。
func fetchLatest(ctx context.Context) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", repoOwner, repoName)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "termote") // GitHub API 要求所有请求带 UA
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errors.New("仓库还没有发布版本")
	default:
		return nil, fmt.Errorf("github api 返回 %d", resp.StatusCode)
	}
	var body struct {
		TagName string `json:"tag_name"`
		Name    string `json:"name"`
		Body    string `json:"body"`
		HTMLURL string `json:"html_url"`
		Assets  []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	// release JSON 一般 < 100KB（发布说明可能很长），上限 4MB 防异常响应。
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return nil, err
	}
	if body.TagName == "" {
		return nil, errors.New("release 数据异常：无 tag")
	}
	rel := &Release{
		Tag:    body.TagName,
		Notes:  body.Body,
		URL:    body.HTMLURL,
		Assets: make(map[string]string, len(body.Assets)),
	}
	for _, a := range body.Assets {
		rel.Assets[a.Name] = a.BrowserDownloadURL
	}
	return rel, nil
}

var verRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)([^\d].*)?$`)

// isNewer 判断 latest 是否严格晚于 current。只比 x.y.z 段：
// current 为 v0.1.2-4-g…（tag 后又有本地提交）时视为 v0.1.2，与 latest
// 同版本不再提示；current 解析不出 x.y.z（dev / 裸 hash 本地构建）时同样
// 不提示——它们不是 release 安装的，替换成 release 二进制多半是意外。
func isNewer(latest, current string) bool {
	l, ok := parse3(latest)
	if !ok {
		return false
	}
	cur, ok := parse3(current)
	if !ok {
		return false
	}
	for i := range l {
		if l[i] != cur[i] {
			return l[i] > cur[i]
		}
	}
	return false
}

// parse3 解析版本串开头的 x.y.z 三段（忽略预发布/构建后缀）。
func parse3(v string) ([3]int, bool) {
	var out [3]int
	m := verRe.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return out, false
	}
	for i := range out {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
