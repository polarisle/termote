<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import MarkdownIt from 'markdown-it'
import type { ChatMessage, ChatView as ChatViewData, QuestionAnswer } from '../types'
import { fetchGitBranch } from '../api'
import { escapeHtml, highlightLines, langForPath } from '../highlight'
import 'highlight.js/styles/github-dark.css'

const props = defineProps<{ view: ChatViewData; sessionId: string; cwd?: string }>()
const emit = defineEmits<{
  option: [key: string]
  answer: [prompt: string, answer: QuestionAnswer]
  openTasks: []
}>()

// html:false 转义原始 HTML；breaks 把单换行渲染成 <br>，适合聊天。
const md = new MarkdownIt({ html: false, breaks: true, linkify: true })

function render(text: string): string {
  return md.render(text)
}

const expanded = ref(new Set<string>())
const scroller = ref<HTMLElement | null>(null)
const otherText = ref('')

// ── 滚动跟随：只有用户停在最底部才自动滚动 ────────────────────────────────────

// 距底部小于该值（px）视为"在最底部"，留少量余量容忍子像素与惯性回弹。
const BOTTOM_GAP = 24
const atBottom = ref(true)

function bottomGap(el: HTMLElement): number {
  return el.scrollHeight - el.scrollTop - el.clientHeight
}

// 滚动事件里更新 atBottom：程序滚动与用户滚动都会经过这里收敛到真实位置。
function onScroll() {
  const el = scroller.value
  if (!el) return
  atBottom.value = bottomGap(el) < BOTTOM_GAP
}

function scrollToBottom(smooth: boolean) {
  const el = scroller.value
  if (!el) return
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' })
}

// 视口尺寸变化（旋转屏、手机键盘）后在底部则钉住，否则重算按钮可见性。
let resizeOb: ResizeObserver | undefined
onMounted(() => {
  resizeOb = new ResizeObserver(() => {
    const el = scroller.value
    if (!el) return
    if (atBottom.value) el.scrollTop = el.scrollHeight
    else atBottom.value = bottomGap(el) < BOTTOM_GAP
  })
  if (scroller.value) resizeOb.observe(scroller.value)
})

onBeforeUnmount(() => resizeOb?.disconnect())

// 展开/折叠工具详情会改变内容高度；在底部时钉住底部，保证视野内容稳定。
async function toggle(id: string) {
  const s = new Set(expanded.value)
  if (s.has(id)) s.delete(id)
  else s.add(id)
  expanded.value = s
  await nextTick()
  const el = scroller.value
  if (el && atBottom.value) el.scrollTop = el.scrollHeight
}

// ── 工具调用结构化渲染 ───────────────────────────────────────────────────────

interface DiffLine {
  html: string
  kind: 'del' | 'add' | 'ctx'
}

interface ToolShape {
  kind: 'diff' | 'code' | 'bash' | 'json'
  file?: string
  lang: string
  diff?: DiffLine[]
  codeLines?: string[]
}

/** 解析工具输入，决定高亮呈现：Edit→diff，Write→代码，Bash→命令，其余→JSON。 */
function toolShape(m: ChatMessage): ToolShape | null {
  let input: Record<string, unknown>
  try {
    input = JSON.parse(m.text)
  } catch {
    return null
  }
  if (typeof input !== 'object' || input === null) return null
  const file = typeof input.file_path === 'string' ? input.file_path : ''
  const oldStr = typeof input.old_string === 'string' ? input.old_string : ''
  const newStr = typeof input.new_string === 'string' ? input.new_string : ''
  if (m.name === 'Edit' && (oldStr || newStr)) {
    const lang = langForPath(file)
    const diff: DiffLine[] = []
    for (const l of highlightLines(oldStr, lang)) diff.push({ html: l, kind: 'del' })
    for (const l of highlightLines(newStr, lang)) diff.push({ html: l, kind: 'add' })
    return { kind: 'diff', file, lang, diff }
  }
  const content = typeof input.content === 'string' ? input.content : ''
  if (m.name === 'Write' && content) {
    return { kind: 'code', file, lang: langForPath(file), codeLines: highlightLines(content, langForPath(file)) }
  }
  const command = typeof input.command === 'string' ? input.command : ''
  if (command && (m.name === 'Bash' || m.name === 'Output')) {
    return { kind: 'bash', lang: 'bash', codeLines: highlightLines(command, 'bash') }
  }
  return null
}

