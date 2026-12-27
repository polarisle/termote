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
    <div v-for="g in windowGroups" :key="g.windowId" class="window-card">
      <button
        v-for="s in g.items"
        :key="s.id"
        class="session-row"
        :class="{ active: s.id === selectedId }"
        @click="emit('select', s.id)"
      >
        <span class="session-dot" :class="{ busy: s.processing, need: s.attention === 'blocked', done: s.attention === 'done' }" />
        <span class="session-main">
          <div class="session-name">
            {{ s.name || '(unnamed)' }}
            <span v-if="s.attention === 'done'" class="tag done">完成</span>
            <span v-else-if="s.attention === 'blocked'" class="tag need">需要你</span>
          </div>
          <div v-if="s.attention === 'blocked' && s.ask" class="session-ask">{{ s.ask }}</div>
          <div class="session-cwd">{{ shortCwd(s.cwd) || s.tty }}</div>
        </span>
        <span class="session-pos">{{ s.tabIndex }}·{{ s.paneIndex }}</span>
      </button>
    </div>
  </div>
</template>

<style scoped>
/* 以 window 为单位的分组卡片 */
.window-card {
  background: var(--glass-soft);
  box-shadow: var(--rim);
  border-radius: 14px;
  padding: 4px;
  margin-bottom: 10px;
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
