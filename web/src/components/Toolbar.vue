<script setup lang="ts">
import type { ToolbarItem } from '../types'
import CustomCommands from './CustomCommands.vue'

defineProps<{ items: ToolbarItem[] }>()
const emit = defineEmits<{ run: [item: ToolbarItem]; open: [hook: string]; custom: [command: string] }>()

function tap(item: ToolbarItem) {
  if (item.opens) emit('open', item.opens)
  else if (item.action) emit('run', item)
}
</script>

<template>
  <div class="toolbar">
    <div class="toolbar-scroll">
      <button v-for="item in items" :key="item.id" class="tool-btn" :title="item.label" @click="tap(item)">
        <svg v-if="item.icon === 'up'" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
          <path d="M12 19V5M5 11.5l7-7 7 7" stroke="currentColor" stroke-width="2.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <svg v-else-if="item.icon === 'down'" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
          <path d="M12 5v14M5 12.5l7 7 7-7" stroke="currentColor" stroke-width="2.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <svg v-else-if="item.icon === 'left'" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
          <path d="M19 12H5M8.5 5.5L5 12l3.5 6.5" stroke="currentColor" stroke-width="2.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <svg v-else-if="item.icon === 'right'" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true">
          <path d="M5 12h14M15.5 5.5L19 12l-3.5 6.5" stroke="currentColor" stroke-width="2.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
        </svg>
        <template v-else>{{ item.label }}</template>
      </button>
    </div>
    <!-- 右侧固定「自定义」按钮：不随左侧按钮滚动 -->
    <CustomCommands @pick="(command) => emit('custom', command)" />
  </div>
</template>