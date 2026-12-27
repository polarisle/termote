<script setup lang="ts">
import type { ToolbarItem } from '../types'

defineProps<{ items: ToolbarItem[] }>()
const emit = defineEmits<{ run: [item: ToolbarItem]; open: [hook: string] }>()

function tap(item: ToolbarItem) {
  if (item.opens) emit('open', item.opens)
  else if (item.action) emit('run', item)
}
</script>

<template>
  <div class="toolbar">
    <button
      v-for="item in items"
      :key="item.id"
      class="tool-btn"
      :class="{ primary: item.id === 'cd' }"
      @click="tap(item)"
    >
      {{ item.label }}
    </button>
  </div>
</template>
