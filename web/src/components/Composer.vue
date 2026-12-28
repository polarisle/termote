<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { lineOp, postAction, uploadFile } from '../api'
import type { InputSkill, ToolbarItem, Upload } from '../types'

const props = defineProps<{
  placeholder?: string
  skills?: InputSkill[]
  isClaude?: boolean
  sessionId: string
  composerItems?: ToolbarItem[]
}>()

const emit = defineEmits<{
  send: [text: string, files: Upload[]]
  action: [item: ToolbarItem]
  open: [hook: string]
}>()

const text = ref('')
const files = ref<Upload[]>([])
const showSuggest = ref(false)
const suggestIndex = ref(0)

const slash = computed(() => props.isClaude && text.value.startsWith('/') && !text.value.includes(' '))

const matches = computed(() => {
  if (!slash.value || !props.skills?.length) return []
  const q = text.value.slice(1).toLowerCase()
  return props.skills.filter((s) => s.command.toLowerCase().includes(q)).slice(0, 8)
})

watch(slash, (v) => {
  showSuggest.value = v
  suggestIndex.value = 0
})

function pick(s: InputSkill) {
  text.value = '/' + s.command + ' '
  showSuggest.value = false
}

function submit() {
  const t = text.value.trim()
  if (!t && !files.value.length) return
  emit('send', t, files.value)
  text.value = ''
  files.value = []
}

function onKeydown(e: KeyboardEvent) {
  // IME 合成中的回车/Tab/方向键是选字操作，不当功能键
  //（否则选字回车会触发 submit，半截内容被发走）。
  if (e.isComposing) return
  if (showSuggest.value && matches.value.length) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      suggestIndex.value = (suggestIndex.value + 1) % matches.value.length
      return
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault()
      suggestIndex.value = (suggestIndex.value - 1 + matches.value.length) % matches.value.length
      return
    }
    if (e.key === 'Tab' || (e.key === 'Enter' && matches.value.length === 1)) {
      e.preventDefault()
      pick(matches.value[suggestIndex.value])
      return
    }
    if (e.key === 'Escape') {
      showSuggest.value = false
      return
    }
  }
  // Tab/↑/↓ 代理给真实输入框（shell 补全与历史；CC 输入历史）。
  // 多行编辑时 ↑/↓ 仍归光标移动，只在首行行首/末行行尾才走历史。
  if (e.key === 'Tab') {
    e.preventDefault()
    void remoteLineOp('tab')
    return
  }
  const ta = e.target as HTMLTextAreaElement
  if (e.key === 'ArrowUp' && ta.selectionStart === 0) {
    e.preventDefault()
    void remoteLineOp('up')
    return
  }
  if (e.key === 'ArrowDown' && ta.selectionStart === text.value.length) {
    e.preventDefault()
    void remoteLineOp('down')
    return
  }
  if (e.key === 'Enter') {
    if (e.shiftKey) return // Shift+Enter 换行（多行编辑）
    e.preventDefault()
    submit()
  }
}

// 远端行编辑：同步当前输入 → 执行按键 → 用真实命令行回填输入框。
const remoteHint = ref<string[]>([])
const lineBusy = ref(false)

async function remoteLineOp(op: 'tab' | 'up' | 'down') {
  if (lineBusy.value) return
  lineBusy.value = true
  try {
    const r = await lineOp(props.sessionId, text.value, op)
    if (r.line) text.value = r.line
    // 提示条只对 Tab 补全有意义（候选菜单）；↑/↓ 的 History 分隔条是噪音。
    remoteHint.value = op === 'tab' ? (r.tail ?? []) : []
    if (remoteHint.value.length) {
      setTimeout(() => (remoteHint.value = []), 4000)
    }
  } finally {
    lineBusy.value = false
  }
}

// 工具条的 ↑/↓ 按钮也走行编辑代理（带读回），SessionView 调用。
// fillText 是自定义指令回填：真实命令行已同步写入，这里只填输入框供继续编辑。
function fillText(t: string) {
  text.value = t
  showSuggest.value = false
  nextTick(() => inputEl.value?.focus())
}

defineExpose({ remoteLineOp, fillText })

// 多行自适应：随内容长高，至多 10 行，超出内部滚动。
const MAX_LINES = 10
const inputEl = ref<HTMLTextAreaElement | null>(null)

function autoResize() {
  const el = inputEl.value
  if (!el) return
  el.style.height = 'auto'
  const styles = getComputedStyle(el)
  const lineHeight = parseFloat(styles.lineHeight) || 21
  const padding = parseFloat(styles.paddingTop) + parseFloat(styles.paddingBottom) || 18
  const maxH = MAX_LINES * lineHeight + padding
  el.style.height = Math.min(el.scrollHeight, maxH) + 'px'
  el.style.overflowY = el.scrollHeight > maxH ? 'auto' : 'hidden'
}