function shortPath(p: string): string {
  return p.replace(/^\/Users\/[^/]+/, '~')
}

function fallbackJson(m: ChatMessage): string {
  return escapeHtml(m.text)
}

/** 折叠行摘要：优先取工具输入里的关键信息，避免 JSON 第一行的 "{"。 */
function toolSummary(m: ChatMessage): string {
  try {
    const input = JSON.parse(m.text)
    if (typeof input === 'object' && input !== null) {
      if (typeof input.file_path === 'string' && input.file_path)
        return input.file_path.split('/').pop() ?? input.file_path
      if (typeof input.command === 'string' && input.command) return input.command.slice(0, 120)
      if (typeof input.description === 'string' && input.description) return input.description.slice(0, 120)
      if (typeof input.pattern === 'string' && input.pattern) return input.pattern
      if (typeof input.url === 'string' && input.url) return input.url
      if (typeof input.path === 'string' && input.path) return input.path
      if (typeof input.query === 'string' && input.query) return input.query.slice(0, 120)
      if (typeof input.prompt === 'string' && input.prompt) return input.prompt.slice(0, 120)
    }
  } catch {
    /* 输入不是 JSON（纯文本工具）：走回退 */
  }
  const first = (m.result || m.text).split('\n').find((l) => l.trim())
  return first?.slice(0, 120) ?? ''
}

// 新消息到达时跟随到底部；进入会话（或切换回来）先无条件跳到最新内容，
// 之后只在用户本就停在最底部时才自动跟随（读历史时不打扰，显示回底按钮）。
// 例外：自己刚发出的消息追加到末尾时无条件跳底，否则发消息后看不到内容。
let jumpedFor = ''
let prevLen = 0
watch(
  () =>
    [
      props.sessionId,
      props.view.messages.length,
      props.view.queued?.length ?? 0,
      !!props.view.prompt,
      props.view.working,
    ] as const,
  async () => {
    await nextTick()
    const el = scroller.value
    if (!el) return
    const msgs = props.view.messages
    if (jumpedFor !== props.sessionId) {
      if (msgs.length > 0) {
        jumpedFor = props.sessionId
        prevLen = msgs.length
        atBottom.value = true
        el.scrollTop = el.scrollHeight
      }
      return
    }
    const grew = msgs.length > prevLen
    prevLen = msgs.length
    if (grew && msgs[msgs.length - 1].role === 'user') {
      atBottom.value = true
      el.scrollTop = el.scrollHeight
      return
    }
    if (atBottom.value) el.scrollTop = el.scrollHeight
  },
)

function ctxText(c: { used: number; limit: number }): string {
  const fmt = (n: number) => `${Math.round(n / 1000)}k`
  return `🧠 ${fmt(c.used)}/${fmt(c.limit)}`
}

function ctxHot(c: { used: number; limit: number }): boolean {
  return c.used / c.limit >= 0.8
}

// ── 会话信息 popover：目录 / 分支 / 模型 ────────────────────────────────────

const infoOpen = ref(false)
const branch = ref('')
const branchLoading = ref(false)

async function toggleInfo() {
  infoOpen.value = !infoOpen.value
  if (infoOpen.value && branch.value === '' && !branchLoading.value) {
    branchLoading.value = true
    branch.value = await fetchGitBranch(props.sessionId).catch(() => '')
    branchLoading.value = false
  }
}

