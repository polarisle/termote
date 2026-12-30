<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { fetchInputOptions, postAction } from '../api'
import type { InputSkill, LiveViewData, QuestionAnswer, Session, Upload } from '../types'
import Toolbar from './Toolbar.vue'
import Composer from './Composer.vue'
import TerminalView from './TerminalView.vue'
import ChatView from './ChatView.vue'
import DirBrowser from './DirBrowser.vue'
import TaskPanel from './TaskPanel.vue'
import RewindPicker from './RewindPicker.vue'
import ScrollbackPanel from './ScrollbackPanel.vue'

const props = defineProps<{
  session: Session
  sessions: Session[]
  view: LiveViewData | null
}>()

const emit = defineEmits<{ back: []; switch: [id: string]; cleared: [] }>()

const browserOpen = ref(false)
const menuOpen = ref(false)
const renameOpen = ref(false)
const renameText = ref('')
const viewKind = ref<string>('')
const skills = ref<InputSkill[]>([])
const isClaude = computed(() => props.view?.plugin === 'claude-code')

// 每个会话记住上次选的呈现（chat/term 切换）。
watch(
  () => [props.session.id, props.view?.views] as const,
  ([, views]) => {
    if (!views?.length) return
    const saved = localStorage.getItem(`termote:view:${props.session.id}`)
    if (saved && views.includes(saved)) {
      viewKind.value = saved
    } else {
      viewKind.value = props.view?.view ?? views[0]
    }
  },
)

// claude 会话加载 "/" 建议（按 cwd 缓存在服务端）。
watch(
  () => [props.session.id, isClaude.value, props.session.cwd] as const,
  async ([id, claude]) => {
    if (!claude) return
    const r = await fetchInputOptions(id)
    skills.value = r.skills
  },
  { immediate: true },
)

const activeView = computed(() => {
  if (viewKind.value && props.view?.views.includes(viewKind.value)) return viewKind.value
  return props.view?.view ?? 'terminal'
})

// 同窗口的 tab 条：多 tab 时显示在标题栏下，点击切换。
const windowTabs = computed(() =>
  props.sessions
    .filter((s) => s.windowId === props.session.windowId)
    .sort((a, b) => a.tabIndex - b.tabIndex),
)

// 工具条项按 Placement 分流：工具条 vs composer 行内。
const barItems = computed(() => (props.view?.toolbar ?? []).filter((t) => t.placement !== 'composer'))
const composerItems = computed(() => (props.view?.toolbar ?? []).filter((t) => t.placement === 'composer'))

async function onComposerAction(item: { id?: string; action?: import('../types').Action }) {
  if (!item.action) return
  // /clear 先乐观清空本地消息：CC 落盘新 transcript 后服务端才会推空列表。
  if (item.id === 'clear') emit('cleared')
  await postAction({ ...item.action, sessionId: props.session.id })
}

function switchView(kind: string) {
  viewKind.value = kind
  localStorage.setItem(`termote:view:${props.session.id}`, kind)
}

async function cd(path: string) {
  await postAction({ kind: 'cd', sessionId: props.session.id, path })
}

const composerRef = ref<InstanceType<typeof Composer> | null>(null)

async function onToolbar(item: { id?: string; action?: import('../types').Action }) {
  if (!item.action) return
  // ↑/↓ 走行编辑代理：历史召回并读回到输入框（裸按键在终端侧，看不见）。
  if (item.id === 'up' || item.id === 'down') {
    void composerRef.value?.remoteLineOp(item.id)
    return
  }
  await postAction({ ...item.action, sessionId: props.session.id })
}

// 自定义指令：写入真实命令行（不发 Enter），并回填输入框供继续编辑。
// 发送动作会先清行（^U），先写后发不会叠加。
async function onCustomCommand(text: string) {
  await postAction({ kind: 'send', sessionId: props.session.id, text, enter: false })
  composerRef.value?.fillText(text)
}

async function send(text: string, files: Upload[]) {
  await postAction({
    kind: 'send',
    sessionId: props.session.id,
    text,
    files,
    enter: true,
  })
}

async function pickOption(key: string) {
  await postAction({ kind: 'claude-option', sessionId: props.session.id, key })
}

// 打开后台任务面板（transcript 解析的结构化卡片）。
const tasksOpen = ref(false)

function openTasks() {
  tasksOpen.value = true
}

// 历史回溯选择器。
const rewindOpen = ref(false)

// 滚动回看面板。
const scrollbackOpen = ref(false)

function onComposerOpen(hook: string) {
  if (hook === 'dir-browser') browserOpen.value = true
  else if (hook === 'rewind-picker') rewindOpen.value = true
  else if (hook === 'scrollback') scrollbackOpen.value = true
}

