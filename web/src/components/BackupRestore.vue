<template>
  <div class="card">
    <div class="card-title">备份与恢复</div>
    <p class="muted small gap">备份包含全部配置、历史版本和未应用的修改，不含登录密码和内核 secret（这两项属于本机）。备份里有订阅地址，请妥善保管。</p>
    <div class="actions">
      <el-button :icon="Download" :loading="downloading" data-testid="backup-download" @click="download">下载备份</el-button>
      <el-button :icon="UploadFilled" data-testid="backup-open" @click="openImport">导入备份</el-button>
    </div>

    <el-dialog v-model="visible" title="导入备份" width="540px" append-to-body :close-on-click-modal="false" :close-on-press-escape="!running" :show-close="!running">
      <template v-if="!started">
        <div class="pick">
          <input ref="input" type="file" accept=".db,application/octet-stream" class="file-hidden" data-testid="backup-file" @change="onFile" />
          <el-button data-testid="backup-pick" @click="input?.click()">{{ file ? '重新选择' : '选择备份文件' }}</el-button>
          <span class="name" :class="file ? '' : 'muted'">{{ file?.name ?? 'Junction 导出的备份（.db 文件）' }}</span>
        </div>
        <el-alert type="warning" :closable="false" show-icon title="导入会替换当前的配置草稿、历史版本和未应用的修改，无法撤销" description="登录密码和内核 secret 保持本机的不变。导入后内核立刻切换到备份里已应用的版本，期间新建的连接会短暂失败。" style="margin-top: 14px" />
        <el-alert v-if="failure" type="error" :closable="false" show-icon title="没有导入，一切保持原样" style="margin-top: 14px" class="failure">
          <div v-for="(m, i) in failure" :key="i">{{ m }}</div>
        </el-alert>
      </template>

      <template v-else>
        <el-steps direction="vertical" :active="active" :process-status="result && !result.ok ? 'error' : 'process'" finish-status="success" class="steps">
          <el-step v-for="s in IMPORT_STEPS" :key="s.key" :title="s.label" />
        </el-steps>
        <el-result v-if="result && result.ok && !running" icon="success" title="已导入备份" :sub-title="`内核已切换到备份里已应用的版本 #${result.revision?.id}`" class="result" />
        <div v-if="result && !result.ok" class="errors">
          <div class="err-title"><el-icon><CircleCloseFilled /></el-icon> 没有导入，一切保持原样</div>
          <div v-for="(e, i) in result.errors" :key="i" class="err">{{ e.message }}</div>
        </div>
      </template>

      <template #footer>
        <el-button v-if="!running" @click="visible = false">{{ started ? '关闭' : '取消' }}</el-button>
        <el-button v-if="!started" type="primary" :disabled="!file" data-testid="backup-import" @click="run">开始导入</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { CircleCloseFilled, Download, UploadFilled } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { APPLY_STEPS, handleError, refresh } from '../stores/config'
import type { ApplyResult } from '../api/server'
import type { ApplyStep } from '../types'

const IMPORT_STEPS = APPLY_STEPS.filter((s) => s.key !== 'record')

const downloading = ref(false)
async function download() {
  downloading.value = true
  try {
    ElMessage.success(`已下载 ${await api.downloadBackup()}，请妥善保管`)
  } catch (e) {
    handleError(e)
  } finally {
    downloading.value = false
  }
}

const visible = ref(false)
const file = ref<File>()
const input = ref<HTMLInputElement>()
const started = ref(false)
const running = ref(false)
const step = ref<ApplyStep | null>(null)
const result = ref<ApplyResult>()
/** 检查没通过时的原因（这时还没开始替换任何东西） */
const failure = ref<string[]>()

function openImport() {
  started.value = false
  running.value = false
  step.value = null
  result.value = undefined
  failure.value = undefined
  file.value = undefined
  visible.value = true
}

function onFile() {
  file.value = input.value?.files?.[0]
  failure.value = undefined
}

const active = computed(() => {
  if (result.value?.ok) return IMPORT_STEPS.length
  const i = IMPORT_STEPS.findIndex((s) => s.key === step.value)
  return i < 0 ? 0 : i
})

async function run() {
  if (!file.value) return
  try {
    await ElMessageBox.confirm(`导入后，当前的配置草稿、历史版本和未应用的修改都会被「${file.value.name}」里的内容替换，无法撤销。确定导入？`, '二次确认', {
      type: 'warning',
      confirmButtonText: '导入',
      confirmButtonClass: 'el-button--danger',
      cancelButtonText: '取消',
    })
  } catch {
    return
  }
  running.value = true
  try {
    started.value = true
    result.value = await api.restoreBackup(file.value, (s) => (step.value = s))
  } catch (e) {
    // 检查没通过（不是备份、配置在当前内核上用不了、订阅拉不到）：退回选文件的界面并说明原因
    started.value = false
    if (e instanceof api.ApiError) failure.value = [e.message, ...e.errors.map((x) => x.message)]
    else handleError(e)
  } finally {
    running.value = false
  }
  if (result.value?.ok) await refresh()
}
</script>

<style scoped>
.small {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 12px;
}
.actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}
.pick {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.file-hidden {
  display: none;
}
.name {
  word-break: break-all;
}
.steps {
  height: 225px;
  margin: 0 0 0 10px;
}
.result {
  padding: 10px 0 0;
}
.errors {
  margin-top: 12px;
  padding: 12px;
  border-radius: 6px;
  background: var(--el-color-danger-light-9);
}
.err-title {
  font-weight: 600;
  color: var(--el-color-danger);
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 8px;
}
.failure :deep(.el-alert__content) {
  word-break: break-word;
}
</style>
