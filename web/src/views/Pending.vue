<template>
  <div class="page">
    <div class="card pending">
      <el-icon :size="36" class="ic"><Clock /></el-icon>
      <h3>「{{ route.meta.title }}」页面尚未接入管理服务</h3>
      <p class="muted">将在 {{ route.meta.milestone }} 接入。目前可以在「规则」页编辑分流规则并应用。</p>
      <el-button type="primary" plain @click="router.push('/rules')">去规则页</el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import { Clock } from '@element-plus/icons-vue'

const route = useRoute()
const router = useRouter()
</script>

<style scoped>
.pending {
  max-width: 520px;
  margin: 48px auto;
  padding: 36px 24px;
  text-align: center;
}
.ic {
  color: var(--el-color-primary);
}
h3 {
  margin: 12px 0 6px;
  font-size: 16px;
}
p {
  margin: 0 0 18px;
  font-size: 13px;
}
</style>