// 点击面板/触发按钮之外任意处关闭。
function onInfoDocClick(e: Event) {
  const t = e.target as HTMLElement | null
  if (t && t.closest('.chat-status')) return
  infoOpen.value = false
}

watch(
  infoOpen,
  (v) => {
    if (v) document.addEventListener('click', onInfoDocClick)
    else document.removeEventListener('click', onInfoDocClick)
  },
)

onBeforeUnmount(() => document.removeEventListener('click', onInfoDocClick))

const shortCwd = computed(() => (props.cwd ?? '').replace(/^\/Users\/[^/]+/, '~'))

const q = computed(() => props.view.question)

function ans(a: QuestionAnswer) {
  if (!q.value) return
  emit('answer', q.value.prompt, a)
}

// 其他答案框回车提交；IME 合成中的回车是选字，不提交。
function otherEnter(e: KeyboardEvent) {
  if (e.isComposing) return
  e.preventDefault()
  if (!q.value) return
  ans({ op: q.value.multiSelect ? 'next' : 'other', text: otherText.value, other: otherText.value })
}
</script>

<template>
  <div class="chat">
    <div class="chat-status">
      <span v-if="view.working" class="working-dot" />
      <span v-if="view.working" class="status-text">工作中…</span>
      <span v-else-if="view.prompt || view.question" class="status-text need">等待你的确认</span>
      <span v-else-if="view.menu" class="status-text need">屏幕上有菜单</span>
      <span v-else class="status-text">空闲</span>
      <span v-if="view.work?.duration" class="status-work">{{ view.work.duration }}</span>
      <span v-if="view.work?.tokens" class="status-work">{{ view.work.tokens }}</span>
      <button
        v-if="view.shells"
        class="status-task"
        title="点击查看后台任务"
        @click.stop="emit('openTasks')"
      >
        {{ view.shells }} shell{{ view.shells > 1 ? 's' : '' }}
      </button>
      <button
        v-if="view.agents"
        class="status-task"
        title="点击查看后台任务"
        @click.stop="emit('openTasks')"
      >
        {{ view.agents }} agent{{ view.agents > 1 ? 's' : '' }}
      </button>
      <span v-if="view.context" class="status-ctx" :class="{ hot: ctxHot(view.context) }">{{ ctxText(view.context) }}</span>
      <button class="info-btn" title="会话信息" @click.stop="toggleInfo">
        <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
          <circle cx="5" cy="12" r="1.9" fill="currentColor" />
          <circle cx="12" cy="12" r="1.9" fill="currentColor" />
          <circle cx="19" cy="12" r="1.9" fill="currentColor" />
        </svg>
      </button>
      <div v-if="infoOpen" class="info-popover" @click.stop>
        <div class="info-row">
          <span class="info-label">目录</span>
          <span class="info-val mono">{{ shortCwd || '—' }}</span>
        </div>
        <div class="info-row">
          <span class="info-label">分支</span>
          <span class="info-val mono">{{ branchLoading ? '…' : branch || '—' }}</span>
        </div>
        <div class="info-row">
          <span class="info-label">模型</span>
          <span class="info-val mono">{{ view.model || '—' }}</span>
        </div>
      </div>
    </div>

    <div class="chat-scroll-wrap">
      <div class="chat-scroll" ref="scroller" @scroll="onScroll">
        <div v-if="view.notice" class="chat-notice">{{ view.notice }}</div>

        <div v-for="m in view.messages" :key="m.id" class="msg" :class="m.role">
          <!-- 用户消息：右侧气泡 -->
          <div v-if="m.role === 'user'" class="bubble">{{ m.text }}</div>

          <!-- 助手消息：Markdown 渲染 -->
          <div v-else-if="m.role === 'assistant'" class="assistant-text md" v-html="render(m.text)"></div>

          <!-- 工具调用：紧凑一行，点击展开（Edit/Write/Bash 有代码高亮） -->
          <button v-else class="tool-row" :class="m.status" @click="toggle(m.id)">
            <span class="tool-icon">{{
              m.status === 'error' ? '✗' : m.status === 'pending' ? '◌' : '✓'
            }}</span>
            <span class="tool-name">{{ m.name || 'Tool' }}</span>
            <span class="tool-summary">{{ toolSummary(m) }}</span>
            <span class="tool-chev">{{ expanded.has(m.id) ? '▾' : '▸' }}</span>
            <div v-if="expanded.has(m.id)" class="tool-detail" @click.stop>
              <template v-if="toolShape(m)">
                <!-- Edit：diff 呈现，旧行红、新行绿，均按文件语言高亮 -->
                <div v-if="toolShape(m)!.kind === 'diff'" class="diff">
                  <div v-if="toolShape(m)!.file" class="diff-file">{{ shortPath(toolShape(m)!.file!) }}</div>
                  <div class="diff-body">
                    <div
                      v-for="(l, i) in toolShape(m)!.diff"
                      :key="i"
                      class="diff-line"
                      :class="l.kind"
                    ><span class="diff-mark">{{ l.kind === 'del' ? '−' : '+' }}</span><span class="diff-code" v-html="l.html"></span></div>
                  </div>
                </div>
                <!-- Write：整块代码高亮 -->
                <div v-else-if="toolShape(m)!.kind === 'code'" class="code-block">
                  <div v-if="toolShape(m)!.file" class="diff-file">{{ shortPath(toolShape(m)!.file!) }}</div>
                  <pre class="hljs code-pre"><code><span v-for="(l, i) in toolShape(m)!.codeLines" :key="i" v-html="l + '\n'"></span></code></pre>
                </div>
                <!-- Bash：命令高亮 -->
                <pre v-else-if="toolShape(m)!.kind === 'bash'" class="hljs code-pre one"><code><span v-for="(l, i) in toolShape(m)!.codeLines" :key="i" v-html="l + '\n'"></span></code></pre>
              </template>
              <div v-else-if="m.text" class="tool-block"><div class="tool-block-label">输入</div><pre>{{ fallbackJson(m) }}</pre></div>
              <div v-if="m.result" class="tool-block"><div class="tool-block-label">结果</div><pre>{{ m.result }}</pre></div>
            </div>
          </button>
        </div>
        <!-- 忙时发送的排队消息：还没进对话记录，单独一框展示 -->
        <div v-if="view.queued?.length" class="queued-box">
          <div class="queued-label">排队中 · 本轮结束后发送</div>
          <div v-for="(t, i) in view.queued" :key="i" class="queued-item">{{ t }}</div>
        </div>
      </div>
      <!-- 不在最底部时显示的回底按钮（滚动区底部居中） -->
      <button
        v-if="!atBottom"
        class="jump-btn"
        title="回到底部"
        aria-label="回到底部"
        @click="scrollToBottom(true)"
      >
        <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
          <path d="M6 9l6 6 6-6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
      </button>
    </div>

    <!-- AskUserQuestion 对话框 -->
    <div v-if="q" class="prompt-card">
      <div v-if="q.tabs.length || q.submitTab" class="q-tabs">
        <button
          v-for="(t, i) in q.tabs"
          :key="i"
          class="q-tab"
          :class="{ answered: t.answered }"
          @click="ans({ op: 'tab', direction: i === 0 && q.tabs.length > 1 ? -1 : 0 })"
        >
          {{ t.answered ? '✔' : '☐' }} {{ t.label }}
        </button>
      </div>
      <div v-if="q.review">
        <div class="prompt-question">确认答案</div>
        <div v-for="(a, i) in q.review.answers" :key="i" class="q-answer">
          <div class="q-answer-q">{{ a.question }}</div>
          <div class="q-answer-a">{{ a.answer }}</div>
        </div>
        <button class="prompt-option selected" @click="ans({ op: 'submit' })">提交答案</button>
        <button class="prompt-option" @click="ans({ op: 'cancel' })">取消</button>
      </div>
      <template v-else>
        <div class="prompt-question">{{ q.prompt }}</div>
        <div v-if="q.preview" class="q-preview">{{ q.preview }}</div>
        <button
          v-for="(o, i) in q.options"
          :key="o.key"
          class="prompt-option"
          :class="{ selected: q.cursor === `option:${i}`, checked: o.checked }"
          @click="ans(q.multiSelect ? { op: 'toggle', index: i } : { op: 'select', index: i })"
        >
          <span class="prompt-label">
            <span v-if="q.multiSelect" class="q-box">{{ o.checked ? '☑' : '☐' }}</span>
            {{ o.label }}
          </span>
          <span v-if="o.detail" class="prompt-detail">{{ o.detail }}</span>
        </button>
        <div v-if="q.other" class="q-other">
          <input
            v-model="otherText"
            :placeholder="q.other.text || '输入其他答案…'"
            @keydown.enter="otherEnter"
          />
          <button
            v-if="q.multiSelect"
            class="tool-btn"
            @click="ans({ op: 'next', other: otherText })"
          >
            {{ q.submit === 'Next' ? '下一题' : '提交' }}
          </button>
        </div>
        <div class="prompt-actions">
          <button v-if="q.chat" class="prompt-mini" @click="ans({ op: 'chat' })">聊聊这个</button>
          <button class="prompt-mini danger" @click="ans({ op: 'cancel' })">取消 (esc)</button>
        </div>
      </template>
    </div>

    <!-- 权限/确认菜单：选项变按钮 -->
    <div v-else-if="view.prompt" class="prompt-card">
      <div class="prompt-question">{{ view.prompt.question || 'Claude 在等你确认' }}</div>
      <button
        v-for="o in view.prompt.options"
        :key="o.key"
        class="prompt-option"
        :class="{ selected: o.selected }"
        @click="emit('option', o.key)"
      >
        <span class="prompt-label">{{ o.label }}</span>
        <span v-if="o.detail" class="prompt-detail">{{ o.detail }}</span>
      </button>
      <div class="prompt-hint">点击选项即选择；需要确认时再点工具条 ⏎</div>
    </div>
  </div>
