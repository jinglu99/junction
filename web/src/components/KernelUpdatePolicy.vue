<template>
  <div class="policy" data-testid="update-policy">
    <div class="ptitle">自动检查与更新</div>
    <p class="muted small gap" data-testid="update-check">{{ info ? updateCheckText(info.status) : '正在读取…' }}</p>
    <el-alert v-if="form.auto && info?.status.waiting" type="info" :closable="false" show-icon :title="info.status.waiting" class="gap" data-testid="update-waiting" />
    <el-form v-if="info" label-width="120px" label-position="left" class="form">
      <el-form-item label="新版本提醒">
        <el-switch v-model="form.notify" data-testid="policy-notify" />
        <span class="muted small note">有新稳定版时在「设置」菜单上标出</span>
      </el-form-item>
      <el-form-item label="自动更新">
        <el-switch v-model="form.auto" :disabled="!store.kernel.controlled" data-testid="policy-auto" />
        <span class="muted small note">{{ store.kernel.controlled ? '每天检查，有新稳定版时在空闲时段自动更新，起不来会自动切回' : '这个环境没有监管内核的服务，不能自动更新' }}</span>
      </el-form-item>
      <el-form-item label="空闲时段">
        <div class="window">
          <el-input v-model="form.windowStart" type="time" class="time" data-testid="policy-start" />
          <span>到</span>
          <el-input v-model="form.windowEnd" type="time" class="time" data-testid="policy-end" />
          <span>且活动连接少于</span>
          <el-input-number v-model="form.maxConnections" :min="1" :max="100000" controls-position="right" class="conns" data-testid="policy-conns" />
          <span>个</span>
        </div>
        <div class="muted small">按服务器时间（{{ info.timezone }}）；结束早于开始表示跨午夜。更新时会短暂断网。</div>
      </el-form-item>
      <el-form-item label="只经代理下载">
        <el-switch v-model="form.viaProxy" data-testid="policy-proxy" />
        <span class="muted small note">从 GitHub 下载时直接走内核的代理端口；关着时先直连，连不上再走代理。手动更新也按这个</span>
      </el-form-item>
      <el-form-item>
        <el-button type="primary" plain :loading="saving" :disabled="!dirty" data-testid="policy-save" @click="save">保存</el-button>
      </el-form-item>
    </el-form>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import * as api from '../api/server'
import type { UpdatePolicy, UpdatePolicyInfo } from '../api/server'
import { handleError, refreshKernel, store } from '../stores/config'
import { updateCheckText } from '../utils'

const info = ref<UpdatePolicyInfo>()
const form = reactive<UpdatePolicy>({ notify: true, auto: false, windowStart: '03:00', windowEnd: '06:00', maxConnections: 20, viaProxy: false })
const saving = ref(false)
const dirty = computed(() => !!info.value && (Object.keys(form) as (keyof UpdatePolicy)[]).some((k) => form[k] !== info.value!.policy[k]))

/** 读策略和检查状态；表单有没保存的修改时只刷新状态。 */
async function load() {
  try {
    const keep = dirty.value
    info.value = await api.getUpdatePolicy()
    if (!keep) Object.assign(form, info.value.policy)
  } catch (e) {
    handleError(e)
  }
}

async function save() {
  saving.value = true
  try {
    info.value = await api.putUpdatePolicy({ ...form })
    Object.assign(form, info.value.policy)
    ElMessage.success('已保存，会按新的设置检查一次')
    // 服务端在后台检查，稍后刷新提醒和状态
    window.setTimeout(() => {
      load()
      refreshKernel()
    }, 1500)
  } catch (e) {
    handleError(e)
  } finally {
    saving.value = false
  }
}

let timer: number
onMounted(() => {
  load()
  timer = window.setInterval(load, 5000)
})
onBeforeUnmount(() => window.clearInterval(timer))
</script>

<style scoped>
.policy {
  margin-top: 16px;
  padding-top: 14px;
  border-top: 1px solid var(--border);
}
.ptitle {
  font-weight: 600;
  margin-bottom: 6px;
}
.small {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 12px;
}
.note {
  margin-left: 10px;
}
.window {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}
.time {
  width: 140px;
}
.conns {
  width: 110px;
}
.form :deep(.el-form-item) {
  margin-bottom: 12px;
}
@media (max-width: 768px) {
  .form :deep(.el-form-item) {
    flex-direction: column;
    align-items: flex-start;
  }
  .form :deep(.el-form-item__content) {
    margin-left: 0 !important;
  }
  .note {
    margin-left: 0;
    margin-top: 4px;
    display: block;
  }
}
</style>
