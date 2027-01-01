// Termote：把 iTerm2 会话搬到网页上的小服务器。
//
// 用法：
//
//	termote [--addr :7746] [--web-dist <dir>]   启动服务器（默认内嵌前端）
//	termote autostart on                        设置开机自启并立即启动
//	termote autostart off                       取消开机自启并停止（删除 plist）
//	termote start                               后台启动（未装自启时直接后台运行）
//	termote stop                                停止
package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"termote/internal/itermapi"
	"termote/internal/live"
	"termote/internal/plugin"
	"termote/internal/plugin/claude"
	"termote/internal/plugin/shell"
	"termote/internal/server"
	"termote/internal/update"
	"termote/web"
)

// version 由构建时注入：make build 用 git describe，发版 workflow 用 tag 名。
var version = "dev"

func main() {
	addr := flag.String("addr", ":7746", "listen address (default: all interfaces, LAN access)")
	webDist := flag.String("web-dist", "", "serve web assets from this directory instead of the embedded build")
	flag.Parse()
	// 子命令：launchd 服务管理，处理完即退出，不进入服务器流程。
	if len(os.Args) > 1 {
		handled := true
		var err error
		switch os.Args[1] {
		case "autostart":
			on := len(os.Args) > 2 && os.Args[2] == "on"
			off := len(os.Args) > 2 && os.Args[2] == "off"
			switch {
			case on:
				err = autostartOn()
			case off:
				err = autostartOff()
			default:
				err = fmt.Errorf("用法：termote autostart on|off")
			}
		case "start":
			err = serviceStart()
		case "stop":
			err = serviceStop()
		default:
			handled = false
		}
		if handled {
			if err != nil {
				fmt.Fprintln(os.Stderr, os.Args[1]+" failed:", err)
				os.Exit(1)
			}
			return
		}
	}

	level := slog.LevelInfo
	if os.Getenv("TERMOTE_LOG") == "debug" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	api := itermapi.NewClient("termote", log)
	plugins := plugin.NewRegistry(
		// 检测链：claude 优先，shell 永远兜底。
		claude.New(api),
		shell.New(api),
	)
	sessions := server.NewSessionCache(api, plugins, log)
	hub := live.NewHub(api, plugins, sessions, log)
	attention := server.NewAttention(api, sessions, hub, log)
	attention.Start(ctx)
	commands := server.NewCustomCommands()
	var static fs.FS = web.Dist()
	if *webDist != "" {
		static = os.DirFS(*webDist)
	}
	updates := update.New(version, log)
	srv := server.New(api, plugins, sessions, hub, attention, commands, updates, log, static, version)

	sessions.Start(ctx)

	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler()}
	ln, err := listenRetry(ctx, *addr)
	if err != nil {
		log.Error("listen failed", "addr", *addr, "error", err)
		os.Exit(1)
	}
	go func() {
		log.Info("termote listening", "addr", *addr)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}

// listenRetry 绑定监听地址，端口被占时重试到超时：自更新重启的窗口期
// 新进程可能先于旧进程退出拉起，端口要等旧进程释放（launchd 拉起同理）。
func listenRetry(ctx context.Context, addr string) (net.Listener, error) {
	deadline := time.Now().Add(15 * time.Second)
	for {
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			return ln, nil
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
}