</template>

<style scoped>
.chat {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;
}

.chat-status {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 14px;
  border-bottom: 1px solid var(--border);
  background: linear-gradient(180deg, rgba(30, 38, 52, 0.5), rgba(22, 28, 38, 0.35));
  -webkit-backdrop-filter: blur(18px) saturate(170%);
  backdrop-filter: blur(18px) saturate(170%);
  font-size: 12px;
  color: var(--text-dim);
}

.working-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--accent);
  animation: pulse 1.6s ease-in-out infinite;
}

.status-text.need {
  color: #e8b34b;
}

/* 工作中状态行的时长 / token 消耗（等宽小字） */
.status-work {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  color: var(--text-dim);
}

/* 状态行右侧组：任务 → 上下文 → ⋯ */
.status-task {
  margin-left: auto;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12px;
  color: #e8b34b;
  padding: 1px 8px;
  border: 1px solid #8a6d2f;
  border-radius: 999px;
}

.status-task + .status-task,
.status-task + .status-ctx {
  margin-left: 6px;
}

.status-ctx {
  margin-left: auto;
  font-family: ui-monospace, Menlo, monospace;
  color: var(--text-dim);
}

.status-ctx.hot {
  color: #e8b34b;
  font-weight: 600;
}

.info-btn {
  flex: none;
  display: inline-flex;
  align-items: center;
  color: var(--text-dim);
  padding: 2px 4px;
}

