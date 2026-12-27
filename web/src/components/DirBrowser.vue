<script setup lang="ts">
import { ref, watch } from 'vue'
import { fetchFolder } from '../api'
import type { Folder } from '../types'

const props = defineProps<{ startPath: string }>()
const emit = defineEmits<{ close: []; cd: [path: string] }>()

const folder = ref<Folder | null>(null)
const error = ref('')
const path = ref(props.startPath)

async function load(p: string) {
  error.value = ''
  folder.value = null
  try {
    folder.value = await fetchFolder(p)
    path.value = folder.value.path
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  }
}

watch(
  () => props.startPath,
  (p) => {
    if (p) load(p)
  },
  { immediate: true },
)

// 连续跳转：点目录 = cd 并让浏览面板跟过去，继续选；
// ✕ 关闭面板结束。
function pick(name: string) {
  const target = folder.value?.path ?? path.value
  const next = target + '/' + name
  emit('cd', next)
  load(next)
}

function goUp() {
  const parent = folder.value?.parent
  if (!parent) return
  emit('cd', parent)
  load(parent)
}
</script>

<template>
  <div class="modal-mask" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-head">
        <button v-if="folder?.parent" class="icon-btn" @click="load(folder.parent)">‹</button>
        <div class="modal-path">{{ path.replace(/^\/Users\/[^/]+/, '~') }}</div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </div>
      <div class="modal-body">
        <div v-if="error" class="sparse">{{ error }}</div>
        <div v-else-if="!folder" class="sparse">读取中…</div>
        <template v-else>
          <button v-if="folder.parent" class="folder-row up" @click="goUp">
            <span class="name">..</span>
            <span class="chev">‹</span>
          </button>
          <button
            v-for="e in folder.entries"
            :key="e.name"
            class="folder-row"
            :class="{ file: e.kind === 'file' }"
            @click="e.kind === 'dir' && pick(e.name)"
          >
            <span class="name">{{ e.name }}</span>
            <span class="chev">›</span>
          </button>
          <div v-if="!folder.entries.length" class="sparse">空目录</div>
        </template>
      </div>
    </div>
  </div>
</template>
