<template>
  <div class="auto" data-testid="auto-restart">
    <div class="atitle">无响应时自动重启</div>
    <p class="muted small gap">内核进程在运行但不响应、持续超过设定时长时，自动经监管内核的服务重启它（会断开所有连接）。正在启动或已经退出的内核交给监管者处理。</p>
    <el-form v-if="loaded" label-width="150px" label-position="left" class="form">
      <el-form-item label="自动重启">
        <el-tooltip :disabled="store.kernel.controlled" content="这个环境没有监管内核的服务，不能自动重启">
          <span><el-switch v-model="form.enabled" :disabled="!store.kernel.controlled" data-testid="auto-restart-enabled" /></span>
        </el-tooltip>
      </el-form-item>
      <el-form-item label="无响应多久后重启">
        <el-input-number v-model="form.afterSeconds" :min="15" :max="1800" controls-position="right" class="num" data-testid="auto-restart-after" />
        <span class="unit">秒</span>
      </el-form-item>
      <el-form-item label="两次重启至少间隔">
        <el-input-number v-model="form.minIntervalMinutes" :min="1" :max="1440" controls-position="right" class="num" />
        <span class="unit">分钟（间隔内再次无响应只告警）</span>
      </el-form-item>
      <el-form-item>
        <el-button type="primary" plain :loading="saving" :disabled="!dirty" data-testid="auto-restart-save" @click="save">保存</el-button>
      </el-form-item>
    </el-form>
    <p class="muted small" data-testid="auto-restart-last">
      最近一次自动重启：{{ store.kernel.autoRestart ? autoRestartText(store.kernel.autoRestart) : '没有' }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as api from '../api/server'
import type { WatchdogPolicy } from '../api/server'
import { handleError, store } from '../stores/config'
import { autoRestartText } from '../utils'

const saved = ref<WatchdogPolicy>({ enabled: false, afterSeconds: 60, minIntervalMinutes: 10 })
const form = reactive<WatchdogPolicy>({ ...saved.value })
const loaded = ref(false)
const saving = ref(false)
const dirty = computed(() => (Object.keys(form) as (keyof WatchdogPolicy)[]).some((k) => form[k] !== saved.value[k]))

onMounted(async () => {
  try {
    saved.value = (await api.getWatchdogPolicy()).policy
    Object.assign(form, saved.value)
    loaded.value = true
  } catch (e) {
    handleError(e)
  }
})

async function save() {
  saving.value = true
  try {
    saved.value = (await api.putWatchdogPolicy({ ...form })).policy
    Object.assign(form, saved.value)
    ElMessage.success(saved.value.enabled ? `已开启：内核无响应 ${saved.value.afterSeconds} 秒后自动重启` : '已关闭自动重启，内核无响应时只告警')
  } catch (e) {
    handleError(e)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.auto {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border);
}
.atitle {
  font-weight: 600;
  margin-bottom: 4px;
}
.small {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 10px;
}
.num {
  width: 120px;
}
.unit {
  margin-left: 8px;
  font-size: 12.5px;
  color: var(--muted);
}
.form :deep(.el-form-item) {
  margin-bottom: 10px;
}
@media (max-width: 768px) {
  .form :deep(.el-form-item) {
    flex-direction: column;
    align-items: flex-start;
  }
  .form :deep(.el-form-item__content) {
    margin-left: 0 !important;
  }
}
</style>
