<template>
  <section class="card section-card">
    <div v-if="title || $slots.actions" class="sc-head" :class="{ 'no-divider': !divider }">
      <h2 class="sc-title">
        <i v-if="icon" :class="icon" aria-hidden="true"></i>{{ title }}
      </h2>
      <div v-if="$slots.actions" class="sc-actions">
        <slot name="actions"/>
      </div>
    </div>
    <slot/>
    <div v-if="$slots.footer" class="sc-footer">
      <slot name="footer"/>
    </div>
  </section>
</template>

<script setup>
/**
 * 带标题的卡片容器。
 * 标题与操作分居两端，但只在「两端都有内容」时生效——此前 WiFi 页把
 * justify-content: space-between 写死在 .card-title 上，单个标题会被推到
 * 最右侧，与图标拉开一整行。
 */
defineProps({
  title: { type: String, default: '' },
  icon: { type: String, default: '' },
  /** 标题与内容之间是否画分隔线 */
  divider: { type: Boolean, default: true }
})
</script>

<style scoped>
.section-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.sc-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: var(--space-2);
  margin-bottom: var(--space-3);
  padding-bottom: var(--space-2);
  border-bottom: 1px dashed var(--border-subtle);
}

.sc-head.no-divider {
  border-bottom: none;
  padding-bottom: 0;
}

.sc-title {
  display: flex;
  align-items: center;
  gap: var(--space-2);
  margin: 0;
  font-size: var(--text-sm);
  font-weight: var(--weight-heading);
  line-height: var(--leading-tight);
  color: var(--foreground);
  min-width: 0;
}

.sc-title i {
  font-size: var(--text-xs);
  color: var(--text-muted);
}

.sc-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  justify-content: flex-end;
  gap: var(--space-1);
  flex: 0 1 auto;
  min-width: 0;
}

.sc-footer {
  margin-top: var(--space-3);
  padding-top: var(--space-2);
  border-top: 1px dashed var(--border-subtle);
}
</style>