.chat-status {
  position: relative;
}

.info-popover {
  position: absolute;
  top: calc(100% + 4px);
  right: 10px;
  z-index: 12;
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(28px) saturate(180%);
  backdrop-filter: blur(28px) saturate(180%);
  box-shadow: var(--rim), var(--shadow);
  border-radius: 14px;
  padding: 8px 12px;
  min-width: 200px;
  max-width: min(320px, calc(100vw - 48px));
}

.info-row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  padding: 5px 0;
  font-size: 13px;
}

.info-row + .info-row {
  border-top: 1px solid var(--border);
}

.info-label {
  flex: none;
  color: var(--text-dim);
  font-size: 12px;
}

.info-val {
  min-width: 0;
  word-break: break-all;
  text-align: right;
  flex: 1;
}

.info-val.mono {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12px;
}

/* 滚动区外层：只为了给回底按钮一个定位上下文 */
.chat-scroll-wrap {
  position: relative;
  flex: 1;
  min-height: 0;
  display: flex;
}

.chat-scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 12px 14px;
  -webkit-overflow-scrolling: touch;
}

/* 不在最底部时悬浮的"回到底部"按钮，滚动区底部居中 */
.jump-btn {
  position: absolute;
  left: 50%;
  bottom: 14px;
  transform: translateX(-50%);
  z-index: 5;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  border-radius: 50%;
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(20px) saturate(175%);
  backdrop: blur(20px) saturate(175%);
  box-shadow: var(--rim), var(--shadow);
  color: var(--text);
}

