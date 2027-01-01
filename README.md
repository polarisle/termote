<div align="center">

# Termote

**随时随地 vibe coding** —— iTerm2 会话搬上网页，局域网任意设备实时查看、
操作 Mac 终端。

[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

中文 | [English](README.en.md)

</div>

> **安全提示**：本项目不做任何鉴权，且默认监听全部网络接口 —— 局域网内任意设备
> 打开页面即可完全操作你的终端。请在可信网络中使用，或以
> `--addr 127.0.0.1:7746` 限为本机访问（详见[安全](#安全)）。

<!-- 截图位：欢迎补充聊天视图 / 权限按钮等更多截图 -->

<p align="center">
  <img src="docs/screenshots/sessions.jpg" width="400" alt="手机端 Claude Code 聊天视图：消息流、工具调用、工具条与输入框" title="Termote 手机端聊天视图">
</p>

## 功能

- **Claude Code 聊天视图。** 读取 `~/.claude` 的 transcript 渲染成消息流：Markdown、
  代码高亮、工具调用折叠摘要；transcript 文件一变即推送（fsnotify 监听）。
  状态行显示上下文用量（目录/git 分支/模型）与工作中的时长、token 消耗。
- **权限菜单变按钮。** 屏幕上的选项菜单变成大按钮，点一下即选中并确认；
  AskUserQuestion 的多步表单（tabs / 多选 / 自由输入）有完整按键状态机。
- **attention 状态。** 会话列表按窗口分组，状态点标出“需要你”（权限菜单，
  附问题文本）与“完成”（回合结束待查看，打开即清除），可过滤只看待处理。
- **后台任务面板。** CC 起的后台 shell 与 subagent：运行/完成/出错状态、
  实时输出，状态行带计数。
- **rewind。** 双击 esc 呼出历史消息选择器，回到过去重走：
  可选恢复对话和代码，或仅恢复对话。
- **会话管理。** 新建窗口 / 新建 tab / 关闭整个 tab / 重命名（JXA），
  多 tab 切换。
- **手动更新。** 有新版本时顶栏版本号旁出现"新版本"角标，点开弹窗看
  发布说明，确认即自动更新：下载校验替换二进制并重启，页面自动跟上
  新版本（更新在服务端完成，中途关页面不受影响）。
- **composer。** 多行输入、↑/↓ 历史（CC 与 shell 均回写）、清空按钮、
  `/` 建议（个人 + 项目 + 插件的 skills/commands）、附件上传（7 天过期）。
- **shell 兜底。** 非 Claude 会话也有带颜色的终端视图（逐格样式还原）、
  屏幕目录 linkify（点 ls 输出里的目录名即 cd）、全盘目录浏览面板、
  滚动回看面板（分页加载更早的缓冲）、常用键。
- **自定义指令。** 固定面板放常用命令，点击写入命令行（不回车）。

## 快速开始

要求：macOS + [iTerm2](https://iterm2.com)，开启 Python API：
Settings → General → Magic → Enable Python API。

从 [Releases](../../releases) 下载对应架构的压缩包（Apple Silicon 选 `arm64`），
解压即用——前端已内嵌进二进制：

```sh
tar -xzf termote_<版本>_darwin_arm64.tar.gz
cd termote_<版本>_darwin_arm64
./termote           # 监听 :7746，局域网可访问
```

手机或其他设备打开 `http://<mac 的 IP>:7746` 即可。首次运行 macOS 会弹
自动化权限确认（osascript 控制 iTerm2），点允许。

> 下载的二进制首次运行若被 Gatekeeper 拦截（"Apple could not verify
> termote…"），执行一次 `xattr -d com.apple.quarantine ./termote` 即可；
> 或在 系统设置 → 隐私与安全性 里点"仍要打开"。

后台启停：

```sh
./termote start           # 后台启动
./termote stop            # 停止
```

开机自启（launchd LaunchAgent，KeepAlive 异常退出自动拉起）：

```sh
./termote autostart on    # 设置开机自启并立即启动
./termote autostart off   # 取消开机自启并停止
```

运行参数：`--addr`（默认 `:7746`，全部接口）、`--web-dist`（默认用内嵌前端，
指定磁盘目录伺服前端产物，前端联调时用）。

## 工作原理

```
浏览器 ──HTTP/WS──► Termote (Go, :7746)
                      ├─► iTerm2 API（unix socket 上的 WebSocket + protobuf，无 Python）
                      ├─► osascript/JXA（api-auth、窗口管理）
                      └─► 会话插件（plugin 包）
```

关键点：iTerm2 的 "Python API" 本质是 unix socket 上的 WebSocket（子协议
`api.iterm2.com`）+ protobuf，Go 直连即可，无需 Python 组件。协议细节见
`internal/itermapi/proto.go` 与 `client.go` 的注释（cookie 单次有效、
`x-iterm2-library-version` 必须为 "名字 版本" 两段格式等）。

### 插件模型

插件 = 对某类终端会话的交互增强（`internal/plugin`）。前端只有两个扩展点：

1. **呈现方式**（`views`：`terminal` / `chat`，可切换）
2. **按钮**（工具条行与输入框行内共用同一 `ToolbarItem` 契约，可带子菜单；
   服务端插件算好可见性与位置，前端纯渲染）

按钮内嵌 `Action`，与输入框发送共用同一条执行管线。检测链按注册顺序匹配，
第一个 Claim 的插件接管会话。内置两个插件：

- **claude-code**：聊天视图、权限按钮、模式切换/停止、上下文用量
  （目录/git 分支/模型）、rewind、AskUserQuestion 状态机。检测链：
  iTerm jobName + 批量 ps 兜底（覆盖 caffeinate 等包装器）
- **shell**（永远兜底）：终端视图、目录 linkify、目录浏览面板、常用键

Claude 输入协议：括号粘贴 + 单独发送的 Enter（同一批到达会被当作粘贴的一部分）；
选项按钮 = 数字键选中 + 屏幕确认后才补 Enter。

## 安全

- **本项目不做鉴权**：默认监听所有接口（`:7746`），局域网内任意设备打开页面即可查看会话、输入命令，无需任何凭据 —— 仅在可信网络使用；如需收紧改 `--addr 127.0.0.1:7746`，跨网络访问建议自行套 Tailscale / WireGuard 等私有网络
- Termote 能向终端输入命令，等同于远程 shell，请自行权衡
- 目录浏览与 cd 可访问全盘（本来就等于远程 shell，不做形式化限制）
- 首次监听时 macOS 防火墙可能弹入站连接确认

## 限制

- 终端视图是带颜色的文本快照，不是终端仿真器：全屏应用（vim/htop）的
  交互体验有限
- 权限菜单与“工作中”状态靠读屏识别，Claude Code 改版界面可能短暂失效
  （聊天内容来自 transcript，不受影响）
- 仅支持 macOS + iTerm2

## 开发

```sh
go run ./cmd/termote                     # 后端 :7746
cd web && npm install && npm run dev     # 另一终端，vite dev 代理到 :7746
make typecheck                           # go vet + gofmt 检查 + vue-tsc
go test ./...                            # 单测（解析器/状态机/路由同步守护）
```

## 状态

核心闭环已可用：两个内置插件（shell + claude-code）、attention 聚合、rewind、
附件、自定义指令、launchd 自启、单二进制（前端 go:embed 内嵌，Release 免构建
下载即用）、终端着色与滚动回看。关键解析器与状态机有单测
（question/mode/workstatus/transcript/attention/proto 样式对齐/termstyle/路由同步）。

## 致谢

本项目受 [afkterm](https://github.com/bborn/afkterm)（MIT）强烈启发：transcript
聊天视图、权限菜单变按钮、括号粘贴 + 单独 Enter 的输入协议等核心思路均来自它。
Termote 为独立实现（Go + Vue3），未复用其代码。

## 许可

[MIT](LICENSE)
