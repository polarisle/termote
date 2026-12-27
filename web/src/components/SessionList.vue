<script setup lang="ts">
import type { Session } from '../types'

defineProps<{
  sessions: Session[]
  selectedId: string | null
}>()

const emit = defineEmits<{ select: [id: string] }>()

function shortCwd(cwd: string): string {
  return cwd.replace(/^\/Users\/[^/]+/, '~')
}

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
    <div v-if="!sessions.length" class="sparse">没有找到 iTerm2 会话</div>
    <template v-for="g in groups(sessions)" :key="g.windowId">
      <div class="window-head">Window {{ g.windowId }}</div>
      <button
        v-for="s in g.items"
        :key="s.id"
        class="session-row"
        :class="{ active: s.id === selectedId }"
        @click="emit('select', s.id)"
      >
        <span class="session-dot" :class="{ busy: s.processing }" />
        <span class="session-main">
          <div class="session-name">{{ s.name || '(unnamed)' }}</div>
          <div class="session-cwd">{{ shortCwd(s.cwd) || s.tty }}</div>
        </span>
        <span class="session-pos">{{ s.tabIndex }}·{{ s.paneIndex }}</span>
      </button>
    </template>
  </div>
</template>