.chat-notice {
  color: var(--text-dim);
  font-size: 12px;
  text-align: center;
  padding: 6px 0 10px;
}

.msg {
  margin-bottom: 10px;
}

.msg.user {
  display: flex;
  justify-content: flex-end;
}

/* 忙时排队的消息：还没正式进对话，虚线框表示等待状态 */
.queued-box {
  margin: 4px 0 10px;
  border: 1px dashed var(--border);
  border-radius: 10px;
  padding: 8px 12px;
}

.queued-label {
  font-size: 11px;
  color: var(--text-dim);
  margin-bottom: 4px;
}

.queued-item {
  font-size: 13px;
  color: var(--text-dim);
  padding: 3px 0;
  white-space: pre-wrap;
  word-break: break-word;
}

.bubble {
  max-width: 86%;
  background: linear-gradient(160deg, rgba(85, 170, 255, 0.24), rgba(127, 220, 255, 0.12));
  box-shadow: var(--rim);
  border-radius: 16px 16px 5px 16px;
  padding: 8px 12px;
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 14px;
}

.assistant-text {
  white-space: pre-wrap;
  word-break: break-word;
  font-size: 14px;
  line-height: 1.55;
  padding: 2px 0;
}

.tool-row {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
  width: 100%;
  text-align: left;
  padding: 6px 8px;
  border-radius: 8px;
  font-size: 12.5px;
  color: var(--text-dim);
}

.tool-row:hover {
  background: var(--bg-hover);
}

.tool-row.error .tool-icon {
  color: var(--danger);
}

.tool-row.completed .tool-icon {
  color: var(--ok);
}

.tool-name {
  color: var(--accent);
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12px;
}

.tool-summary {
  flex: 1;
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
}

.tool-chev {
  color: var(--text-dim);
}

.tool-detail {
  width: 100%;
  margin-top: 6px;
}

.tool-block {
  margin-bottom: 6px;
}

.tool-block-label {
  font-size: 10px;
  text-transform: uppercase;
  letter-spacing: 0.08em;
  color: var(--text-dim);
  margin-bottom: 2px;
}

.tool-detail pre {
  margin: 0;
  background: var(--term-bg);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 8px;
  font-size: 11.5px;
  line-height: 1.45;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 240px;
  overflow: auto;
}

/* 代码高亮（hljs github-dark 微调：透明背景贴合卡片） */
.diff,
.code-block {
  margin-bottom: 6px;
}

.diff-file {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11px;
  color: var(--text-dim);
  margin-bottom: 4px;
  word-break: break-all;
}

.diff-body {
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow: hidden;
  max-height: 300px;
  overflow-y: auto;
}

.diff-line {
  display: flex;
  align-items: baseline;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  line-height: 1.5;
  min-width: 100%;
  width: max-content;
}