async function rewindTo(text: string, mode: string) {
  rewindOpen.value = false
  await postAction({ kind: 'rewind-to', sessionId: props.session.id, text, mode })
}

async function answerQuestion(prompt: string, answer: QuestionAnswer) {
  await postAction({ kind: 'question', sessionId: props.session.id, prompt, answer })
}

async function menuAction(kind: 'new-window' | 'new-tab' | 'close-tab') {
  menuOpen.value = false
  await postAction({ kind, sessionId: props.session.id })
}

function openRename() {
  menuOpen.value = false
  renameText.value = props.session.tabName || props.session.name || ''
  renameOpen.value = true
}

async function submitRename() {
  const name = renameText.value.trim()
  renameOpen.value = false
  if (name) await postAction({ kind: 'rename', sessionId: props.session.id, name })
}

// 重命名框回车提交；IME 合成中的回车是选字，不提交。
function renameEnter(e: KeyboardEvent) {
  if (e.isComposing) return
  void submitRename()
}
</script>

<template>
  <div class="view-area">
    <div class="topbar">
      <button class="icon-btn" title="返回" @click="emit('back')">
        <svg viewBox="0 0 24 24" width="20" height="20" aria-hidden="true">
          <path
            d="M15 4l-8 8 8 8"
            stroke="currentColor"
            stroke-width="2.2"
            fill="none"
            stroke-linecap="round"
            stroke-linejoin="round"
          />
        </svg>
      </button>
      <div class="topbar-title">{{ session.name || session.cwd }}</div>
      <!-- 单 tab：切换留在标题栏；多 tab：挪到 tab 条（见下） -->
      <div v-if="(view?.views.length ?? 0) > 1 && windowTabs.length <= 1" class="view-switch">
        <button
          v-for="kind in view!.views"
          :key="kind"
          class="view-seg"
          :class="{ on: kind === activeView }"
          @click="switchView(kind)"
        >
          {{ kind === 'chat' ? 'CC' : 'shell' }}
        </button>
      </div>
      <button class="icon-btn" title="更多" @click="menuOpen = !menuOpen">
        <svg viewBox="0 0 24 24" width="18" height="18" aria-hidden="true">
          <circle cx="5" cy="12" r="1.9" fill="currentColor" />
          <circle cx="12" cy="12" r="1.9" fill="currentColor" />
          <circle cx="19" cy="12" r="1.9" fill="currentColor" />
        </svg>
      </button>
    </div>

    <div v-if="windowTabs.length > 1" class="tab-strip">
      <div class="tabs-flow">
        <button
          v-for="t in windowTabs"
          :key="t.id"
          class="tab-chip"
          :class="{ on: t.id === session.id }"
          :title="t.tabName || t.name || `Tab ${t.tabIndex}`"
          @click="t.id !== session.id && emit('switch', t.id)"
        >
          <span v-if="t.attention === 'blocked'" class="tab-dot need" />
          <span class="tab-label">{{ t.tabName || t.name || `Tab ${t.tabIndex}` }}</span>
        </button>
      </div>
      <div v-if="(view?.views.length ?? 0) > 1" class="view-switch tab-strip-switch">
        <button
          v-for="kind in view!.views"
          :key="kind"
          class="view-seg"
          :class="{ on: kind === activeView }"
          @click="switchView(kind)"
        >
          {{ kind === 'chat' ? 'CC' : 'shell' }}
        </button>
      </div>
    </div>

    <div v-if="menuOpen" class="menu-sheet-mask" @click.self="menuOpen = false">
      <div class="menu-sheet">
        <button class="menu-item" @click="menuAction('new-window')">新建窗口</button>
        <button class="menu-item" @click="menuAction('new-tab')">新建 Tab</button>
        <button class="menu-item danger" @click="menuAction('close-tab')">关闭整个 Tab</button>
        <button class="menu-item" @click="openRename">重命名 Tab</button>
      </div>
    </div>

    <div v-if="renameOpen" class="menu-sheet-mask" @click.self="renameOpen = false">
      <div class="rename-box">
        <input v-model="renameText" placeholder="Tab 名称" @keydown.enter="renameEnter" />
        <button class="send-btn" @click="submitRename">保存</button>
      </div>
    </div>

    <div v-if="!view" class="sparse">连接中…</div>
    <TerminalView
      v-else-if="activeView === 'terminal' && view.terminal"
      :view="view.terminal"
      @cd="cd"
    />
    <ChatView
      v-else-if="activeView === 'chat' && view.chat"
      :view="view.chat"
      :session-id="session.id"
      :cwd="session.cwd"
      @option="pickOption"
      @answer="answerQuestion"
      @open-tasks="openTasks"
    />
    <div v-else class="sparse">该插件未提供此视图</div>

    <template v-if="view">
      <Toolbar
        :items="barItems"
        @run="onToolbar"
        @open="(hook) => hook === 'dir-browser' && (browserOpen = true)"
        @custom="onCustomCommand"
      />
    </template>
    <Composer
      ref="composerRef"
      :session-id="session.id"
      :is-claude="isClaude"
      :skills="skills"
      :composer-items="composerItems"
      @send="send"
      @action="onComposerAction"
      @open="onComposerOpen"
      :placeholder="isClaude ? '发送给 Claude…（/ 看技能）' : session.atPrompt ? '输入命令…' : '注意：前台程序不是 shell'"
    />

    <DirBrowser
      v-if="browserOpen"
      :start-path="session.cwd || '/'"
      @close="browserOpen = false"
      @cd="cd"
    />

    <ScrollbackPanel
      v-if="scrollbackOpen"
      :session-id="session.id"
      @close="scrollbackOpen = false"
    />

    <TaskPanel
      v-if="tasksOpen"
      :tasks="view?.chat?.tasks ?? []"
      @close="tasksOpen = false"
    />

    <RewindPicker
      v-if="rewindOpen"
      :messages="view?.chat?.messages ?? []"
      @close="rewindOpen = false"
      @pick="rewindTo"
    />
  </div>
