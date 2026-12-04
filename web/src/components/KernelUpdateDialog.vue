<template>
  <el-dialog
    :model-value="open"
    :title="title"
    width="520px"
    append-to-body
    :close-on-click-modal="false"
    :close-on-press-escape="!running"
    :show-close="!running"
    data-testid="kernel-update-dialog"
    @update:model-value="close"
  >
    <ul class="steps">
      <li v-for="(s, i) in steps" :key="i" :class="s.status" data-testid="kernel-update-step">
        <el-icon class="icon">
          <Loading v-if="s.status === 'running'" class="spin" />
          <CircleCheck v-else-if="s.status === 'done'" />
          <CircleClose v-else />
        </el-icon>
        <div>
          <div>{{ KERNEL_UPDATE_STEP[s.step] }}</div>
          <div v-if="s.detail" class="muted small detail">{{ s.detail }}</div>
        </div>
      </li>
    </ul>
    <el-alert v-if="summary" :type="summary.type" :closable="false" show-icon :title="summary.title" data-testid="kernel-update-result" class="result">
      <template v-if="summary.hint || outcome?.message" #default>
        <div v-if="outcome?.message && outcome.result !== 'updated'" class="message">{{ outcome.message }}</div>
        <div v-if="summary.hint">{{ summary.hint }}</div>
      </template>
    </el-alert>
    <template #footer>
      <el-button :disabled="running" @click="close">{{ running ? '正在进行，请不要关闭页面' : '关闭' }}</el-button>
    </template>
  </el-dialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { CircleCheck, CircleClose, Loading } from '@element-plus/icons-vue'
import * as api from '../api/server'
import type { KernelUpdateOutcome } from '../api/server'
import { handleError } from '../stores/config'
import { finishKernelUpdateSteps, KERNEL_UPDATE_STEP, kernelUpdateSummary, mergeKernelUpdateEvent, type KernelUpdateStepItem } from '../utils'
import type { KernelName } from '../types'

const emit = defineEmits<{ finished: [] }>()

const open = ref(false)
const running = ref(false)
const title = ref('')
const steps = ref<KernelUpdateStepItem[]>([])
const outcome = ref<KernelUpdateOutcome>()
const summary = computed(() => (outcome.value ? kernelUpdateSummary(outcome.value) : undefined))

/** 更新到某个发布版本（update）或切回已安装的版本（switch），在对话框里显示进度和结果。 */
async function run(kind: 'update' | 'switch', kernel: KernelName, version: string) {
  title.value = kind === 'update' ? `更新到 ${version}` : `切换到 ${version}`
  steps.value = []
  outcome.value = undefined
  running.value = true
  open.value = true
  try {
    const fn = kind === 'update' ? api.updateKernel : api.rollbackKernel
    const out = await fn(kernel, version, (e) => (steps.value = mergeKernelUpdateEvent(steps.value, e)))
    steps.value = finishKernelUpdateSteps(steps.value, out.ok)
    outcome.value = out
  } catch (e) {
    open.value = false
    handleError(e)
  } finally {
    running.value = false
    emit('finished')
  }
}

function close() {
  if (!running.value) open.value = false
}

defineExpose({ run })
</script>

<style scoped>
.steps {
  list-style: none;
  margin: 0 0 12px;
  padding: 0;
}
.steps li {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  padding: 6px 0;
}
.icon {
  margin-top: 3px;
}
.done .icon {
  color: var(--el-color-success);
}
.failed .icon {
  color: var(--el-color-danger);
}
.running .icon {
  color: var(--el-color-primary);
}
.spin {
  animation: spin 1s linear infinite;
}
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
.small {
  font-size: 12.5px;
}
.detail {
  word-break: break-word;
}
.message {
  white-space: pre-wrap;
  word-break: break-word;
  margin-bottom: 4px;
}
.result {
  margin-top: 4px;
}
</style>
