<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { postAction } from '../api'
import type { LiveViewData, Session } from '../types'
import Toolbar from './Toolbar.vue'
import Composer from './Composer.vue'
import TerminalView from './TerminalView.vue'
import ChatView from './ChatView.vue'
import DirBrowser from './DirBrowser.vue'

const props = defineProps<{
  session: Session
  view: LiveViewData | null
  connected: boolean
}>()

const emit = defineEmits<{ back: [] }>()

const browserOpen = ref(false)
const viewKind = ref<string>('')
const isClaude = computed(() => props.view?.plugin === 'claude-code')

// 每个会话记住上次选的呈现（chat/term 切换）。
watch(
  () => [props.session.id, props.view?.views] as const,
  ([, views]) => {
    if (!views?.length) return
    const saved = localStorage.getItem(`termote:view:${props.session.id}`)
    if (saved && views.includes(saved)) {
      viewKind.value = saved
    } else {
      viewKind.value = props.view?.view ?? views[0]
    }
  },
)

const activeView = computed(() => {
  if (viewKind.value && props.view?.views.includes(viewKind.value)) return viewKind.value
  return props.view?.view ?? 'terminal'
})

function switchView(kind: string) {
  viewKind.value = kind
  localStorage.setItem(`termote:view:${props.session.id}`, kind)
}

async function cd(path: string) {
  await postAction({ kind: 'cd', sessionId: props.session.id, path })
}

async function onToolbar(item: { action?: import('../types').Action }) {
  if (item.action) await postAction({ ...item.action, sessionId: props.session.id })
}

async function send(text: string) {
  await postAction({ kind: 'send', sessionId: props.session.id, text, enter: true })
}

async function pickOption(key: string) {
  await postAction({ kind: 'claude-option', sessionId: props.session.id, key })
}
</script>

<template>
  <div class="view-area">
    <div class="topbar">
      <button class="icon-btn" @click="emit('back')">‹</button>
      <div class="topbar-title">{{ session.name || session.cwd }}</div>
      <template v-if="(view?.views.length ?? 0) > 1">
        <button
          v-for="kind in view!.views"
          :key="kind"
          class="icon-btn"
          :style="kind === activeView ? 'color: var(--accent)' : ''"
          @click="switchView(kind)"
        >
          {{ kind === 'chat' ? '聊天' : '终端' }}
        </button>
      </template>
      <span class="conn-dot" :class="{ on: connected }" />
    </div>

    <div v-if="!view" class="sparse">连接中…</div>
    <TerminalView
      v-else-if="activeView === 'terminal' && view.terminal"
      :view="view.terminal"
      @cd="cd"
    />
    <ChatView v-else-if="activeView === 'chat' && view.chat" :view="view.chat" @option="pickOption" />
    <div v-else class="sparse">该插件未提供此视图</div>

    <template v-if="view">
      <Toolbar :items="view.toolbar" @run="onToolbar" @open="(hook) => hook === 'dir-browser' && (browserOpen = true)" />
    </template>
    <Composer
      @send="send"
      :placeholder="isClaude ? '发送给 Claude…' : session.atPrompt ? '输入命令…' : '注意：前台程序不是 shell'"
    />

    <DirBrowser
      v-if="browserOpen"
      :start-path="session.cwd || '/'"
      @close="browserOpen = false"
      @cd="cd"
    />
  </div>
</template>
