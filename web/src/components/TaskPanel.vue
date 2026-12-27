<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { fetchTaskOutput } from '../api'
import type { BackgroundTask } from '../types'

const props = defineProps<{ tasks: BackgroundTask[] }>()
const emit = defineEmits<{ close: [] }>()

const expanded = ref(new Set<string>())
const outputs = ref<Record<string, string>>({})
let pollTimer: number | undefined

function toggle(id: string) {
  const s = new Set(expanded.value)
  if (s.has(id)) s.delete(id)
  else s.add(id)
  expanded.value = s
}

function statusIcon(t: BackgroundTask): string {
  if (t.status === 'error') return '✗'
  if (t.status === 'running') return '◌'
  return '✓'
}

// 展开的卡片拉取输出文件；运行中的每 2s 轮询（Claude Code 在持续写盘）。
async function refreshOutputs() {
  for (const t of props.tasks) {
    if (!expanded.value.has(t.id) || !t.outputPath) continue
    const text = await fetchTaskOutput(t.outputPath).catch(() => '')
    if (text) outputs.value = { ...outputs.value, [t.id]: text }
  }
}

watch(
  () => [expanded.value, props.tasks] as const,
  () => {
    if (pollTimer !== undefined) {
      clearInterval(pollTimer)
      pollTimer = undefined
    }
    const running = props.tasks.some((t) => t.outputPath && t.status === 'running')
    void refreshOutputs()
    if (running) pollTimer = window.setInterval(refreshOutputs, 2000)
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  if (pollTimer !== undefined) clearInterval(pollTimer)
})
</script>

<template>
  <div class="modal-mask" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-head">
        <div class="modal-path">后台任务</div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </div>
      <div class="modal-body">
        <div v-if="!tasks.length" class="sparse">没有后台任务</div>
        <div v-for="t in [...tasks].reverse()" :key="t.id" class="task-card" :class="t.status" @click="toggle(t.id)">
          <div class="task-head">
            <span class="task-icon">{{ statusIcon(t) }}</span>
            <span class="task-kind">{{ t.kind === 'shell' ? 'shell' : 'agent' }}</span>
            <span class="task-name">{{ t.name }}</span>
          </div>
          <div v-if="t.outputPath && expanded.has(t.id)" class="task-result">{{ outputs[t.id] || '读取中…' }}</div>
          <div v-else-if="t.result && expanded.has(t.id)" class="task-result">{{ t.result }}</div>
          <div v-else-if="t.result || t.outputPath" class="task-result-preview">
            {{ (t.result || outputs[t.id] || '').split('\n').find(l => l.trim())?.slice(0, 100) }}
          </div>
          <div v-if="t.status === 'running' && !expanded.has(t.id)" class="task-running">运行中…</div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.task-card {
  border: 1px solid var(--border);
  box-shadow: var(--rim);
  background: var(--glass-soft);
  border-radius: 12px;
  padding: 10px 12px;
  margin-bottom: 8px;
}

.task-card.running {
  border-color: #8a6d2f;
}

.task-card.error {
  border-color: rgba(255, 107, 107, 0.4);
}

.task-head {
  display: flex;
  align-items: baseline;
  gap: 8px;
}

.task-icon {
  flex: none;
  font-size: 13px;
}

.task-card.running .task-icon {
  color: #e8b34b;
  animation: pulse 1.6s ease-in-out infinite;
}

.task-card.completed .task-icon {
  color: var(--ok);
}

.task-card.error .task-icon {
  color: var(--danger);
}

.task-kind {
  flex: none;
  font-size: 11px;
  color: var(--accent);
  border: 1px solid var(--accent-dim);
  border-radius: 4px;
  padding: 0 5px;
}

.task-name {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12.5px;
  word-break: break-all;
}

.task-result,
.task-result-preview {
  margin-top: 6px;
  background: var(--term-bg);
  border-radius: 6px;
  padding: 8px 10px;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 11.5px;
  white-space: pre-wrap;
  word-break: break-all;
}

.task-result {
  max-height: 220px;
  overflow-y: auto;
}

.task-result-preview {
  color: var(--text-dim);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.task-running {
  margin-top: 6px;
  color: #e8b34b;
  font-size: 12px;
}

@keyframes pulse {
  50% {
    opacity: 0.35;
  }
}
</style>
