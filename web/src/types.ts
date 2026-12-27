// 与 Go 端 internal/contract 一一对应的类型（那份契约是插件的 API）。

export interface Session {
  id: string
  name: string
  tabName: string
  windowId: number
  windowName: string
  tabIndex: number
  paneIndex: number
  tty: string
  profile: string
  cwd: string
  processing: boolean
  atPrompt: boolean
  selected: boolean
  plugin: string
  attention?: 'blocked' | 'done'
  ask?: string
}

export interface SessionList {
  running: boolean
  sessions: Session[]
}

export interface Action {
  kind: 'send' | 'send-now' | 'key' | 'cd' | 'focus' | 'new-window' | 'close' | 'claude-option'
  sessionId?: string
  text?: string
  key?: string
  path?: string
  enter?: boolean
}

export interface ToolbarItem {
  id: string
  label: string
  action?: Action
  opens?: string // "dir-browser"
  destructive?: boolean
}

export interface DirLink {
  text: string
  path: string
}

export interface TerminalView {
  text: string
  truncated: boolean
  links?: DirLink[]
}

export interface ChatMessage {
  id: string
  role: 'user' | 'assistant' | 'tool'
  text: string
  name?: string
  status?: 'pending' | 'completed' | 'error'
  result?: string
}

export interface PromptOption {
  key: string
  label: string
  detail?: string
  selected: boolean
}

export interface ChatPrompt {
  question: string
  options: PromptOption[]
  text: string
}

export interface ContextUse {
  used: number
  limit: number
}

export interface ChatView {
  source: 'transcript' | 'screen'
  messages: ChatMessage[]
  working: boolean
  mode?: string
  prompt?: ChatPrompt
  menu?: boolean
  context?: ContextUse
  notice?: string
}

export interface LiveViewData {
  plugin: string
  views: string[]
  view: string
  terminal?: TerminalView
  chat?: ChatView
  toolbar: ToolbarItem[]
}

export interface LiveMessage {
  type: 'view' | 'error' | 'beat'
  sessionId?: string
  data?: LiveViewData
  message?: string
  at: number
}

export interface FolderEntry {
  name: string
  kind: 'dir' | 'file'
}

export interface Folder {
  path: string
  parent?: string
  entries: FolderEntry[]
}
