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
  version?: string
}

// /api/update：版本检查快照（GitHub Release，服务端缓存 10 分钟）。
export interface UpdateInfo {
  current: string
  latest?: string
  notes?: string // 发布说明（markdown）
  url?: string
  newer: boolean
  error?: string
}

export interface Upload {
  uploadId: string
  name: string
}

export interface QuestionAnswer {
  op: 'select' | 'focus' | 'toggle' | 'other' | 'next' | 'tab' | 'chat' | 'submit' | 'cancel'
  index?: number
  notes?: string
  text?: string
  other?: string
  direction?: number
}

export interface Action {
  kind:
    | 'send'
    | 'key'
    | 'cd'
    | 'focus'
    | 'new-window'
    | 'new-tab'
    | 'close-tab'
    | 'rename'
    | 'claude-option'
    | 'question'
    | 'rewind-to'
    | 'paste'
  sessionId?: string
  text?: string
  key?: string
  path?: string
  enter?: boolean
  prompt?: string
  answer?: QuestionAnswer
  files?: Upload[]
  direction?: number
  name?: string
  mode?: string // rewind: code | chat
}

export interface ToolbarItem {
  id: string
  label: string
  icon?: string // "up" | "down"
  detail?: string
  action?: Action
  opens?: string // "dir-browser"
  menu?: ToolbarItem[]
  placement?: string // "composer" = 输入框行内
  keepOpen?: boolean // 菜单项点击后保持 popover 打开
  destructive?: boolean
}

// 自定义指令（服务端 ~/.termote/commands.json，全设备共享）。
export interface CustomCommand {
  id: string
  label?: string // 显示名，空时回退到指令内容
  command: string
}

export interface DirLink {
  text: string
  path: string
}

// 终端视图的一段相同样式文本；颜色为 CSS 值，空则继承主题。
export interface TermSpan {
  text: string
  fg?: string
  bg?: string
  bold?: boolean
  faint?: boolean
  italic?: boolean
  underline?: boolean
  strike?: boolean
}

export interface TermLine {
  spans: TermSpan[]
  soft?: boolean // 软换行，与下一行同属一个逻辑行
}

export interface TerminalView {
  text: string
  truncated: boolean
  links?: DirLink[]
  lines?: TermLine[] // 带样式行；空则退回 text 渲染
  numAbove?: number // 视图之上的滚动缓冲行数
}

// /api/buffer 的响应：回看面板分页加载。
export interface ScrollbackData {
  lines: TermLine[]
  numAbove: number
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

// CC 工作中 spinner 行括号里的时长与 token 消耗。
export interface WorkStatus {
  duration?: string // "3m 3s"
  tokens?: string // "↓ 12.6k tokens"
}

export interface QuestionTab {
  label: string
  answered: boolean
}

export interface QuestionOption {
  key: string
  label: string
  detail?: string
  checked: boolean
}

export interface QuestionOther {
  key: string
  text: string
  checked: boolean
}

export interface QuestionNotes {
  text: string
  editing: boolean
}

export interface QuestionReviewAnswer {
  question: string
  answer: string
}

export interface QuestionReview {
  answers: QuestionReviewAnswer[]
  message: string
}

export interface Question {
  tabs: QuestionTab[]
  submitTab: boolean
  prompt: string
  multiSelect: boolean
  options: QuestionOption[]
  other?: QuestionOther
  submit?: string
  chat?: { key?: string }
  cursor: string
  preview?: string
  notes?: QuestionNotes
  review?: QuestionReview
}

export interface InputSkill {
  command: string
  label: string
  description: string
  hint?: string
  source: string
}

export interface BackgroundTask {
  id: string
  kind: 'shell' | 'agent'
  name: string
  status: 'running' | 'completed' | 'error'
  result?: string
  outputPath?: string
}

export interface ChatView {
  source: 'transcript' | 'screen'
  messages: ChatMessage[]
  working: boolean
  work?: WorkStatus
  mode?: string
  prompt?: ChatPrompt
  question?: Question
  menu?: boolean
  shells?: number
  agents?: number
  tasks?: BackgroundTask[]
  context?: ContextUse
  model?: string
  notice?: string
  queued?: string[]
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
