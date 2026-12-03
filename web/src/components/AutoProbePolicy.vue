<template>
  <div class="card" data-testid="probe-policy">
    <div class="card-title">
      出口地区自动探测
      <div style="flex: 1" />
      <el-button size="small" type="primary" :loading="saving" :disabled="!dirty" data-testid="probe-policy-save" @click="save">保存</el-button>
    </div>
    <p class="muted tip gap">
      只对探测过的订阅（已有自动生成的地区分组）生效，新加的订阅请先在「分组」页手动探测一次。探测会经每个节点发起连接，节点多时要几分钟。结果写进草稿：开着“保存即应用”时自动应用，否则在状态栏里显示为未应用的修改。这里的设置保存后立即生效，不经过草稿。
    </p>
    <el-form label-width="150px" label-position="left" class="form">
      <el-form-item label="订阅地址变化后">
        <el-switch v-model="form.onUrlChange" data-testid="probe-on-url-change" />
        <span class="muted tip note">应用成功后在后台探测地址变了的订阅</span>
      </el-form-item>
      <el-form-item label="每天自动探测">
        <el-switch v-model="form.daily" data-testid="probe-daily" />
        <el-input v-model="form.dailyTime" type="time" class="time" :disabled="!form.daily" data-testid="probe-daily-time" />
        <span class="muted tip note">按服务器时间</span>
      </el-form-item>
    </el-form>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as api from '../api/server'
import type { ProbePolicy } from '../api/server'
import { handleError } from '../stores/config'

const saved = ref<ProbePolicy>({ onUrlChange: true, daily: false, dailyTime: '04:00' })
const form = reactive<ProbePolicy>({ ...saved.value })
const saving = ref(false)
const dirty = computed(() => (Object.keys(form) as (keyof ProbePolicy)[]).some((k) => form[k] !== saved.value[k]))

onMounted(async () => {
  try {
    saved.value = await api.getProbePolicy()
    Object.assign(form, saved.value)
  } catch (e) {
    handleError(e)
  }
})

async function save() {
  saving.value = true
  try {
    saved.value = await api.putProbePolicy({ ...form })
    Object.assign(form, saved.value)
    ElMessage.success('已保存，立即生效')
  } catch (e) {
    handleError(e)
  } finally {
    saving.value = false
  }
}
</script>

<style scoped>
.tip {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 12px;
  line-height: 1.6;
}
.note {
  margin-left: 10px;
}
.time {
  width: 140px;
  margin-left: 12px;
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
