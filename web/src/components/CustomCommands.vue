<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { fetchCustomCommands, saveCustomCommands } from '../api'
import type { CustomCommand } from '../types'

const emit = defineEmits<{ pick: [command: string] }>()

const open = ref(false)
const editing = ref(false)
const cmds = ref<CustomCommand[]>([])
const loading = ref(false)
const error = ref('')
const busy = ref(false)

// randomID：crypto.randomUUID 仅安全上下文（https/localhost）可用，
// 经 http://局域网 IP 访问时不存在，用 getRandomValues 兜底。
function randomID(): string {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  const b = new Uint8Array(16)
  crypto.getRandomValues(b)
  b[6] = (b[6] & 0x0f) | 0x40
  b[8] = (b[8] & 0x3f) | 0x80
  const hex = Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

// 每次打开都拉最新（多设备共享一份，不做本地缓存）。
async function toggle() {
  if (open.value) {
    open.value = false
    editing.value = false
    resetAdd()
    clearFlash()
    return
  }
  open.value = true
  editing.value = false
  await load()
}

async function load() {
  loading.value = true
  error.value = ''
  try {
    const list = await fetchCustomCommands()
    cmds.value = list.map((c) => ({ ...c, id: c.id || randomID() }))
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
  }
}

// 点一条指令：写入真实命令行（SessionView 处理）并关面板。
function pick(c: CustomCommand) {
  open.value = false
  emit('pick', c.command)
}

// 编辑态按行直接提交：已有行删除/拖动排序、新增行保存，无批量草稿。
function startEdit() {
  editing.value = true
  error.value = ''
  resetAdd()
}

function finishEdit() {
  editing.value = false
  error.value = ''
  resetAdd()
  clearFlash()
}

async function deleteRow(i: number) {
  if (busy.value) return
  const next = cmds.value.filter((_, j) => j !== i)
  busy.value = true
  error.value = ''
  try {
    await saveCustomCommands(next)
    cmds.value = next
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

// 拖拽排序：按住行首手柄上下拖动，被拖行跟手、其余行让位；
// 松手按新顺序全量保存（失败回弹），pointercancel 视为放弃。
type DragState = {
  pointerId: number
  from: number
  to: number
  startY: number
  curDy: number
  rowH: number
  mids: number[] // 各行中心 Y，拖拽起始时刻快照
  moved: boolean
}

const drag = ref<DragState | null>(null)
const editListEl = ref<HTMLElement | null>(null)

function onHandleDown(e: PointerEvent, i: number) {
  if (busy.value || drag.value) return
  const el = e.currentTarget as HTMLElement
  el.setPointerCapture(e.pointerId)
  const rects = Array.from(editListEl.value?.querySelectorAll<HTMLElement>('.custom-managed') ?? []).map(
    (r) => r.getBoundingClientRect(),
  )
  drag.value = {
    pointerId: e.pointerId,
    from: i,
    to: i,
    startY: e.clientY,
    curDy: 0,
    rowH: rects[i].height,
    mids: rects.map((r) => r.top + r.height / 2),
    moved: false,
  }
}

function onHandleMove(e: PointerEvent) {
  const d = drag.value
  if (!d || e.pointerId !== d.pointerId) return
  const dy = e.clientY - d.startY
  if (!d.moved) {
    if (Math.abs(dy) < 6) return
    d.moved = true
  }
  // 跟手位移钳在首末行中心之间。
  const lo = d.mids[0] - d.mids[d.from]
  const hi = d.mids[d.mids.length - 1] - d.mids[d.from]
  d.curDy = Math.max(lo, Math.min(hi, dy))
  // 被拖行中心越过的行数即落点序号（自身多计一行，扣除）。
  const center = d.mids[d.from] + d.curDy
  let count = 0
  for (const m of d.mids) {
    if (m < center) count++
  }
  const to = count > d.from ? count - 1 : count
  d.to = Math.max(0, Math.min(cmds.value.length - 1, to))
}

function onHandleUp(e: PointerEvent) {
  const d = drag.value
  if (!d || e.pointerId !== d.pointerId) return
  drag.value = null
  if (!d.moved || d.to === d.from) return
  void commitOrder(d.from, d.to)
}

function onHandleCancel(e: PointerEvent) {
  if (drag.value && e.pointerId === drag.value.pointerId) drag.value = null
}

async function commitOrder(from: number, to: number) {
  const prev = cmds.value
  const next = [...prev]
  const [item] = next.splice(from, 1)
  next.splice(to, 0, item)
  cmds.value = next
  busy.value = true
  error.value = ''
  try {
    await saveCustomCommands(next)
  } catch (e) {
    cmds.value = prev // 保存失败：顺序回弹
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

// 拖拽中的行位移：被拖行跟手，from..to 区间的行反向让位。
function rowShift(i: number): number {
  const d = drag.value
  if (!d || !d.moved) return 0
  if (i === d.from) return d.curDy
  if (d.to > d.from && i > d.from && i <= d.to) return -d.rowH
  if (d.to < d.from && i < d.from && i >= d.to) return d.rowH
  return 0
}

function rowTransform(i: number): string | undefined {
  const d = drag.value
  if (!d || !d.moved) return undefined
  return `translateY(${rowShift(i)}px)`
}

// 虚线新增框：点击变形为输入行；行内「保存」（或回车）提交单条，Esc 收回虚线框。
const adding = ref(false)
const addLabel = ref('')
const addCommand = ref('')
const addCmdEl = ref<HTMLInputElement | null>(null)

// 新保存行打钩动效：按钮短暂显示 ✓，之后换回删除按钮。
const flashId = ref('')
let flashTimer = 0

function startAdd() {
  adding.value = true
  addLabel.value = ''
  addCommand.value = ''
  nextTick(() => addCmdEl.value?.focus())
}

// 输入法合成中的回车是选字，不是提交。
function addLabelEnter(e: KeyboardEvent) {
  if (e.isComposing) return
  addCmdEl.value?.focus()
}

async function addCmdEnter(e: KeyboardEvent) {
  if (e.isComposing) return
  await addSave()
}

function addCancel(e: KeyboardEvent) {
  if (e.isComposing) return
  resetAdd()
}

async function addSave() {
  if (busy.value) return
  const command = addCommand.value.trim()
  const label = addLabel.value.trim()
  if (!label) {
    error.value = '请填名称'
    return
  }
  if (!command) {
    error.value = '请填指令内容'
    return
  }
  const item: CustomCommand = { id: randomID(), label, command }
  busy.value = true
  error.value = ''
  try {
    await saveCustomCommands([...cmds.value, item])
    cmds.value = [...cmds.value, item]
    adding.value = false
    addLabel.value = ''
    addCommand.value = ''
    flashId.value = item.id
    flashTimer = window.setTimeout(() => {
      flashId.value = ''
    }, 700)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    busy.value = false
  }
}

function resetAdd() {
  adding.value = false
  addLabel.value = ''
  addCommand.value = ''
}

function clearFlash() {
  if (flashTimer) {
    clearTimeout(flashTimer)
    flashTimer = 0
  }
  flashId.value = ''
}

// 点击面板/触发按钮之外任意处关闭。
function onDocClick(e: Event) {
  const t = e.target as HTMLElement | null
  if (t && t.closest('.custom-wrap')) return
  open.value = false
  editing.value = false
  resetAdd()
  clearFlash()
}

watch(
  open,
  (v) => {
    if (v) document.addEventListener('click', onDocClick)
    else document.removeEventListener('click', onDocClick)
  },
)
onBeforeUnmount(() => {
  document.removeEventListener('click', onDocClick)
  clearTimeout(flashTimer)
})
</script>

<template>
  <div class="custom-wrap">
    <button class="tool-btn custom-btn" :class="{ on: open }" title="自定义指令" @click="toggle">自定义</button>
    <div v-if="open" class="custom-pop" :class="{ narrow: !editing }" @click.stop>
      <div class="custom-head">
        <span class="custom-title">{{ editing ? '编辑自定义指令' : '自定义指令' }}</span>
        <button class="custom-act" @click="editing ? finishEdit() : startEdit()">{{ editing ? '完成' : '编辑' }}</button>
      </div>
      <div v-if="error" class="custom-error">{{ error }}</div>
      <div v-if="!editing" class="custom-list">
        <div v-if="loading" class="custom-empty">加载中…</div>
        <div v-else-if="!cmds.length" class="custom-empty">还没有自定义指令，点「编辑」添加</div>
        <button v-for="c in cmds" :key="c.id" class="custom-row" :title="c.command" @click="pick(c)">
          <span class="custom-row-label">{{ c.label || c.command }}</span>
          <span v-if="c.label" class="custom-row-cmd">{{ c.command }}</span>
        </button>
      </div>
      <div v-else ref="editListEl" class="custom-list">
        <!-- 已有指令：行首手柄拖动排序，右侧删除（按行立即提交）；新保存的行先打钩再换回删除 -->
        <div
          v-for="(c, i) in cmds"
          :key="c.id"
          class="custom-managed"
          :class="{ dragging: !!drag && drag.moved && drag.from === i }"
          :style="{ transform: rowTransform(i) }"
        >
          <button
            class="custom-drag"
            title="拖动排序"
            @pointerdown.prevent="onHandleDown($event, i)"
            @pointermove="onHandleMove"
            @pointerup="onHandleUp"
            @pointercancel="onHandleCancel"
          >
            <svg viewBox="0 0 24 24" width="13" height="13" aria-hidden="true">
              <circle cx="9" cy="6" r="1.7" fill="currentColor" />
              <circle cx="15" cy="6" r="1.7" fill="currentColor" />
              <circle cx="9" cy="12" r="1.7" fill="currentColor" />
              <circle cx="15" cy="12" r="1.7" fill="currentColor" />
              <circle cx="9" cy="18" r="1.7" fill="currentColor" />
              <circle cx="15" cy="18" r="1.7" fill="currentColor" />
            </svg>
          </button>
          <div class="custom-managed-text">
            <span class="custom-row-label">{{ c.label || c.command }}</span>
            <span v-if="c.label" class="custom-row-cmd">{{ c.command }}</span>
          </div>
          <button v-if="c.id === flashId" class="custom-save-done" title="已保存">
            <svg viewBox="0 0 24 24" width="15" height="15" aria-hidden="true">
              <path
                d="M5 12.5l5 5 9-11"
                stroke="currentColor"
                stroke-width="2.6"
                fill="none"
                stroke-linecap="round"
                stroke-linejoin="round"
              />
            </svg>
          </button>
          <button v-else class="custom-del" title="删除" :disabled="busy" @click="deleteRow(i)">删除</button>
        </div>
        <!-- 虚线新增框：点击原位变为输入行，行内保存 -->
        <button v-if="!adding" class="custom-add-box" @click="startAdd">新增</button>
        <div v-else class="custom-add-row">
          <input v-model="addLabel" placeholder="名称" @keydown.enter="addLabelEnter" @keydown.esc="addCancel" />
          <input
            ref="addCmdEl"
            v-model="addCommand"
            class="custom-add-cmd"
            placeholder="指令内容"
            @keydown.enter="addCmdEnter"
            @keydown.esc="addCancel"
          />
          <button class="custom-add-save" :disabled="busy" @click="addSave">保存</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.custom-wrap {
  position: relative;
  flex: none;
  display: flex;
}

.custom-btn.on {
  background: var(--accent-dim);
  color: #fff;
}

.custom-pop {
  /* 工具条贴着屏幕底部：面板向上展开，盖在视图区上 */
  position: absolute;
  bottom: calc(100% + 8px);
  right: 0;
  z-index: 15;
  width: min(340px, calc(100vw - 24px));
  max-height: 60vh;
  display: flex;
  flex-direction: column;
  background: var(--glass-strong);
  -webkit-backdrop-filter: blur(28px) saturate(180%);
  backdrop-filter: blur(28px) saturate(180%);
  box-shadow: var(--rim), var(--shadow);
  border-radius: 14px;
  padding: 8px;
}

/* 列表态（非编辑）：内容窄，面板收窄 */
.custom-pop.narrow {
  width: min(280px, calc(100vw - 24px));
}

.custom-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 2px 8px 8px;
  flex: none;
}

.custom-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-dim);
}

.custom-act {
  color: var(--accent);
  font-size: 12.5px;
  padding: 4px 8px;
}

.custom-error {
  color: var(--danger);
  font-size: 12px;
  padding: 4px 8px;
  white-space: pre-wrap;
}

.custom-list {
  overflow-y: auto;
  -webkit-overflow-scrolling: touch;
}

.custom-empty {
  padding: 14px 12px;
  color: var(--text-dim);
  font-size: 13px;
  text-align: center;
}

.custom-row {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 100%;
  text-align: left;
  padding: 8px 12px;
  border-radius: 8px;
}

.custom-row:hover {
  background: var(--bg-hover);
}

.custom-row-label {
  font-size: 13.5px;
}

.custom-row-cmd {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  color: var(--text-dim);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* 编辑态已有行：行首拖拽手柄 + 只读展示 + 右侧删除按钮 */
.custom-managed {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 6px 6px 6px 8px;
  border-radius: 8px;
  transition: transform 0.12s ease;
}

.custom-managed:hover {
  background: var(--bg-hover);
}

/* 被拖行：跟手、浮在最上、无过渡 */
.custom-managed.dragging {
  z-index: 2;
  background: var(--glass-strong);
  box-shadow: var(--shadow);
  transition: none;
}

/* 拖拽手柄：触摸拖动排序，touch-action 屏蔽手势滚动 */
.custom-drag {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 22px;
  height: 28px;
  color: var(--text-dim);
  cursor: grab;
  touch-action: none;
  user-select: none;
  -webkit-user-select: none;
  -webkit-touch-callout: none;
}

.custom-drag:hover,
.custom-managed.dragging .custom-drag {
  color: var(--text);
}

.custom-managed.dragging .custom-drag {
  cursor: grabbing;
}

.custom-managed-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.custom-del {
  flex: none;
  color: var(--danger);
  font-size: 12px;
  padding: 6px 10px;
  border-radius: 7px;
}

.custom-del:hover {
  background: rgba(255, 107, 107, 0.12);
}

.custom-del:disabled {
  opacity: 0.4;
}

/* 新保存行的打钩状态：短暂显示 ✓ 再换回删除按钮 */
.custom-save-done {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 28px;
  border-radius: 999px;
  background: rgba(86, 194, 113, 0.18);
  color: var(--ok);
}

.custom-save-done svg {
  animation: check-pop 0.25s ease-out;
}

@keyframes check-pop {
  from {
    transform: scale(0.5);
    opacity: 0;
  }
  to {
    transform: scale(1);
    opacity: 1;
  }
}

@media (prefers-reduced-motion: reduce) {
  .custom-save-done svg {
    animation: none;
  }
}

/* 虚线新增框：点击后由输入行替换。
   button 在 WebKit 不随 display:flex 拉满宽度，显式 width:100%；
   左右边距不设，避免与 width:100% 叠加撑出横向滚动。 */
.custom-add-box {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 100%;
  margin: 6px 0 2px;
  padding: 9px 12px;
  border: 1px dashed rgba(255, 255, 255, 0.28);
  border-radius: 9px;
  color: var(--text-dim);
  font-size: 13px;
}

.custom-add-box:hover {
  border-color: var(--accent);
  color: var(--text);
}

.custom-add-row {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 6px 0 2px;
}

.custom-add-row input {
  flex: none;
  width: 84px;
  min-width: 0;
  background: var(--bg);
  border: 1px solid var(--border);
  border-radius: 7px;
  color: var(--text);
  padding: 7px 9px;
  font-size: 13px;
  outline: none;
}

.custom-add-row input:focus {
  border-color: var(--accent-dim);
}

.custom-add-row .custom-add-cmd {
  flex: 1;
  width: auto;
  font-family: ui-monospace, Menlo, monospace;
}

.custom-add-save {
  flex: none;
  padding: 7px 12px;
  border-radius: 999px;
  background: var(--accent-dim);
  color: #fff;
  font-size: 12.5px;
  font-weight: 600;
}

.custom-add-save:disabled {
  opacity: 0.5;
}
</style>