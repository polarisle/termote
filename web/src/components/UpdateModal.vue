<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import MarkdownIt from 'markdown-it'
import type { UpdateInfo } from '../types'
import { applyUpdate, fetchSessions } from '../api'

const props = defineProps<{ info: UpdateInfo }>()
const emit = defineEmits<{ close: []; applied: [version: string] }>()

// html:false 防注入（发布说明来自 GitHub，仍按不可信内容处理），
// 标准换行语义（breaks:false，区别于聊天的单换行成 <br>）。
const md = new MarkdownIt({ html: false, breaks: false, linkify: true })

// 链接一律新开标签页：发布说明里的 GitHub 链接不该把会话页顶掉。
const defLink = md.renderer.rules.link_open
md.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  tokens[idx].attrSet('target', '_blank')
  tokens[idx].attrSet('rel', 'noreferrer')
  if (defLink) return defLink(tokens, idx, options, env, self)
  return self.renderToken(tokens, idx, options)
}

const notesHtml = computed(() => (props.info.notes ? md.render(props.info.notes) : ''))

// 流程：confirm 确认 → updating 服务端下载替换 → waiting 等重启回来
// → done 完成；任意一步失败进 error（可重试，更新在服务端可续做）。
type Stage = 'confirm' | 'updating' | 'waiting' | 'done' | 'error'
const stage = ref<Stage>('confirm')
const errMsg = ref('')
const applied = ref('')

async function onConfirm() {
  stage.value = 'updating'
  try {
    const { applied: v } = await applyUpdate()
    applied.value = v
    stage.value = 'waiting'
    await waitRestart()
    stage.value = 'done'
    emit('applied', v)
  } catch (e) {
    errMsg.value = e instanceof Error ? e.message : String(e)
    stage.value = 'error'
  }
}

// 等服务重启回来且版本号变化：每秒探一次 /api/sessions（失败属预期，
// 重启窗口期连不上），90 秒超时。
let waitTimer: number | undefined
function waitRestart(): Promise<void> {
  const old = props.info.current
  return new Promise((resolve, reject) => {
    const start = Date.now()
    waitTimer = window.setInterval(async () => {
      if (Date.now() - start > 90_000) {
        window.clearInterval(waitTimer)
        waitTimer = undefined
        reject(new Error('等待服务重启超时，请刷新页面确认版本'))
        return
      }
      try {
        const list = await fetchSessions()
        if (list.version && list.version !== old) {
          window.clearInterval(waitTimer)
          waitTimer = undefined
          resolve()
        }
      } catch {
        /* 重启窗口期连不上属预期 */
      }
    }, 1000)
  })
}

function retry() {
  stage.value = 'confirm'
  errMsg.value = ''
}

onUnmounted(() => {
  if (waitTimer !== undefined) window.clearInterval(waitTimer)
})
</script>

<template>
  <div class="modal-mask" @click.self="emit('close')">
    <div class="modal">
      <div class="modal-head">
        <div class="modal-path">版本更新</div>
        <button class="icon-btn" @click="emit('close')">✕</button>
      </div>
      <div class="modal-body update-body">
        <div class="update-vers">
          <span class="cur">{{ info.current }}</span>
          <span class="arrow">→</span>
          <span class="next">{{ info.latest }}</span>
        </div>
        <div v-if="notesHtml" class="md update-notes" v-html="notesHtml"></div>
        <div class="update-foot">
          <span v-if="stage === 'error'" class="update-err">{{ errMsg }}</span>
          <span v-else-if="stage === 'done'" class="update-done">已更新到 {{ applied }}</span>
          <button v-if="stage === 'confirm'" class="tool-btn primary" @click="onConfirm">
            更新到 {{ info.latest }}
          </button>
          <button v-else-if="stage === 'updating'" class="tool-btn primary" disabled>
            正在下载并安装…
          </button>
          <button v-else-if="stage === 'waiting'" class="tool-btn primary" disabled>
            等待服务重启…
          </button>
          <button v-else-if="stage === 'done'" class="tool-btn primary" @click="emit('close')">好</button>
          <template v-else>
            <button class="tool-btn" @click="retry">重试</button>
            <button class="tool-btn primary" @click="emit('close')">关闭</button>
          </template>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.update-body {
  padding: 12px 14px;
}

.update-vers {
  display: flex;
  align-items: center;
  gap: 8px;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 12.5px;
}

.update-vers .cur,
.update-vers .arrow {
  color: var(--text-dim);
}

.update-vers .next {
  color: var(--accent-2);
  font-weight: 600;
}

.update-notes {
  margin-top: 10px;
  padding: 10px 12px;
  border: 1px solid var(--border);
  border-radius: 10px;
  max-height: 36vh;
  overflow-y: auto;
  font-size: 13px;
}

.update-foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 10px;
  padding-top: 12px;
  margin-top: 12px;
  border-top: 1px solid var(--border);
}

.update-foot button[disabled] {
  opacity: 0.6;
  cursor: default;
}

.update-err {
  flex: 1;
  min-width: 0;
  color: var(--danger);
  font-size: 12.5px;
}

.update-done {
  flex: 1;
  min-width: 0;
  color: var(--ok);
  font-size: 13px;
}
</style>