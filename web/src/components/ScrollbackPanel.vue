<script setup lang="ts">
import { nextTick, onMounted, ref } from 'vue'
import { fetchBuffer } from '../api'
import type { ScrollbackData } from '../types'

const props = defineProps<{ sessionId: string }>()
const emit = defineEmits<{ close: [] }>()

const data = ref<ScrollbackData | null>(null)
const error = ref('')
const loading = ref(false)
const count = 1000 // 每次追加的行数

const body = ref<HTMLElement | null>(null)
const loaded = ref(count)

async function load(lines: number) {
  loading.value = true
  error.value = ''
  const atBottom = (() => {
    const n = body.value
    return n ? n.scrollHeight - n.scrollTop - n.clientHeight < 80 : true
  })()
  try {
    data.value = await fetchBuffer(props.sessionId, lines)
  } catch (e) {
    error.value = e instanceof Error ? e.message : String(e)
  } finally {
    loading.value = false
    await nextTick()
    const n = body.value
    if (n && atBottom) n.scrollTop = n.scrollHeight
  }
}

onMounted(() => load(loaded.value))

// 追加更早的滚动缓冲。
function more() {
  loaded.value += count
  load(loaded.value)
}
</script>

<template>
  <div class="modal-mask" @click.self="emit('close')">
    <div class="modal scrollback">
      <div class="modal-head">
        <div class="modal-path">滚动回看</div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </div>
      <div class="modal-body scrollback-body" ref="body">
        <div v-if="error" class="sparse">{{ error }}</div>
        <div v-else-if="!data" class="sparse">读取中…</div>
        <template v-else>
          <div v-if="data.numAbove > 0" class="scrollback-more">
            <button class="chip" :disabled="loading" @click="more">
              {{ loading ? '读取中…' : `之上还有 ${data.numAbove} 行，再加载 ${count} 行` }}
            </button>
          </div>
          <div class="scrollback-lines">
            <div v-for="(line, i) in data.lines" :key="i" class="line"
              ><span
                v-for="(sp, j) in line.spans"
                :key="j"
                :class="[
                  sp.bold && 'term-b',
                  sp.faint && 'term-f',
                  sp.italic && 'term-i',
                  sp.underline && 'term-u',
                  sp.strike && 'term-s',
                ]"
                :style="{ color: sp.fg, background: sp.bg }"
                >{{ sp.text }}</span
              ></div
            >
          </div>
        </template>
      </div>
    </div>
  </div>
</template>
