<template>
  <header class="page-header">
    <div class="ph-main">
      <h1 class="ph-title">
        <i v-if="icon" :class="icon" aria-hidden="true"></i>{{ title }}
      </h1>
      <div v-if="$slots.meta" class="ph-meta">
        <slot name="meta"/>
      </div>
      <p v-if="description" class="ph-desc">{{ description }}</p>
    </div>
    <div v-if="$slots.actions" class="ph-actions">
      <slot name="actions"/>
    </div>
  </header>
</template>

<script setup>
/**
 * 页面标题栏：每个页面唯一的 h1，右侧最多一个主操作。
 * 取代此前四个页面各自复制一份 .page-head / .page-title 的做法。
 */
defineProps({
  title: { type: String, required: true },
  /** Font Awesome 类名，如图标装饰用 */
  icon: { type: String, default: '' },
  /** 标题下的一行说明，可选 */
  description: { type: String, default: '' }
})
</script>

<style scoped>
.page-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: var(--space-3);
  flex: 0 0 auto;
}

.ph-main {
  display: flex;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.ph-title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  font-size: var(--text-lg);
  font-weight: var(--weight-heading);
  line-height: var(--leading-tight);
  letter-spacing: -.01em;
  color: var(--foreground);
}

/* 图标跟随文字色，不用强调色：强调色只留给激活态与关键数据 */
.ph-title i {
  font-size: var(--text-base);
  color: var(--text-muted);
}

.ph-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: var(--space-2);
  min-width: 0;
}

.ph-desc {
  margin: 0;
  font-size: var(--text-xs);
  color: var(--text-muted);
  line-height: var(--leading-body);
}

.ph-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  flex-wrap: wrap;
  gap: var(--space-2);
  flex: 0 1 auto;
  min-width: 0;
}
</style>
