<template>
  <div class="empty-state" :class="`size-${size}`">
    <i v-if="icon" :class="icon" aria-hidden="true"></i>
    <p class="es-title">{{ title }}</p>
    <p v-if="description" class="es-desc">{{ description }}</p>
    <button v-if="actionLabel" class="btn btn-primary es-action" @click="$emit('action')">
      {{ actionLabel }}
    </button>
  </div>
</template>

<script setup>
/**
 * 空态：图标 + 一句说明 + 至多一个动作。
 * 用于替换「一块空白区域 + 角落一行灰字」的处理方式。
 */
defineProps({
  icon: { type: String, default: 'far fa-folder-open' },
  title: { type: String, required: true },
  description: { type: String, default: '' },
  actionLabel: { type: String, default: '' },
  /** sm 用于卡片内部的图表区等受限高度容器 */
  size: { type: String, default: 'md' }
})
defineEmits(['action'])
</script>

<style scoped>
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: var(--space-1);
  padding: var(--space-6) var(--space-4);
  text-align: center;
}

.empty-state.size-sm {
  gap: 2px;
  padding: var(--space-2);
}

.empty-state i {
  font-size: var(--text-lg);
  color: var(--text-muted);
  opacity: .7;
}

.size-sm i {
  font-size: var(--text-base);
}

.es-title {
  margin: 0;
  font-size: var(--text-sm);
  color: var(--text-secondary);
  line-height: var(--leading-tight);
}

.size-sm .es-title {
  font-size: var(--text-xs);
  color: var(--text-muted);
}

.es-desc {
  margin: 0;
  font-size: var(--text-xs);
  color: var(--text-muted);
  line-height: var(--leading-body);
  max-width: 34em;
}

.es-action {
  margin-top: var(--space-2);
}
</style>
