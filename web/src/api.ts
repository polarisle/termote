// 服务端 API 客户端：HTTP 接口 + live WebSocket（自动重连）。
import type { Action, CustomCommand, Folder, InputSkill, LiveMessage, ScrollbackData, SessionList, UpdateInfo, Upload } from './types'

export async function fetchSessions(): Promise<SessionList> {
  const r = await fetch('/api/sessions')
  if (!r.ok) throw new Error(`sessions: ${r.status}`)
  return r.json()
}

/** 检查更新：服务端查 GitHub Release（缓存 10 分钟，前端随便调）。 */
export async function fetchUpdate(): Promise<UpdateInfo> {
  const r = await fetch('/api/update')
  if (!r.ok) throw new Error(`update: ${r.status}`)
  return r.json()
}

/** 手动更新：下载校验替换二进制，服务端随后自行重启；返回新版本号。 */
export async function applyUpdate(): Promise<{ applied: string }> {
  const r = await fetch('/api/update/apply', { method: 'POST' })
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `update apply: ${r.status}`)
  }
  return r.json()
}

export async function postAction(a: Action): Promise<void> {
  const r = await fetch('/api/action', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(a),
  })
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `action: ${r.status}`)
  }
}

export async function fetchFolder(path: string): Promise<Folder> {
  const r = await fetch(`/api/fs?path=${encodeURIComponent(path)}`)
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `fs: ${r.status}`)
  }
  return r.json()
}

/** 滚动回看：带样式行的只读快照（分页由 lines 递增实现）。 */
export async function fetchBuffer(sessionId: string, lines: number): Promise<ScrollbackData> {
  const r = await fetch(`/api/buffer?session=${encodeURIComponent(sessionId)}&lines=${lines}`)
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `buffer: ${r.status}`)
  }
  return r.json()
}

export async function fetchInputOptions(sessionId: string): Promise<{ skills: InputSkill[]; truncated: boolean }> {
  const r = await fetch(`/api/input-options?session=${encodeURIComponent(sessionId)}`)
  if (!r.ok) return { skills: [], truncated: false }
  return r.json()
}

export async function fetchGitBranch(sessionId: string): Promise<string> {
  const r = await fetch(`/api/git-branch?session=${encodeURIComponent(sessionId)}`)
  if (!r.ok) return ''
  return (await r.json()).branch ?? ''
}

export async function fetchTaskOutput(path: string): Promise<string> {
  const r = await fetch(`/api/task-output?path=${encodeURIComponent(path)}`)
  if (!r.ok) return ''
  return (await r.json()).text ?? ''
}

/** 自定义指令：服务端全量存取（~/.termote/commands.json，全设备共享）。 */
export async function fetchCustomCommands(): Promise<CustomCommand[]> {
  const r = await fetch('/api/custom-commands')
  if (!r.ok) throw new Error(`custom-commands: ${r.status}`)
  const body = (await r.json()) as { commands?: CustomCommand[] }
  return body.commands ?? []
}

export async function saveCustomCommands(commands: CustomCommand[]): Promise<void> {
  const r = await fetch('/api/custom-commands', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ commands }),
  })
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `custom-commands: ${r.status}`)
  }
}

/** 行编辑代理：把输入框内容同步到真实命令行执行 Tab/↑/↓，读回结果行。 */
export async function lineOp(sessionId: string, text: string, op: 'tab' | 'up' | 'down'): Promise<{ line: string; tail: string[] }> {
  const r = await fetch('/api/line-op', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ sessionId, text, op }),
  })
  if (!r.ok) return { line: text, tail: [] }
  return r.json()
}

export async function uploadFile(sessionId: string, file: File): Promise<Upload> {
  const form = new FormData()
  form.append('sessionId', sessionId)
  form.append('file', file, file.name)
  const r = await fetch('/api/upload', { method: 'POST', body: form })
  if (!r.ok) {
    const body = await r.json().catch(() => ({}))
    throw new Error(body.error || `upload: ${r.status}`)
  }
  return r.json()
}

type Listener = (msg: LiveMessage) => void

export class LiveSocket {
  private ws: WebSocket | null = null
  private subbed = new Set<string>()
  private listeners = new Set<Listener>()
  private closed = false
  private retryDelay = 500
  connected = false

  onMessage(fn: Listener): () => void {
    this.listeners.add(fn)
    return () => this.listeners.delete(fn)
  }

  start(): void {
    this.closed = false
    this.connect()
  }

  stop(): void {
    this.closed = true
    this.ws?.close()
    this.ws = null
  }

  private connect(): void {
    if (this.closed) return
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${proto}//${location.host}/ws`)
    this.ws = ws
    ws.onopen = () => {
      this.connected = true
      this.retryDelay = 500
      for (const id of this.subbed) {
        ws.send(JSON.stringify({ type: 'subscribe', sessionId: id }))
      }
    }
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data) as LiveMessage
        for (const fn of this.listeners) fn(msg)
      } catch {
        /* 忽略无法解析的消息 */
      }
    }
    ws.onclose = () => {
      this.connected = false
      if (this.ws === ws) this.ws = null
      if (!this.closed) {
        setTimeout(() => this.connect(), this.retryDelay)
        this.retryDelay = Math.min(this.retryDelay * 2, 5000)
      }
    }
    ws.onerror = () => ws.close()
  }

  subscribe(sessionId: string): void {
    this.subbed.add(sessionId)
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'subscribe', sessionId }))
    }
  }

  unsubscribe(sessionId: string): void {
    this.subbed.delete(sessionId)
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify({ type: 'unsubscribe', sessionId }))
    }
  }
}
