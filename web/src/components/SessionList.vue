<script setup lang="ts">
import { computed, ref } from 'vue'
import { postAction } from '../api'
import type { Session } from '../types'

const props = defineProps<{
  sessions: Session[]
  selectedId: string | null
  connected?: boolean
  running?: boolean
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

function groups(sessions: Session[]): { windowId: number; items: Session[] }[] {
  const out: { windowId: number; items: Session[] }[] = []
  for (const s of sessions) {
    let g = out.find((x) => x.windowId === s.windowId)
    if (!g) {
      g = { windowId: s.windowId, items: [] }
      out.push(g)
    }
    g.items.push(s)
  }
  return out
}
</script>

<template>
  <div class="session-list">
    <div class="list-header">
      <div class="list-filter">
        <button class="chip" :class="{ on: filter === 'all' }" @click="filter = 'all'">全部</button>
        <button class="chip" :class="{ on: filter === 'blocked' }" @click="filter = 'blocked'">
          需要处理
          <span v-if="blockedCount" class="chip-count">{{ blockedCount }}</span>
        </button>
      </div>
      <span class="conn-dot" :class="{ on: connected && running }" />
      <button class="icon-btn" title="新窗口" @click="postAction({ kind: 'new-window' })">＋</button>
    </div>
    <div v-if="!shown.length" class="sparse">
      {{ filter === 'blocked' ? '没有等待确认的会话' : '没有找到 iTerm2 会话' }}
    </div>
    <template v-for="g in groups(shown)" :key="g.windowId">
      <div class="window-head">Window {{ g.windowId }}</div>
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
    </template>
  </div>
</template>

<style scoped>
.list-header {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: calc(10px + env(safe-area-inset-top)) 6px 4px;
  position: sticky;
  top: 0;
  background: var(--bg);
  z-index: 4;
}

.list-filter {
  display: flex;
  gap: 8px;
  flex: 1;
}

.chip {
  padding: 6px 14px;
  border-radius: 999px;
  border: 1px solid var(--border);
  color: var(--text-dim);
  font-size: 13px;
}

.chip.on {
  background: var(--bg-raised);
  color: var(--text);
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
