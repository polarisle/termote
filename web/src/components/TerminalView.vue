<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { TerminalView as TerminalViewData } from '../types'

const props = defineProps<{ view: TerminalViewData }>()
const emit = defineEmits<{ cd: [path: string] }>()

const el = ref<HTMLElement | null>(null)
let initialized = false

// 首次内容到达时跳到屏幕底部（最新输出）；之后仅当用户在底部附近才跟随。
watch(
  () => props.view.text,
  async () => {
    await nextTick()
    const node = el.value
    if (!node) return
    if (!initialized) {
      if (props.view.text) {
        initialized = true
        node.scrollTop = node.scrollHeight
      }
      return
    }
    if (node.scrollHeight - node.scrollTop - node.clientHeight < 240) {
      node.scrollTop = node.scrollHeight
    }
  },
)

// 服务端给出 links（text → 绝对路径）；这里按整词匹配渲染成可点击目录。
interface Seg {
  text: string
  link?: string
}

const lines = computed<Seg[][]>(() => {
  const map = new Map<string, string>()
  for (const l of props.view.links ?? []) map.set(l.text, l.path)
  return props.view.text.split('\n').map((line) => {
    const parts = line.split(/(\s+)/)
    return parts.map((p) => {
      if (!p.trim()) return { text: p }
      const key = p.endsWith('/') && p.length > 1 ? p.slice(0, -1) : p
      const link = map.get(key)
      return link ? { text: p, link } : { text: p }
    })
  })
})
</script>

<template>
  <div class="terminal" ref="el">
    <div v-for="(line, i) in lines" :key="i" class="line"
      ><template v-for="(seg, j) in line" :key="j"
        ><button v-if="seg.link" class="dir-link" @click="emit('cd', seg.link!)">{{ seg.text }}</button
        ><template v-else>{{ seg.text }}</template></template
      ></div
    >
    <div v-if="view.truncated" class="truncated-note">（仅显示末尾内容）</div>
  </div>
</template>