</template>

<style scoped>
/* 同窗口 tab 条（多 tab 时标题栏下）：左列 tab 换行，右列切换器固定右上 */
.tab-strip {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 7px 10px;
  border-bottom: 1px solid var(--border);
  background: linear-gradient(180deg, rgba(26, 33, 45, 0.4), rgba(22, 28, 38, 0.3));
  -webkit-backdrop-filter: blur(16px) saturate(170%);
  backdrop-filter: blur(16px) saturate(170%);
}

.tabs-flow {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.tab-strip-switch {
  flex: none;
}

.tab-chip {
  flex: none;
  display: inline-flex;
  align-items: center;
  gap: 5px;
  max-width: min(160px, 48%);
  padding: 5px 12px;
  border-radius: 999px;
  background: var(--glass-soft);
  box-shadow: var(--rim);
  font-size: 12px;
  color: var(--text-dim);
}

.tab-label {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tab-chip.on {
  background: var(--accent-dim);
  color: #fff;
}

.tab-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex: none;
}

.tab-dot.need {
  background: var(--danger);
}

/* 视图切换：分段控件（segmented control） */
.view-switch {
  display: flex;
  gap: 2px;
  flex: none;
  padding: 2px;
  border-radius: 999px;
  background: var(--glass-soft);
  box-shadow: var(--rim);
}

.view-seg {
  padding: 5px 14px;
  border-radius: 999px;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text-dim);
  transition: background 0.18s ease, color 0.18s ease, box-shadow 0.18s ease;
}

.view-seg.on {
  background: linear-gradient(135deg, #3d8eea, #55aaff 55%, #7fdcff);
  color: #fff;
  box-shadow: 0 2px 12px rgba(85, 170, 255, 0.45);
}

.menu-sheet-mask {
  position: absolute;
  inset: 0;
  z-index: 15;
  background: rgba(0, 0, 0, 0.35);
}

.menu-sheet {
  position: absolute;
  top: 44px;
  right: 10px;
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(28px) saturate(180%);
  backdrop-filter: blur(28px) saturate(180%);
  box-shadow: var(--rim), var(--shadow);
  border-radius: 14px;
  padding: 6px;
  min-width: 180px;
}

.menu-item {
  display: block;
  width: 100%;
  text-align: left;
  padding: 10px 12px;
  border-radius: 8px;
  font-size: 14px;
}

.menu-item:hover {
  background: var(--bg-hover);
}

.menu-item.danger {
  color: var(--danger);
}

.rename-box {
  position: absolute;
  top: 90px;
  left: 50%;
  transform: translateX(-50%);
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(28px) saturate(180%);
  backdrop-filter: blur(28px) saturate(180%);
  box-shadow: var(--rim), var(--shadow);
  border-radius: 14px;
  padding: 12px;
  display: flex;
  gap: 8px;
  width: min(400px, calc(100% - 32px));
}

.rename-box input {
  flex: 1;
  min-width: 0;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--text);
  padding: 8px 10px;
  outline: none;
}

.send-btn {
  flex: none;
  padding: 8px 14px;
  border-radius: 8px;
  background: var(--accent-dim);
  color: #fff;
}
</style>