watch(text, () => nextTick(autoResize))
onMounted(autoResize)

function clearInput() {
  // 联动清空真实输入框（^U 对空输入是无害的空操作）。
  void postAction({ kind: 'key', sessionId: props.sessionId, key: 'ctrl-u' })
  text.value = ''
  showSuggest.value = false
  nextTick(() => inputEl.value?.focus())
}

const uploading = ref(false)
const uploadError = ref('')

async function onPickFile(ev: Event) {
  const input = ev.target as HTMLInputElement
  const list = Array.from(input.files ?? [])
  input.value = ''
  uploading.value = true
  uploadError.value = ''
  for (const f of list) {
    try {
      files.value.push(await uploadFile(props.sessionId, f))
    } catch (e) {
      uploadError.value = e instanceof Error ? e.message : String(e)
    }
  }
  uploading.value = false
}

// composer 行内插件按钮（带子菜单 popover）。
const menuFor = ref<string | null>(null)

function tapComposerItem(item: ToolbarItem) {
  if (item.menu?.length) {
    menuFor.value = menuFor.value === item.id ? null : item.id
    return
  }
  menuFor.value = null
  if (item.opens) emit('open', item.opens)
  else if (item.action) emit('action', item)
}

function tapMenuItem(item: ToolbarItem) {
  if (item.opens) emit('open', item.opens)
  else if (item.action) emit('action', item)
  // 切换类项（KeepOpen）不关闭菜单，可即时看到状态更新。
  if (!item.keepOpen) menuFor.value = null
}

// 点击面板/触发按钮之外任意处关闭 popover。
function onDocClick(e: Event) {
  const t = e.target as HTMLElement | null
  if (t && t.closest('.composer-item-wrap')) return
  menuFor.value = null
}

watch(
  menuFor,
  (v) => {
    if (v) document.addEventListener('click', onDocClick)
    else document.removeEventListener('click', onDocClick)
  },
)

onBeforeUnmount(() => document.removeEventListener('click', onDocClick))
</script>

<template>
  <div class="composer-wrap">
    <div v-if="showSuggest && matches.length" class="suggest">
      <button
        v-for="(m, i) in matches"
        :key="m.command"
        class="suggest-row"
        :class="{ on: i === suggestIndex }"
        @mousedown.prevent="pick(m)"
      >
        <span class="suggest-cmd">/{{ m.command }}</span>
        <span class="suggest-desc">{{ m.description }}</span>
      </button>
    </div>
    <div v-if="remoteHint.length" class="remote-hint">
      <div v-for="(l, i) in remoteHint" :key="i" class="remote-hint-line">{{ l }}</div>
    </div>
    <div v-if="files.length || uploading || uploadError" class="attach-row">
      <span v-for="(f, i) in files" :key="f.uploadId" class="attach-chip">
        {{ f.name }}
        <button class="attach-x" @click="files.splice(i, 1)">✕</button>
      </span>
      <span v-if="uploading" class="attach-chip">上传中…</span>
      <span v-if="uploadError" class="attach-chip err">{{ uploadError }}</span>
    </div>
    <div class="composer">
      <label class="attach-btn" title="附件">
        附件
        <input type="file" multiple hidden @change="onPickFile" />
      </label>
      <div class="input-wrap">
        <textarea
          ref="inputEl"
          v-model="text"
          rows="1"
          :class="{ 'has-clear': !!text }"
          :placeholder="placeholder ?? '输入命令…'"
          autocapitalize="off"
          autocomplete="off"
          autocorrect="off"
          spellcheck="false"
          enterkeyhint="send"
          @keydown="onKeydown"
          @focus="slash && (showSuggest = true)"
        ></textarea>
        <button v-if="text" class="clear-btn" title="清空输入" @click="clearInput">
          <svg viewBox="0 0 24 24" width="14" height="14" aria-hidden="true">
            <path d="M6 6l12 12M18 6L6 18" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" />
          </svg>
        </button>
      </div>
      <template v-if="composerItems?.length">
        <div v-for="item in composerItems" :key="item.id" class="composer-item-wrap">
          <button class="composer-item" :class="{ on: menuFor === item.id }" @click="tapComposerItem(item)">
            {{ item.label }}
          </button>
          <div v-if="item.menu?.length && menuFor === item.id" class="composer-menu" @click.stop>
            <button v-for="mi in item.menu" :key="mi.id" class="composer-menu-item" @click="tapMenuItem(mi)">
              <span class="composer-menu-label">{{ mi.label }}</span>
              <span v-if="mi.detail" class="composer-menu-detail">{{ mi.detail }}</span>
            </button>
          </div>
        </div>
      </template>
      <button class="send-btn" :disabled="!text.trim() && !files.length" @click="submit()">发送</button>
    </div>
  </div>
