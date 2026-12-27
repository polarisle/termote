<script setup lang="ts">
import { ref } from 'vue'

const props = defineProps<{ placeholder?: string }>()
const emit = defineEmits<{ send: [text: string] }>()

const text = ref('')

function submit() {
  const t = text.value.trim()
  if (!t) return
  emit('send', t)
  text.value = ''
}
</script>

<template>
  <div class="composer">
    <input
      v-model="text"
      :placeholder="placeholder ?? '输入命令…'"
      autocapitalize="off"
      autocomplete="off"
      autocorrect="off"
      spellcheck="false"
      enterkeyhint="send"
      @keydown.enter.prevent="submit"
    />
    <button class="send-btn" :disabled="!text.trim()" @click="submit">发送</button>
  </div>
</template>
