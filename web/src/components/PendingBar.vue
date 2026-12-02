<template>
  <div class="bar" :class="{ dirty: store.pending.length, error: store.errors.length }">
    <template v-if="store.errors.length">
      <el-icon class="ic"><CircleCloseFilled /></el-icon>
      <span>上次应用失败：{{ store.errors[0].message }}<template v-if="store.errors.length > 1"> 等 {{ store.errors.length }} 个错误</template></span>
    </template>
    <template v-else-if="store.pending.length">
      <el-icon class="ic"><WarningFilled /></el-icon>
      <span><b>{{ store.pending.length }}</b> 处修改未应用，内核仍在运行版本 #{{ store.appliedRevisionId }}</span>
    </template>
    <template v-else>
      <el-icon class="ic ok"><CircleCheckFilled /></el-icon>
      <span class="muted">配置与内核一致 · 运行版本 #{{ store.appliedRevisionId }}</span>
    </template>
    <div class="spacer" />
    <el-tooltip content="开启后每次保存会在 1 秒后自动应用" placement="bottom">
      <div class="auto">
        <span class="muted hide-mobile">保存即应用</span>
        <el-switch :model-value="store.autoApply" size="small" @change="(v: string | number | boolean) => setAutoApply(!!v)" />
      </div>
    </el-tooltip>
    <template v-if="store.pending.length">
      <el-button size="small" @click="diffVisible = true">查看差异</el-button>
      <el-popconfirm title="丢弃全部未应用的修改？" confirm-button-text="丢弃" cancel-button-text="取消" width="220" @confirm="discardAll">
        <template #reference>
          <el-button size="small">丢弃</el-button>
        </template>
      </el-popconfirm>
      <el-button size="small" type="primary" :loading="store.apply.running" @click="openApply">应用</el-button>
    </template>
  </div>

  <el-dialog v-model="diffVisible" title="未应用的修改" width="640px" append-to-body>
    <p class="muted" style="margin-top: 0">与运行中的版本 #{{ store.appliedRevisionId }} 对比</p>
    <DiffList :items="store.pending" />
    <template #footer>
      <el-button @click="diffVisible = false">关闭</el-button>
      <el-button type="primary" @click="openApply">应用这些修改</el-button>
    </template>
  </el-dialog>

  <el-dialog v-model="applyVisible" title="应用配置" width="520px" append-to-body>
    <DiffList :items="store.pending" compact />
    <el-input v-model="message" placeholder="版本说明（可选，不填则自动生成）" style="margin-top: 14px" maxlength="80" @keyup.enter="confirmApply" />
    <template #footer>
      <el-button @click="applyVisible = false">取消</el-button>
      <el-button type="primary" @click="confirmApply">应用</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { CircleCheckFilled, CircleCloseFilled, WarningFilled } from '@element-plus/icons-vue'
import DiffList from './DiffList.vue'
import { discardAll, runApply, setAutoApply, store } from '../stores/config'

const diffVisible = ref(false)
const applyVisible = ref(false)
const message = ref('')

function openApply() {
  diffVisible.value = false
  message.value = ''
  applyVisible.value = true
}

function confirmApply() {
  applyVisible.value = false
  runApply(message.value.trim())
}
</script>

<style scoped>
.bar {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 8px 20px;
  font-size: 13px;
  background: var(--card-bg);
  border-bottom: 1px solid var(--border);
  min-height: 44px;
  flex-wrap: wrap;
}
.bar.dirty {
  background: var(--el-color-warning-light-9);
  border-bottom-color: var(--el-color-warning-light-7);
}
.bar.error {
  background: var(--el-color-danger-light-9);
  border-bottom-color: var(--el-color-danger-light-7);
}
.ic {
  color: var(--el-color-warning);
  font-size: 16px;
}
.bar.error .ic {
  color: var(--el-color-danger);
}
.ic.ok {
  color: var(--el-color-success);
}
.spacer {
  flex: 1;
}
.auto {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-right: 6px;
}
</style>