</template>

<style scoped>
.composer-wrap {
  /* backdrop-filter 使 composer 自成 stacking context；z 压过工具条（z6），
     令 CC/shell 菜单（向上展开）不被工具条盖住；仍低于会话菜单（z15）与弹窗（z20）。 */
  position: relative;
  z-index: 7;
  border-top: 1px solid var(--border);
  background: linear-gradient(0deg, rgba(24, 31, 42, 0.55), rgba(28, 36, 50, 0.4));
  -webkit-backdrop-filter: blur(20px) saturate(170%);
  backdrop-filter: blur(20px) saturate(170%);
}

.suggest {
  max-height: 200px;
  overflow-y: auto;
  border-bottom: 1px solid var(--border);
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(24px) saturate(180%);
  backdrop-filter: blur(24px) saturate(180%);
}

.suggest-row {
  display: flex;
  flex-direction: column;
  width: 100%;
  text-align: left;
  padding: 8px 14px;
}

.suggest-row.on,
.suggest-row:hover {
  background: var(--bg-hover);
}

.suggest-cmd {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 13px;
  color: var(--accent);
}

.suggest-desc {
  font-size: 11.5px;
  color: var(--text-dim);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.remote-hint {
  max-height: 110px;
  overflow-y: auto;
  border-bottom: 1px solid var(--border);
  background: var(--term-bg);
  padding: 6px 12px;
}

.remote-hint-line {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  color: var(--text-dim);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.attach-row {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding: 6px 10px 0;
}

.attach-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  background: var(--bg-raised);
  border: 1px solid var(--border);
  border-radius: 999px;
  padding: 3px 10px;
  font-size: 12px;
}

.attach-chip.err {
  color: var(--danger);
}

.attach-x {
  color: var(--text-dim);
  font-size: 11px;
  padding: 0 2px;
}

.composer {
  display: flex;
  gap: 8px;
  padding: 8px 10px calc(10px + env(safe-area-inset-bottom));
  align-items: center;
}

.attach-btn {
  flex: none;
  padding: 6px 8px;
  cursor: pointer;
  color: var(--text-dim);
  font-size: 13px;
  border: 1px solid var(--border);
  border-radius: 8px;
}

.input-wrap {
  position: relative;
  flex: 1;
  min-width: 0;
  display: flex;
}

.clear-btn {
  position: absolute;
  right: 8px;
  top: 9px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 22px;
  border-radius: 50%;
  background: rgba(255, 255, 255, 0.1);
  color: var(--text-dim);
}

.clear-btn:active {
  background: rgba(255, 255, 255, 0.2);
  color: var(--text);
}

.composer textarea {
  flex: 1;
  min-width: 0;
  background: rgba(10, 13, 18, 0.55);
  border: 1px solid var(--border);
  border-radius: 12px;
  color: var(--text);
  padding: 9px 12px;
  font-size: 15px;
  font-family: inherit;
  line-height: 1.4;
  outline: none;
  resize: none;
  box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.25);
}

.composer textarea:focus {
  border-color: var(--accent-dim);
}

.composer textarea.has-clear {
  padding-right: 36px;
}

.composer-item-wrap {
  position: relative;
  flex: none;
}

.composer-item {
  padding: 9px 12px;
  border-radius: 999px;
  background: var(--glass-soft);
  box-shadow: var(--rim);
  font-size: 13px;
  white-space: nowrap;
}

.composer-item.on {
  border-color: var(--accent-dim);
}

.composer-menu {
  position: absolute;
  bottom: calc(100% + 6px);
  right: 0;
  z-index: 14;
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(28px) saturate(180%);
  backdrop-filter: blur(28px) saturate(180%);
  box-shadow: var(--rim), var(--shadow);
  border-radius: 14px;
  padding: 5px;
  min-width: 210px;
}

.composer-menu-item {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 1px;
  width: 100%;
  text-align: left;
  padding: 9px 12px;
  border-radius: 7px;
}

.composer-menu-item:hover {
  background: var(--bg-hover);
}

.composer-menu-label {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 13.5px;
  color: var(--accent);
}

.composer-menu-detail {
  font-size: 11.5px;
  color: var(--text-dim);
}

.send-btn {
  flex: none;
  padding: 9px 18px;
  border-radius: 999px;
  background: linear-gradient(135deg, #3d8eea, #55aaff 55%, #7fdcff);
  box-shadow: 0 4px 14px rgba(85, 170, 255, 0.35), var(--rim);
  color: #fff;
  font-size: 14px;
  font-weight: 600;
}

.send-btn:disabled {
  opacity: 0.4;
}
</style>
