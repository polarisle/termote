<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { LiveSocket, fetchSessions, postAction } from './api'
import type { LiveViewData, Session } from './types'
import SessionList from './components/SessionList.vue'
import SessionView from './components/SessionView.vue'

const sessions = ref<Session[]>([])
const running = ref(true)
const selectedId = ref<string | null>(null)
const views = ref<Map<string, LiveViewData>>(new Map())
const liveError = ref('')
const connected = ref(false)
const wide = ref(window.innerWidth >= 900)

const live = new LiveSocket()
let pollTimer: number | undefined

const selected = computed(() => sessions.value.find((s) => s.id === selectedId.value) ?? null)
const selectedView = computed(() =>
  selectedId.value ? (views.value.get(selectedId.value) ?? null) : null,
)

async function refreshSessions() {
  try {
    const list = await fetchSessions()
    running.value = list.running
    sessions.value = list.sessions
    if (selectedId.value && !list.sessions.some((s) => s.id === selectedId.value)) {
      back()
    }
  } catch {
    running.value = false
  }
}

function select(id: string) {
  if (selectedId.value && selectedId.value !== id) live.unsubscribe(selectedId.value)
  selectedId.value = id
  live.subscribe(id)
}

function back() {
  if (selectedId.value) live.unsubscribe(selectedId.value)
  selectedId.value = null
}

function onResize() {
  wide.value = window.innerWidth >= 900
}

onMounted(() => {
  live.start()
  live.onMessage((msg) => {
    if (msg.type === 'view' && msg.sessionId && msg.data) {
      views.value.set(msg.sessionId, msg.data)
      views.value = new Map(views.value)
    } else if (msg.type === 'error') {
      liveError.value = msg.message ?? ''
      setTimeout(() => (liveError.value = ''), 4000)
    }
  })
  setInterval(() => (connected.value = live.connected), 1000)
  void refreshSessions()
  pollTimer = window.setInterval(refreshSessions, 3000)
  document.addEventListener('visibilitychange', onVisible)
  window.addEventListener('resize', onResize)
})

function onVisible() {
  if (document.visibilityState === 'visible') void refreshSessions()
}

onUnmounted(() => {
  if (pollTimer !== undefined) clearInterval(pollTimer)
  document.removeEventListener('visibilitychange', onVisible)
  window.removeEventListener('resize', onResize)
  live.stop()
})
</script>

<template>
  <div class="app-shell">
    <div v-if="liveError" class="error-banner">{{ liveError }}</div>
    <div class="main-split">
      <div class="sidebar" v-show="wide || !selected">
        <div class="topbar list-topbar">
          <span class="conn-dot" :class="{ on: connected && running }" />
          <div class="topbar-title">termote</div>
          <button class="icon-btn" @click="postAction({ kind: 'new-window' })" title="新窗口">＋</button>
        </div>
        <SessionList :sessions="sessions" :selected-id="selectedId" @select="select" />
      </div>
      <div class="detail" v-if="selected">
        <SessionView :session="selected" :view="selectedView" :connected="connected" @back="back" />
      </div>
    </div>
  </div>
</template>
