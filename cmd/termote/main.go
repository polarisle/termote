// Termote：把 iTerm2 会话搬到网页上的小服务器。
//
// 用法：termote [--addr 127.0.0.1:7746] [--web-dist web/dist]
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"termote/internal/itermapi"
	"termote/internal/live"
	"termote/internal/plugin"
	"termote/internal/plugin/claude"
	"termote/internal/plugin/shell"
	"termote/internal/server"
)

func main() {
	addr := flag.String("addr", ":7746", "listen address (default: all interfaces, LAN access)")
	webDist := flag.String("web-dist", "web/dist", "path to the built web assets")
	flag.Parse()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "autostart":
			if err := autostart(); err != nil {
				fmt.Fprintln(os.Stderr, "autostart failed:", err)
				os.Exit(1)
			}
			return
		case "stop":
			home, _ := os.UserHomeDir()
			plist := filepath.Join(home, "Library", "LaunchAgents", "dev.termote.plist")
			fmt.Println(run("launchctl", "unload", plist))
			return
		case "start":
			home, _ := os.UserHomeDir()
			plist := filepath.Join(home, "Library", "LaunchAgents", "dev.termote.plist")
			fmt.Println(run("launchctl", "load", plist))
			return
		}
	}

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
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
	srv := server.New(api, plugins, sessions, hub, attention, commands, log, *webDist)

	sessions.Start(ctx)

	httpSrv := &http.Server{Addr: *addr, Handler: srv.Handler()}
	go func() {
		log.Info("termote listening", "addr", *addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http server failed", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
