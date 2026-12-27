<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { uploadFile } from '../api'
import type { InputSkill, Upload } from '../types'

const props = defineProps<{
  placeholder?: string
  skills?: InputSkill[]
  isClaude?: boolean
  sessionId: string
}>()

const emit = defineEmits<{ send: [text: string, files: Upload[], now: boolean] }>()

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

function submit(now = false) {
  const t = text.value.trim()
  if (!t && !files.value.length) return
  emit('send', t, files.value, now)
  text.value = ''
  files.value = []
}

function onKeydown(e: KeyboardEvent) {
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
  if (e.key === 'Enter') {
    e.preventDefault()
    submit()
  }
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
      <input
        v-model="text"
        :placeholder="placeholder ?? '输入命令…'"
        autocapitalize="off"
        autocomplete="off"
        autocorrect="off"
        spellcheck="false"
        enterkeyhint="send"
        @keydown="onKeydown"
        @focus="slash && (showSuggest = true)"
      />
      <button
        v-if="isClaude"
        class="send-now"
        title="立即发送（打断当前回合）"
        :disabled="!text.trim() && !files.length"
        @click="submit(true)"
      >
        立即
      </button>
      <button class="send-btn" :disabled="!text.trim() && !files.length" @click="submit()">发送</button>
    </div>
  </div>
</template>

<style scoped>
.composer-wrap {
  border-top: 1px solid var(--border);
  background: var(--bg);
}

.suggest {
  max-height: 200px;
  overflow-y: auto;
  border-bottom: 1px solid var(--border);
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

.composer input {
  flex: 1;
  min-width: 0;
  background: var(--bg-raised);
  border: 1px solid var(--border);
  border-radius: 8px;
  color: var(--text);
  padding: 9px 12px;
  font-size: 15px;
  outline: none;
}

.composer input:focus {
  border-color: var(--accent-dim);
}

.send-now {
  flex: none;
  padding: 9px 12px;
  border-radius: 8px;
  background: #4a3b1e;
  border: 1px solid #8a6d2f;
  color: #e8b34b;
  font-size: 14px;
}

.send-now:disabled {
  opacity: 0.4;
}

.send-btn {
  flex: none;
  padding: 9px 18px;
  border-radius: 8px;
  background: var(--accent-dim);
  color: #fff;
  font-size: 14px;
}

.send-btn:disabled {
  opacity: 0.4;
}
</style>
