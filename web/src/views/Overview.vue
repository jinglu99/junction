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

    <div class="card" data-testid="quick-switches">
      <div class="card-title">快捷开关</div>
      <div class="switches">
        <div class="sw">
          <div class="sw-head">
            <span>运行模式</span>
            <el-radio-group :model-value="mode" size="small" :disabled="!cfg || busy === 'mode'" @change="onMode">
              <el-radio-button v-for="(l, m) in MODE_LABEL" :key="m" :value="m">{{ l }}</el-radio-button>
            </el-radio-group>
          </div>
          <div class="muted small">{{ mode && mode !== 'rule' ? '临时切换：内核重启后恢复为规则' : '按规则分流；全局走代理，直连不走代理' }}</div>
        </div>
        <div class="sw">
          <div class="sw-head">
            <span>TUN 模式</span>
            <el-tooltip :disabled="!tunLock" :content="tunLock">
              <el-switch :model-value="tunOn" :loading="busy === 'tun'" :disabled="!cfg || !!tunLock" aria-label="TUN 模式" @change="onTUN" />
            </el-tooltip>
          </div>
          <div class="muted small">{{ tunHint }}</div>
        </div>
        <div v-if="store.desktop" class="sw">
          <div class="sw-head">
            <span>系统代理</span>
            <el-switch :model-value="desk?.systemProxy ?? false" :loading="busy === 'proxy'" :disabled="!desk" aria-label="系统代理" @change="onProxy" />
          </div>
          <div class="muted small">{{ proxyHint }}</div>
        </div>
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
          <span>运行状态</span>
          <span>
            <el-tag v-if="live.online" size="small" type="success">运行中</el-tag>
            <el-tag v-else size="small" type="danger">无法连接内核</el-tag>
          </span>
          <span>配置版本</span>
          <span>
            #{{ store.appliedRevisionId }}
            <el-tag v-if="store.pending.length" size="small" type="warning" style="margin-left: 6px; cursor: pointer" @click="router.push('/rules')">{{ store.pending.length }} 处修改未应用</el-tag>
          </span>
          <template v-if="cfg">
            <span>代理端口</span>
            <span class="mono">mixed {{ cfg['mixed-port'] }}</span>
            <span>日志级别</span>
            <span>{{ cfg['log-level'] }}</span>
          </template>
        </div>
      </div>
      <div class="card">
        <div class="card-title">流量最多的设备</div>
        <p v-if="!devices.length" class="muted">暂无连接</p>
        <div v-for="d in devices" :key="d.ip" class="dev">
          <span class="dname mono">{{ d.ip }}</span>
          <div class="bar"><div :style="{ width: `${(d.bytes / (devices[0]?.bytes || 1)) * 100}%` }" /></div>
          <span class="mono">{{ fmtBytes(d.bytes) }}</span>
        </div>
      </div>
      <div class="card">
        <div class="card-title">分组当前选择</div>
        <p v-if="!mainGroups.length" class="muted">没有手动选择的分组</p>
        <div v-for="g in mainGroups" :key="g.name" class="gsel">
          <span>{{ g.name }}</span>
          <el-icon class="muted"><Right /></el-icon>
          <span class="mono">{{ g.chain }}</span>
        </div>
        <el-button link type="primary" style="margin-top: 6px" @click="router.push('/proxies')">去切换节点</el-button>
      </div>
    </div>

    <div class="card gt" :class="{ off: traffic && !traffic.supported }">
      <div class="card-title gt-head">
        <span>分组流量 <span class="muted small">{{ rangeNote }}</span></span>
        <el-radio-group v-model="range" size="small" :disabled="traffic && !traffic.supported" @change="loadTraffic">
          <el-radio-button value="today">今天</el-radio-button>
          <el-radio-button value="7d">近 7 天</el-radio-button>
          <el-radio-button value="30d">近 30 天</el-radio-button>
        </el-radio-group>
      </div>
      <p v-if="traffic && !traffic.supported" class="muted">{{ traffic.reason }}</p>
      <template v-else>
        <p v-if="!rows.length" class="muted">{{ traffic ? '这段时间还没有流量' : '加载中…' }}</p>
        <div v-for="r in rows" :key="r.key" class="dev gt-row" data-test="group-traffic-row">
          <span class="gname" :title="r.name">
            {{ r.name }}
            <el-tag v-if="r.removed" size="small" type="info">已删除</el-tag>
          </span>
          <div class="bar"><div :class="{ plain: r.ungrouped }" :style="{ width: `${r.percent}%` }" /></div>
          <el-tooltip :content="`上传 ${fmtBytes(r.upload)} · 下载 ${fmtBytes(r.download)}`" placement="left">
            <span class="mono">{{ fmtBytes(r.bytes) }}</span>
          </el-tooltip>
        </div>
        <p v-if="traffic" class="muted small note">
          合计 {{ fmtBytes(traffic.total.upload + traffic.total.download) }}。一条连接经过几层分组，每层都记一次，所以各分组相加会超过合计；不到 2 秒就结束的连接可能统计不到。
        </p>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import { Right } from '@element-plus/icons-vue'
import TrafficChart from '../components/TrafficChart.vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { getConfigs, getProxies, live, MODE_LABEL, patchConfigs, type KernelConfigs, type KernelMode, type KernelProxy } from '../api/kernel'
import { getDesktop, setSystemProxy, setTUN, tunLockReason, type DesktopStatus } from '../api/server'
import { getGroupTraffic, trafficRows, type GroupTraffic, type TrafficRange } from '../api/traffic'
import { KERNEL_LABEL } from '../mock/render'
import { handleError, refresh, store } from '../stores/config'
import { fmtBytes, fmtSpeed } from '../utils'

