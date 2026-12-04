<template>
  <el-alert v-if="alert" class="kernel-alert" type="error" :closable="false" show-icon data-testid="kernel-alert">
    <template #title>{{ alert.title }}</template>
    <p class="detail">{{ alert.detail }}</p>
    <p v-if="store.kernel.lastError" class="detail err">{{ store.kernel.lastError }}</p>
    <div class="actions">
      <el-button size="small" :loading="checking" @click="recheck">重试</el-button>
      <el-button v-if="alert.restartable" size="small" type="danger" plain :loading="restarting" @click="restart">{{ restarting ? '正在重启' : '重启内核' }}</el-button>
    </div>
  </el-alert>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { kernelAlert } from '../utils'
import { refreshKernel, store } from '../stores/config'
import { confirmRestart, restartKernelFlow } from '../kernelRestart'

const checking = ref(false)
const restarting = ref(false)
const alert = computed(() => (store.loaded ? kernelAlert(store.kernel) : null))

async function recheck() {
  checking.value = true
  try {
    await refreshKernel(true)
  } finally {
    checking.value = false
  }
}

async function restart() {
  if (!(await confirmRestart())) return
  restarting.value = true
  try {
    await restartKernelFlow(store.kernel.running)
  } finally {
    restarting.value = false
  }
}
</script>

<style scoped>
/* 页面高度不够时它不能被压缩：内核告警比下面的内容重要，压缩会把标题和按钮裁掉 */
.kernel-alert {
  flex-shrink: 0;
  border-radius: 0;
  border-left: 0;
  border-right: 0;
}
.detail {
  margin: 4px 0 0;
  line-height: 1.6;
}
.err {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 12px;
  opacity: 0.85;
  word-break: break-all;
}
.actions {
  display: flex;
  gap: 8px;
  margin-top: 8px;
  flex-wrap: wrap;
}
</style>
