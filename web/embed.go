// Package web 内嵌前端构建产物，使单个二进制无需 web/dist 目录即可运行。
package web

import (
	"embed"
	"io/fs"
)

// distFS 内嵌 web/dist。fresh clone 下 dist 只有占位文件；构建过前端后为真实产物。
//
//go:embed all:dist
var distFS embed.FS

// Dist 返回内嵌的 dist 根目录。
func Dist() fs.FS {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
