<template>
  <div class="metric-card">
    <div class="m-label">{{ label }}</div>
    <div class="m-value-row">
      <span class="m-value" :class="[toneClass, { idle: idle }]">{{ value }}</span>
      <span v-if="unit" class="m-unit">{{ unit }}</span>
    </div>
    <div v-if="context" class="m-context">{{ context }}</div>
  </div>
</template>

<script setup>
import { computed } from 'vue'

/**
 * 度量卡：标签 + 主数值 + 一行上下文。
 * 数值统一 tabular-nums，避免每秒刷新时数字宽度变化导致整行抖动。
 * 不使用彩色圆底图标：Arc 的规则里图标不装进圆角容器，颜色留给数值状态。
 */
const props = defineProps({
  label: { type: String, required: true },
  value: { type: String, required: true },
  unit: { type: String, default: '' },
  context: { type: String, default: '' },
  /** up / down 用于上下行配色，其余保持正文色 */
  tone: { type: String, default: 'default' },
  /** 无数据时降低存在感（"--" 不应看起来像真实数值） */
  idle: { type: Boolean, default: false }
})

const toneClass = computed(() => (props.tone === 'up' || props.tone === 'down' ? `tone-${props.tone}` : ''))
</script>

<style scoped>
.metric-card {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.m-label {
  font-size: var(--text-xs);
  color: var(--text-secondary);
  line-height: var(--leading-tight);
}

.m-value-row {
  display: flex;
  align-items: baseline;
  gap: 6px;
  min-width: 0;
}

.m-value {
  font-size: var(--text-xl);
  font-weight: var(--weight-medium);
  line-height: 1.2;
  letter-spacing: -.01em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  color: var(--foreground);
}

.m-value.tone-up {
  color: var(--c-chart-up);
}

.m-value.tone-down {
  color: var(--c-chart-down);
}

.m-value.idle {
  color: var(--text-muted);
  font-weight: var(--weight-regular);
}

.m-unit {
  font-size: var(--text-xs);
  color: var(--text-muted);
  white-space: nowrap;
}

.m-context {
  font-size: var(--text-xs);
  color: var(--text-muted);
  line-height: var(--leading-tight);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
</style>