.diff-mark {
  flex: none;
  width: 18px;
  text-align: center;
  user-select: none;
  opacity: 0.7;
}

.diff-code {
  white-space: pre;
  padding-right: 12px;
}

.diff-line.del {
  background: rgba(255, 107, 107, 0.09);
}

.diff-line.del .diff-mark {
  color: var(--danger);
}

.diff-line.add {
  background: rgba(86, 194, 113, 0.09);
}

.diff-line.add .diff-mark {
  color: var(--ok);
}

.code-pre {
  margin: 0;
  background: var(--term-bg) !important;
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 8px 10px;
  font-size: 11.5px;
  line-height: 1.5;
  max-height: 300px;
  overflow: auto;
}

.code-pre code {
  white-space: pre;
  display: block;
  min-width: fit-content;
  width: max-content;
}

.code-pre.one {
  white-space: pre-wrap;
}

/* 问答/权限卡片：内容超高时收缩并在卡内滚动（min-height:0 解除 flex 的
   content 下限），不再溢出盖住下方工具条；下方还有工具条与输入框，
   底部安全区留白交给它们，这里只留常规内边距。 */
.prompt-card {
  min-height: 0;
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
  border-top: 1px solid var(--border);
  background: linear-gradient(0deg, rgba(26, 33, 45, 0.6), rgba(30, 38, 52, 0.42));
  -webkit-backdrop-filter: blur(24px) saturate(175%);
  backdrop-filter: blur(24px) saturate(175%);
  padding: 12px 14px;
}

.prompt-option {
  display: block;
  width: 100%;
  text-align: left;
  border: 1px solid var(--border);
  box-shadow: var(--rim);
  background: var(--glass-soft);
  border-radius: 12px;
  padding: 10px 12px;
  margin-bottom: 8px;
  transition: background 0.15s ease;
}

.prompt-question {
  font-size: 14px;
  font-weight: 600;
  margin-bottom: 10px;
  white-space: pre-wrap;
}

.prompt-option.selected {
  border-color: var(--accent);
  background: rgba(85, 170, 255, 0.12);
}

.prompt-label {
  display: block;
  font-size: 14px;
}

.prompt-detail {
  display: block;
  color: var(--text-dim);
  font-size: 12px;
  margin-top: 2px;
}

.prompt-hint {
  color: var(--text-dim);
  font-size: 11px;
  text-align: center;
}

.q-tabs {
  display: flex;
  gap: 6px;
  overflow-x: auto;
  margin-bottom: 10px;
}

.q-tab {
  flex: none;
  font-size: 12px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--border);
  color: var(--text-dim);
}

.q-tab.answered {
  color: var(--ok);
  border-color: rgba(86, 194, 113, 0.4);
}

.prompt-option.checked .prompt-label {
  color: var(--accent);
}

.q-box {
  margin-right: 4px;
}

.q-preview {
  background: var(--term-bg);
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 10px;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  white-space: pre-wrap;
  max-height: 180px;
  overflow: auto;
  margin-bottom: 10px;
}

.q-other {
  display: flex;
  gap: 8px;
  margin-bottom: 8px;
}

.q-other input {
  flex: 1;
  min-width: 0;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--text);
  padding: 9px 12px;
  font-size: 14px;
  outline: none;
}

.q-other input:focus {
  border-color: var(--accent-dim);
}

.prompt-actions {
  display: flex;
  gap: 8px;
  justify-content: center;
}

.prompt-mini {
  font-size: 12px;
  color: var(--text-dim);
  padding: 6px 12px;
  border-radius: 8px;
  border: 1px solid var(--border);
}

.prompt-mini.danger {
  color: var(--danger);
}

.q-answer {
  margin-bottom: 8px;
  padding: 8px 10px;
  border-radius: 8px;
  background: var(--bg);
}

.q-answer-q {
  font-size: 12px;
  color: var(--text-dim);
}

.q-answer-a {
  font-size: 14px;
  white-space: pre-wrap;
}
</style>
