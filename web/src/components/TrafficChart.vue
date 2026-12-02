<template>
  <div ref="wrap" class="chart">
    <svg :width="w" :height="h" @mousemove="onMove" @mouseleave="hover = -1">
      <g class="grid">
        <line v-for="i in 4" :key="i" :x1="padL" :x2="w - 6" :y1="y(max * (i / 4))" :y2="y(max * (i / 4))" />
        <text v-for="i in 4" :key="'t' + i" :x="padL - 6" :y="y(max * (i / 4)) + 4" text-anchor="end">{{ fmtSpeed(max * (i / 4)) }}</text>
      </g>
      <path :d="area('down')" class="down-area" />
      <path :d="line('down')" class="down-line" />
      <path :d="area('up')" class="up-area" />
      <path :d="line('up')" class="up-line" />
      <g v-if="hover >= 0 && points[hover]">
        <line :x1="x(hover)" :x2="x(hover)" :y1="6" :y2="h - 20" class="cursor" />
        <circle :cx="x(hover)" :cy="y(points[hover].down)" r="3.5" class="down-dot" />
        <circle :cx="x(hover)" :cy="y(points[hover].up)" r="3.5" class="up-dot" />
      </g>
      <text :x="padL" :y="h - 4" class="axis">{{ points.length }} 秒前</text>
      <text :x="w - 6" :y="h - 4" class="axis" text-anchor="end">现在</text>
    </svg>
    <div v-if="hover >= 0 && points[hover]" class="tip" :style="{ left: `${Math.min(x(hover) + 10, w - 150)}px` }">
      <div class="muted">{{ new Date(points[hover].t).toLocaleTimeString() }}</div>
      <div><span class="sw down" />下载 {{ fmtSpeed(points[hover].down) }}</div>
      <div><span class="sw up" />上传 {{ fmtSpeed(points[hover].up) }}</div>
    </div>
    <div class="legend">
      <span><span class="sw down" />下载</span>
      <span><span class="sw up" />上传</span>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { fmtSpeed } from '../utils'

const props = defineProps<{ points: { t: number; up: number; down: number }[]; height?: number }>()
const wrap = ref<HTMLElement>()
const w = ref(600)
const h = computed(() => props.height ?? 220)
const padL = 70
const hover = ref(-1)
const max = computed(() => {
  const m = Math.max(1, ...props.points.map((p) => Math.max(p.up, p.down)))
  const step = 2 ** Math.ceil(Math.log2(m / 1024)) * 1024
  return Math.max(step, 1024)
})
const x = (i: number) => padL + (i / Math.max(1, props.points.length - 1)) * (w.value - padL - 6)
const y = (v: number) => h.value - 20 - (v / max.value) * (h.value - 30)
const line = (k: 'up' | 'down') => props.points.map((p, i) => `${i ? 'L' : 'M'}${x(i).toFixed(1)},${y(p[k]).toFixed(1)}`).join('')
const area = (k: 'up' | 'down') => (props.points.length ? `${line(k)}L${x(props.points.length - 1)},${y(0)}L${x(0)},${y(0)}Z` : '')

function onMove(e: MouseEvent) {
  const rect = (e.currentTarget as SVGElement).getBoundingClientRect()
  const px = e.clientX - rect.left
  const i = Math.round(((px - padL) / (w.value - padL - 6)) * (props.points.length - 1))
  hover.value = i >= 0 && i < props.points.length ? i : -1
}
let ro: ResizeObserver
onMounted(() => {
  ro = new ResizeObserver(() => (w.value = wrap.value?.clientWidth ?? 600))
  ro.observe(wrap.value!)
})
onBeforeUnmount(() => ro?.disconnect())
</script>

<style scoped>
.chart {
  position: relative;
  width: 100%;
}
svg {
  display: block;
}
.grid line {
  stroke: var(--border);
  stroke-dasharray: 3 3;
}
.grid text,
.axis {
  font-size: 11px;
  fill: var(--muted);
}
.down-line {
  fill: none;
  stroke: #409eff;
  stroke-width: 1.8;
}
.down-area {
  fill: rgba(64, 158, 255, 0.12);
}
.up-line {
  fill: none;
  stroke: #9b6bff;
  stroke-width: 1.5;
}
.up-area {
  fill: rgba(155, 107, 255, 0.1);
}
.cursor {
  stroke: var(--muted);
  stroke-dasharray: 2 2;
}
.down-dot {
  fill: #409eff;
}
.up-dot {
  fill: #9b6bff;
}
.tip {
  position: absolute;
  top: 8px;
  background: var(--card-bg);
  border: 1px solid var(--border);
  border-radius: 6px;
  padding: 6px 10px;
  font-size: 12px;
  pointer-events: none;
  box-shadow: 0 4px 12px rgba(0, 0, 0, 0.08);
  min-width: 140px;
}
.legend {
  display: flex;
  gap: 14px;
  justify-content: flex-end;
  font-size: 12px;
  color: var(--muted);
}
.sw {
  display: inline-block;
  width: 10px;
  height: 3px;
  border-radius: 2px;
  margin-right: 5px;
  vertical-align: middle;
}
.sw.down {
  background: #409eff;
}
.sw.up {
  background: #9b6bff;
}
</style>
