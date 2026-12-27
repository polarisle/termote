<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Session } from '../types'

const props = defineProps<{
  sessions: Session[]
  selectedId: string | null
}>()

const emit = defineEmits<{ select: [id: string] }>()

const filter = ref<'all' | 'blocked'>('all')

function shortCwd(cwd: string): string {
  return cwd.replace(/^\/Users\/[^/]+/, '~')
}

const blockedCount = computed(() => props.sessions.filter((s) => s.attention === 'blocked').length)

const shown = computed(() => {
  let list = props.sessions
  if (filter.value === 'blocked') list = list.filter((s) => s.attention === 'blocked')
  // blocked 排前，其余保持窗口顺序。
  return [...list].sort((a, b) => rank(b) - rank(a))
  function rank(s: Session): number {
    return s.attention === 'blocked' ? 2 : s.attention === 'done' ? 1 : 0
  }
})

// 以 window 为单位分组（组内保持排序，组间按窗口号）。
const windowGroups = computed(() => {
  const byWin = new Map<number, Session[]>()
  for (const s of shown.value) {
    let g = byWin.get(s.windowId)
    if (!g) {
      g = []
      byWin.set(s.windowId, g)
    }
    g.push(s)
  }
  return [...byWin.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([windowId, items]) => ({ windowId, items }))
})

// 点卡片空白处进入：优先 iTerm 当前聚焦的 tab，其次需要确认的，最后第一个。
function onCardClick(g: { windowId: number; items: Session[] }, e: MouseEvent) {
  if ((e.target as HTMLElement).closest('.session-tag')) return
  const target = g.items.find((s) => s.selected) ?? g.items.find((s) => s.attention === 'blocked') ?? g.items[0]
  if (target) emit('select', target.id)
}
</script>

<template>
  <div class="session-list">
    <div class="list-filter">
      <button class="chip" :class="{ on: filter === 'all' }" @click="filter = 'all'">全部</button>
      <button class="chip" :class="{ on: filter === 'blocked' }" @click="filter = 'blocked'">
        需要处理
        <span v-if="blockedCount" class="chip-count">{{ blockedCount }}</span>
      </button>
    </div>
    <div v-if="!shown.length" class="sparse">
      {{ filter === 'blocked' ? '没有等待确认的会话' : '没有找到 iTerm2 会话' }}
    </div>
    <div v-for="g in windowGroups" :key="g.windowId" class="window-card" @click="onCardClick(g, $event)">
      <div class="window-tags">
        <button
          v-for="s in g.items"
          :key="s.id"
          class="session-tag"
          :class="{ active: s.id === selectedId, need: s.attention === 'blocked', done: s.attention === 'done' }"
          :title="s.attention === 'blocked' && s.ask ? s.ask : shortCwd(s.cwd) || s.tty"
          @click="emit('select', s.id)"
        >
          <span class="session-dot" :class="{ busy: s.processing, need: s.attention === 'blocked', done: s.attention === 'done' }" />
          <span class="tag-text">{{ s.name || '(unnamed)' }}</span>
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* 以 window 为单位的分组：内含标签式会话 */
.window-card {
  background: var(--glass-soft);
  box-shadow: var(--rim);
  border-radius: 14px;
  padding: 8px;
  margin-bottom: 10px;
  cursor: pointer;
}

.window-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.session-tag {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 100%;
  padding: 5px 12px;
  border-radius: 8px;
  background: rgba(255, 255, 255, 0.04);
  font-size: 12.5px;
  color: var(--text-dim);
  transition: background 0.15s ease, color 0.15s ease;
}

.session-tag:active,
.session-tag.active {
  background: var(--accent-dim);
  color: #fff;
}

.session-tag.need {
  background: rgba(255, 107, 107, 0.12);
  color: var(--danger);
}

.session-tag.done {
  color: var(--ok);
}

.tag-text {
  min-width: 0;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.list-filter {
  display: flex;
  gap: 8px;
  padding: 10px 6px 4px;
}

.chip {
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid var(--border);
  background: var(--glass-soft);
  box-shadow: var(--rim);
  color: var(--text-dim);
  font-size: 13px;
}

.chip.on {
  background: var(--accent-dim);
  color: #fff;
  border-color: var(--accent-dim);
}

.chip-count {
  display: inline-block;
  min-width: 18px;
  margin-left: 4px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--danger);
  color: #fff;
  font-size: 11px;
  line-height: 18px;
}

.session-dot.need {
  background: var(--danger);
}

.session-dot.done {
  background: var(--ok);
}

.session-ask {
  color: var(--danger);
  font-size: 12px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.tag {
  display: inline-block;
  font-size: 10px;
  padding: 1px 6px;
  border-radius: 4px;
  vertical-align: 1px;
  margin-left: 6px;
}

.tag.need {
  background: rgba(255, 107, 107, 0.15);
  color: var(--danger);
}

.tag.done {
  background: rgba(86, 194, 113, 0.15);
  color: var(--ok);
}
</style>
