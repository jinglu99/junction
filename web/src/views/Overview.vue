<template>
  <div class="page">
    <div class="stats">
      <div class="card stat">
        <div class="muted lbl">下载速率</div>
        <div class="val down">{{ fmtSpeed(live.down) }}</div>
        <div class="muted sub">累计 {{ fmtBytes(live.downTotal) }}</div>
      </div>
      <div class="card stat">
        <div class="muted lbl">上传速率</div>
        <div class="val up">{{ fmtSpeed(live.up) }}</div>
        <div class="muted sub">累计 {{ fmtBytes(live.upTotal) }}</div>
      </div>
      <div class="card stat">
        <div class="muted lbl">活动连接</div>
        <div class="val">{{ live.connections.length }}</div>
        <div class="muted sub">已关闭 {{ live.closed.length }}</div>
      </div>
      <div class="card stat">
        <div class="muted lbl">内存占用</div>
        <div class="val">{{ fmtBytes(live.memory) }}</div>
        <div class="muted sub">{{ KERNEL_LABEL[store.kernel.active] }} {{ store.kernel.version }}</div>
      </div>
    </div>

    <div class="card">
      <div class="card-title">实时流量 <span class="muted small">最近 2 分钟</span></div>
      <TrafficChart :points="live.history" />
    </div>

    <div class="two">
      <div class="card">
        <div class="card-title">内核状态</div>
        <div class="kv">
          <span>内核</span>
          <span>{{ KERNEL_LABEL[store.kernel.active] }} {{ store.kernel.version }}<span class="muted">{{ store.kernel.caps.hotReload ? ' · 支持热加载' : ' · 应用配置需重载' }}</span></span>
          <span>运行模式</span>
          <span>{{ ({ rule: '规则', global: '全局', direct: '直连' })[info.mode] }}</span>
          <span>运行时长</span>
          <span>{{ fmtDuration(Date.now() - info.startedAt) }}</span>
          <span>配置版本</span>
          <span>
            #{{ store.appliedRevisionId }}
            <el-tag v-if="store.pending.length" size="small" type="warning" style="margin-left: 6px; cursor: pointer" @click="router.push('/rules')">{{ store.pending.length }} 处修改未应用</el-tag>
          </span>
          <span>透明代理</span>
          <span><el-tag size="small" type="success">TUN 已开启</el-tag> <span class="muted">旁路由 · auto-redirect</span></span>
          <span>端口</span>
          <span class="mono">DNS 53 · mixed 7890</span>
          <span>日志级别</span>
          <span>{{ info.logLevel }}</span>
        </div>
      </div>
      <div class="card">
        <div class="card-title">流量最多的设备</div>
        <div v-for="d in devices" :key="d.ip" class="dev">
          <span class="dname">{{ d.name }}</span>
          <span class="muted mono">{{ d.ip }}</span>
          <div class="bar"><div :style="{ width: `${(d.bytes / (devices[0]?.bytes || 1)) * 100}%` }" /></div>
          <span class="mono">{{ fmtBytes(d.bytes) }}</span>
        </div>
      </div>
      <div class="card">
        <div class="card-title">分组当前选择</div>
        <div v-for="g in mainGroups" :key="g.id" class="gsel">
          <span>{{ g.name }}</span>
          <el-icon class="muted"><Right /></el-icon>
          <span class="mono">{{ g.chain }}</span>
        </div>
        <el-button link type="primary" style="margin-top: 6px" @click="router.push('/proxies')">去切换节点</el-button>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Right } from '@element-plus/icons-vue'
import TrafficChart from '../components/TrafficChart.vue'
import { groupNowName, kernelInfo, live, proxyGroups } from '../api/runtime'
import { KERNEL_LABEL } from '../mock/render'
import { store } from '../stores/config'
import { fmtBytes, fmtDuration, fmtSpeed } from '../utils'

const router = useRouter()
const info = ref(kernelInfo())
const tick = ref(0)
let t: number
onMounted(() => (t = window.setInterval(() => ((info.value = kernelInfo()), tick.value++), 1000)))
onBeforeUnmount(() => window.clearInterval(t))

const devices = computed(() => {
  void tick.value
  const m = new Map<string, { ip: string; name: string; bytes: number }>()
  for (const c of [...live.connections, ...live.closed]) {
    const x = m.get(c.sourceIP) ?? { ip: c.sourceIP, name: c.device, bytes: 0 }
    x.bytes += c.download + c.upload
    m.set(c.sourceIP, x)
  }
  return [...m.values()].sort((a, b) => b.bytes - a.bytes).slice(0, 5)
})

const mainGroups = computed(() => {
  void tick.value
  void store.appliedRevisionId
  return proxyGroups()
    .filter((g) => g.type === 'select' && !g.auto)
    .slice(0, 5)
    .map((g) => {
      const now = g.options.find((o) => o.id === g.now)
      const chain = now?.kind === 'group' ? `${now.name} → ${groupNowName(now.id)}` : (now?.name ?? '—')
      return { id: g.id, name: g.name, chain }
    })
})
</script>

<style scoped>
.stats {
  display: grid;
  grid-template-columns: repeat(4, 1fr);
  gap: 14px;
  margin-bottom: 14px;
}
.stats .card + .card {
  margin-top: 0;
}
.lbl {
  font-size: 13px;
}
.val {
  font-size: 26px;
  font-weight: 600;
  margin: 6px 0 2px;
  font-variant-numeric: tabular-nums;
}
.val.down {
  color: #409eff;
}
.val.up {
  color: #9b6bff;
}
.sub,
.small {
  font-size: 12px;
  font-weight: normal;
}
.two {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 14px;
  margin-top: 14px;
}
.two .card + .card {
  margin-top: 0;
}
.dev {
  white-space: nowrap;
  display: grid;
  grid-template-columns: minmax(110px, auto) 100px 1fr 76px;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  padding: 5px 0;
}
.bar {
  height: 6px;
  border-radius: 3px;
  background: var(--el-fill-color);
  overflow: hidden;
}
.bar > div {
  height: 100%;
  background: #409eff;
  border-radius: 3px;
  transition: width 0.5s;
}
.gsel {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  padding: 5px 0;
}
@media (max-width: 1100px) {
  .two {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 768px) {
  .stats {
    grid-template-columns: repeat(2, 1fr);
  }
  .dev {
    grid-template-columns: 80px 1fr 70px;
  }
  .dev .mono:nth-child(2) {
    display: none;
  }
}
</style>
