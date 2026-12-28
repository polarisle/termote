package server

// 包注释里的路由表（server.go 头部）与 Handler() 的注册必须一一对应：
// 新增或删除路由时两处一起改，本测试防止清单漂移。

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var registerRouteRe = regexp.MustCompile(`HandleFunc\("([^"]+)",`)

// commentRoutes 提取包注释路由表行（"//\tGET  /api/… 描述"）的 "METHOD PATH"。
func commentRoutes(src string) []string {
	var routes []string
	for _, line := range strings.Split(src, "\n") {
		l := strings.TrimPrefix(line, "//\t")
		if l == line {
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 2 && strings.HasPrefix(f[1], "/") {
			routes = append(routes, f[0]+" "+f[1])
		}
	}
	return routes
}

// registeredRoutes 提取 HandleFunc 注册的 "METHOD PATH"；
// 无方法段的模式（如静态资源兜底 "/"）视为 GET（注释里也按 GET 描述）。
func registeredRoutes(src string) []string {
	var routes []string
	for _, m := range registerRouteRe.FindAllStringSubmatch(src, -1) {
		method, path, ok := strings.Cut(m[1], " ")
		if !ok {
			routes = append(routes, "GET "+m[1])
			continue
		}
		routes = append(routes, method+" "+path)
	}
	return routes
}

func TestRoutesDocMatchesRegistrations(t *testing.T) {
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	comment := commentRoutes(string(src))
	registered := registeredRoutes(string(src))
	if len(comment) == 0 || len(registered) == 0 {
		t.Fatal("路由解析为空，解析规则可能失效")
	}
	if !slices.Equal(comment, registered) {
		t.Fatalf(
			"路由表注释与 Handler() 注册不一致（含顺序）：\n注释表:\n  %s\n注册表:\n  %s",
			strings.Join(comment, "\n  "), strings.Join(registered, "\n  "),
		)
	}
}