const router = useRouter()
const cfg = ref<KernelConfigs>()
const proxies = ref<Record<string, KernelProxy>>({})
const desk = ref<DesktopStatus>()

async function load() {
  if (store.desktop) getDesktop().then((d) => (desk.value = d), () => {})
  try {
    ;[cfg.value, proxies.value] = await Promise.all([getConfigs(), getProxies().then((r) => r.proxies)])
  } catch {
    // 内核暂时不可达时保留上次的数据，状态由实时通道显示
  }
}

const busy = ref('')
async function run(key: string, fn: () => Promise<unknown>, msg: string) {
  busy.value = key
  try {
    await fn()
    ElMessage.success(msg)
  } catch (e) {
    handleError(e)
  } finally {
    busy.value = ''
    await load()
  }
}

const mode = computed(() => cfg.value?.mode.toLowerCase() as KernelMode | undefined)
const onMode = (v: string | number | boolean | undefined) => run('mode', () => patchConfigs({ mode: String(v) as KernelMode }), `已切换为${MODE_LABEL[String(v) as KernelMode]}模式（临时）`)

const tunOn = computed(() => !!cfg.value?.tun?.enable)
const tunLock = computed(() => tunLockReason({ tunSupported: store.tunSupported, pending: store.pending.length, tun: tunOn.value }))
const tunHint = computed(() => {
  if (store.desktop) return '接管本机所有应用的流量，包括不认系统代理的应用'
  if (tunOn.value) return cfg.value?.tun?.['auto-redirect'] ? '透明代理已开启（旁路由 · auto-redirect）' : '透明代理已开启（旁路由）'
  return '透明代理：网关指向这台主机的设备自动走代理'
})
async function onTUN(v: string | number | boolean) {
  const on = v === true
  if (!store.desktop) {
    const text = on
      ? '会生成只改 TUN 的新版本并立即应用，应用时会短暂断网。'
      : '关闭后，网关指向这台主机的设备不再经过代理；会生成新版本并立即应用，应用时会短暂断网。'
    try {
      await ElMessageBox.confirm(text, on ? '开启 TUN' : '关闭 TUN', { type: 'warning', confirmButtonText: on ? '开启' : '关闭', cancelButtonText: '取消' })
    } catch {
      return
    }
  }
  await run('tun', () => setTUN(on), on ? 'TUN 已开启' : 'TUN 已关闭')
  await refresh()
}

const proxyHint = computed(() => {
  const d = desk.value
  if (!d) return '让浏览器等遵循系统代理设置的应用走代理'
  if (d.systemProxy && d.systemProxyPort) return `已指向 127.0.0.1:${d.systemProxyPort}`
  if (d.systemProxy) return '已开启，等内核就绪后生效'
  return '让浏览器等遵循系统代理设置的应用走代理'
})
const onProxy = (v: string | number | boolean) => run('proxy', () => setSystemProxy(v === true), v === true ? '系统代理已开启' : '系统代理已关闭')

const range = ref<TrafficRange>('today')
const traffic = ref<GroupTraffic>()
const rows = computed(() => (traffic.value ? trafficRows(traffic.value) : []))
const rangeNote = computed(() => (traffic.value?.supported && range.value !== 'today' ? `自 ${traffic.value.since} 起` : ''))
async function loadTraffic() {
  try {
    traffic.value = await getGroupTraffic(range.value)
  } catch {
    // 管理服务暂时不可达时保留上次的数据
  }
}

let t: number
let tt: number
onMounted(() => {
  load()
  loadTraffic()
  t = window.setInterval(load, 5000)
  tt = window.setInterval(loadTraffic, 10000)
})
onBeforeUnmount(() => {
  window.clearInterval(t)
  window.clearInterval(tt)
})

const devices = computed(() => {
  const m = new Map<string, { ip: string; bytes: number }>()
  for (const c of [...live.connections, ...live.closed]) {
    const x = m.get(c.sourceIP) ?? { ip: c.sourceIP, bytes: 0 }
    x.bytes += c.download + c.upload
    m.set(c.sourceIP, x)
  }
  return [...m.values()].sort((a, b) => b.bytes - a.bytes).slice(0, 5)
})

const mainGroups = computed(() => {
  const p = proxies.value
  const order = p.GLOBAL?.all ?? []
  return order
    .map((n) => p[n])
    .filter((g): g is KernelProxy => !!g && g.type === 'Selector')
    .slice(0, 5)
    .map((g) => {
      const now = g.now ? p[g.now] : undefined
      const chain = now?.now ? `${now.name} → ${now.now}` : (g.now ?? '—')
      return { name: g.name, chain }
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
.switches {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
  gap: 14px 32px;
}
.sw-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  font-size: 14px;
  margin-bottom: 4px;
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
.gt {
  margin-top: 14px;
}
.gt.off {
  opacity: 0.6;
}
.gt-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  flex-wrap: wrap;
}
.gt-row {
  grid-template-columns: minmax(0, 220px) 1fr 76px;
}
.gname {
  overflow: hidden;
  text-overflow: ellipsis;
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
}
.bar > div.plain {
  background: var(--el-color-info-light-3);
}
.note {
  margin: 8px 0 0;
  white-space: normal;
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
  .gt-row {
    grid-template-columns: minmax(0, 110px) 1fr 70px;
  }
}
</style>
