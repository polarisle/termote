<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import type { TerminalView as TerminalViewData, TermSpan } from '../types'

const props = defineProps<{ view: TerminalViewData }>()
const emit = defineEmits<{ cd: [path: string] }>()

const el = ref<HTMLElement | null>(null)
let initialized = false

// 首次内容到达时跳到屏幕底部（最新输出）；之后仅当用户在底部附近才跟随。
watch(
  () => [props.view.text, props.view.lines?.length] as const,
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
  fg?: string
  bg?: string
  cls?: string
}

// 一段（可能带样式的）文本拆成可点击/不可点击的片段。
function segize(text: string, map: Map<string, string>, st?: TermSpan): Seg[] {
  const cls = [
    st?.bold && 'term-b',
    st?.faint && 'term-f',
    st?.italic && 'term-i',
    st?.underline && 'term-u',
    st?.strike && 'term-s',
  ]
    .filter(Boolean)
    .join(' ')
  return text
    .split(/(\s+)/)
    .filter((p) => p !== '')
    .map((p) => {
      if (!p.trim()) return { text: p, cls }
      const key = p.endsWith('/') && p.length > 1 ? p.slice(0, -1) : p
      const link = map.get(key)
      return { text: p, link, fg: st?.fg, bg: st?.bg, cls }
    })
}

const lines = computed<Seg[][]>(() => {
  const map = new Map<string, string>()
  for (const l of props.view.links ?? []) map.set(l.text, l.path)
  if (props.view.lines?.length) {
    return props.view.lines.map((l) =>
      l.spans.flatMap((sp) => (sp.text === '' ? [] : segize(sp.text, map, sp))),
    )
  }
  return props.view.text.split('\n').map((line) => segize(line, map))
})
</script>

<template>
  <div class="terminal" ref="el">
    <div v-for="(line, i) in lines" :key="i" class="line"
      ><template v-for="(seg, j) in line" :key="j"
        ><button
          v-if="seg.link"
          class="dir-link"
          :class="seg.cls"
          :style="{ color: seg.fg, background: seg.bg }"
          @click="emit('cd', seg.link!)"
          >{{ seg.text }}</button
        ><span
          v-else
          :class="seg.cls"
          :style="{ color: seg.fg, background: seg.bg }"
          >{{ seg.text }}</span
        ></template
      ></div
    >
    <div v-if="view.truncated" class="truncated-note">（仅显示末尾内容）</div>
  </div>
</template>
