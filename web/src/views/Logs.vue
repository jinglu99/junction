<template>
  <div class="page">
    <div class="page-head">
      <el-radio-group v-model="level" size="small">
        <el-radio-button value="debug">全部</el-radio-button>
        <el-radio-button value="info">info</el-radio-button>
        <el-radio-button value="warning">warning</el-radio-button>
        <el-radio-button value="error">error</el-radio-button>
      </el-radio-group>
      <el-input v-model="q" size="small" placeholder="搜索日志" clearable :prefix-icon="Search" style="width: 240px" />
      <div class="spacer" />
      <span class="muted small">{{ shown.length }} 条</span>
      <el-button size="small" :type="paused ? 'warning' : ''" :icon="paused ? VideoPlay : VideoPause" @click="togglePause">{{ paused ? '继续' : '暂停' }}</el-button>
      <el-button size="small" :icon="Delete" @click="clear">清空</el-button>
    </div>
    <div ref="box" class="card logs mono" @scroll="onScroll">
      <div v-for="l in shown" :key="l.id" class="line" :class="l.level">
        <span class="time">{{ new Date(l.time).toLocaleTimeString() }}</span>
        <span class="lv">{{ l.level.toUpperCase() }}</span>
        <span class="text">{{ l.text }}</span>
      </div>
      <el-empty v-if="!shown.length" description="暂无日志" :image-size="60" />
    </div>
    <el-button v-if="!stick" class="to-bottom" circle type="primary" :icon="Bottom" @click="scrollBottom" />
  </div>
</template>

<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { Bottom, Delete, Search, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import { live, setLogLevel, type LogLine } from '../api/kernel'

defineOptions({ name: 'Logs' })

const ORDER = { debug: 0, info: 1, warning: 2, error: 3 }
const level = ref<keyof typeof ORDER>('info')
watch(level, (l) => setLogLevel(l))
const q = ref('')
const paused = ref(false)
const frozen = ref<LogLine[] | null>(null)
const clearedAt = ref(0)
const box = ref<HTMLElement>()
const stick = ref(true)

const shown = computed(() => {
  const s = q.value.trim().toLowerCase()
  return (frozen.value ?? live.logs).filter((l) => l.id > clearedAt.value && ORDER[l.level] >= ORDER[level.value] && (!s || l.text.toLowerCase().includes(s))).slice(-500)
})
function togglePause() {
  paused.value = !paused.value
  frozen.value = paused.value ? [...live.logs] : null
}
function clear() {
  clearedAt.value = live.logs.at(-1)?.id ?? 0
}
function onScroll() {
  const el = box.value!
  stick.value = el.scrollHeight - el.scrollTop - el.clientHeight < 30
}
function scrollBottom() {
  box.value?.scrollTo({ top: box.value.scrollHeight })
  stick.value = true
}
watch(
  () => shown.value.length && shown.value[shown.value.length - 1]?.id,
  () => nextTick(() => stick.value && box.value && (box.value.scrollTop = box.value.scrollHeight)),
)
</script>

<style scoped>
.small {
  font-size: 12px;
}
.logs {
  height: calc(100vh - 170px);
  overflow-y: auto;
  padding: 8px 0;
  font-size: 12px;
}
.line {
  display: grid;
  grid-template-columns: 74px 62px 1fr;
  padding: 2px 14px;
  line-height: 1.6;
}
.line:hover {
  background: var(--el-fill-color-lighter);
}
.time {
  color: var(--muted);
}
.lv {
  font-weight: 600;
}
.info .lv {
  color: var(--el-color-primary);
}
.debug .lv {
  color: var(--muted);
}
.warning .lv {
  color: var(--el-color-warning);
}
.error .lv {
  color: var(--el-color-danger);
}
.error .text {
  color: var(--el-color-danger);
}
.text {
  word-break: break-all;
}
.to-bottom {
  position: fixed;
  right: 36px;
  bottom: 36px;
}
</style>
