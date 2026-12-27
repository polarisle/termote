# termote

把 iTerm2 会话搬到网页上的小服务器（Go + Vue3）。参考 [afkterm](https://github.com/bborn/afkterm)（本地参考实现在 `~/workspace/afkterm`）。

## 架构

```
浏览器 ──HTTP/WS──► termote (Go, 127.0.0.1:7746)
                      ├─► iTerm2 API（unix socket 上的 WebSocket + protobuf，无 Python）
                      ├─► osascript/JXA（api-auth、窗口管理）
                      └─► 会话插件（plugin 包）
```

关键点：iTerm2 的 "Python API" 本质是 unix socket 上的 WebSocket（子协议
`api.iterm2.com`）+ protobuf，Go 直连即可，无需 Python 组件。协议细节见
`internal/itermapi/proto.go` 与 `client.go` 的注释（cookie 单次有效、
`x-iterm2-library-version` 必须为 "名字 版本" 两段格式等）。

## 插件模型

插件 = 对某类终端会话的交互增强（`internal/plugin`）。前端只有两个扩展点：

1. **呈现方式**（`views`：`terminal` / `chat`，可切换）
2. **工具条**（输入框上方的动作按钮，服务端插件算好可见性，前端纯渲染）

工具条按钮内嵌 `Action`，与输入框发送共用同一条执行管线。内置两个插件：

- **claude-code**：transcript 聊天视图（`~/.claude` 会话记录 → 消息流 + 工具调用）、
  权限菜单变按钮、模式切换/停止工具条、上下文用量。检测链：iTerm jobName +
  批量 ps 兜底（覆盖 caffeinate 等包装器）
- **shell**（兜底，永远认领）：终端视图、屏幕目录 linkify（点击 ls 输出里的
  目录名即 cd）、跳转目录浏览面板、常用键

Claude 输入协议：括号粘贴 + 单独发送的 Enter（同一批到达会被当作粘贴的一部分）；
选项按钮 = 数字键选中 + 屏幕确认后才补 Enter。

会话列表聚合 attention 状态：🔴 需要你（权限菜单，附问题文本）/ 🟢 完成
（回合结束待查看，打开即清除），支持"需要处理"过滤。聊天消息支持 Markdown
渲染。PWA 可安装（添加到主屏幕）。

## 开发

```sh
# 后端（需 macOS + iTerm2 开启 Python API：Settings → General → Magic）
go run ./cmd/termote            # :7746，局域网可访问

# 前端（另一个终端，vite dev 代理到 :7746）
cd web && npm install && npm run dev

# 构建
make build   # 前端 dist + Go 二进制 bin/termote
```

首次运行 macOS 会弹自动化权限确认（osascript 控制 iTerm2），点允许即可。

## 安全

- 无鉴权，默认监听所有接口（`:7746`），局域网内任意设备可直接访问 —— 仅在可信网络使用；如需收紧改 `--addr 127.0.0.1:7746`
- termote 能向终端输入命令，等同于远程 shell，请自行权衡
- 目录浏览与 cd 可访问全盘（本来就等于远程 shell，不做形式化限制）
- 首次监听时 macOS 防火墙可能弹入站连接确认

## 状态

v0.2：shell 插件（终端视图/cd 跳转/输入）+ claude-code 插件（聊天视图/权限按钮/
工具条）跑通。transcript 文件监听（fsnotify 加速推送）、AskUserQuestion 完整
状态机、markdown 渲染为待办。
