<template>
  <div class="page narrow">
    <el-alert v-if="error" type="warning" :closable="false" show-icon :title="error" style="margin-bottom: 14px" />

    <div class="card">
      <div class="card-title">内核</div>
      <div class="kernels">
        <div v-for="k in KERNELS" :key="k" class="kcard" :class="{ active: store.kernel.active === k }">
          <div class="khead">
            <b>{{ KERNEL_LABEL[k] }}</b>
            <span v-if="store.kernel.active === k" class="muted mono">{{ store.kernel.version }}</span>
            <el-tag v-if="store.kernel.active === k" size="small" type="success">运行中</el-tag>
            <el-tag v-else size="small" type="info">未接入</el-tag>
          </div>
          <ul class="kcaps muted">
            <li v-for="c in CAP_TEXT[k]" :key="c">{{ c }}</li>
          </ul>
          <el-tooltip v-if="store.kernel.active !== k" content="sing-box 适配器将在 M6 接入，届时可以在这里切换内核">
            <span><el-button type="primary" plain size="small" disabled>切换到 {{ KERNEL_LABEL[k] }}</el-button></span>
          </el-tooltip>
        </div>
      </div>
    </div>

    <div class="card">
      <div class="card-title">内核更新</div>
      <p class="muted small gap">在线更新到新版本、回滚到已安装的版本和更新历史将在 M4 接入。</p>
      <el-tooltip content="内核在线更新将在 M4 接入">
        <span><el-button :icon="Download" disabled>检查更新</el-button></span>
      </el-tooltip>
    </div>

    <div class="card">
      <div class="card-title">运行参数</div>
      <el-alert type="info" :closable="false" show-icon title="这里的修改立即生效，但只是临时的" description="不写回配置文件，内核重启后恢复为配置里的值。需要长期保留请到「配置 › 高级」修改通用设置。" style="margin-bottom: 16px" />
      <el-form label-width="100px">
        <el-form-item label="运行模式">
          <el-radio-group :model-value="mode" :disabled="!cfg" @change="onMode">
            <el-radio-button v-for="(l, m) in MODE_LABEL" :key="m" :value="m">{{ l }}</el-radio-button>
          </el-radio-group>
          <el-tag v-if="mode && mode !== 'rule'" size="small" type="warning" class="temp">临时：配置里是规则</el-tag>
        </el-form-item>
        <el-form-item label="日志级别">
          <el-select :model-value="cfg?.['log-level']" :disabled="!cfg" style="width: 160px" @change="onLevel">
            <el-option v-for="l in LOG_LEVELS" :key="l" :label="l" :value="l" />
          </el-select>
          <el-tag v-if="tempLevel" size="small" type="warning" class="temp">临时：配置里是 {{ appliedLevel }}</el-tag>
        </el-form-item>
      </el-form>
    </div>

    <div class="card">
      <div class="card-title">维护</div>
      <div class="actions">
        <el-tooltip :disabled="store.kernel.caps.runtime.geoUpdate" content="sing-box 不使用 Geo 数据库，规则集由内核按间隔更新">
          <span>
            <el-button :loading="busy === 'geo'" :icon="Download" :disabled="!store.kernel.caps.runtime.geoUpdate || !cfg" @click="run('geo', updateGeo, 'GeoIP / GeoSite 数据库已更新')">
              更新 GeoIP / GeoSite
            </el-button>
          </span>
        </el-tooltip>
        <el-tooltip :disabled="fakeIP" :content="`当前 DNS 模式是 ${applied?.baseSettings.dns.mode ?? 'redir-host'}，没有 fake-ip 缓存；要启用请到「配置 › 高级」修改 DNS 模式`">
          <span>
            <el-button :loading="busy === 'fakeip'" :disabled="!fakeIP || !cfg" @click="run('fakeip', flushFakeIP, 'fake-ip 缓存已清空')">清空 fake-ip 缓存</el-button>
          </span>
        </el-tooltip>
        <el-button :loading="busy === 'dns'" :disabled="!cfg" @click="run('dns', flushDNS, 'DNS 缓存已清空')">清空 DNS 缓存</el-button>
      </div>
      <p class="muted small gap">更新 Geo 数据库要从网络下载（约 10 MB），可能要等一两分钟；下载失败时可以在「配置 › 高级」的原始覆盖里配置 geox-url 镜像。</p>
    </div>

    <div class="card">
      <div class="card-title">DNS 查询</div>
      <div class="dns-row">
        <el-input v-model="dnsName" placeholder="域名，例如 www.google.com" class="dns-input" :disabled="!cfg" @keyup.enter="query" />
        <el-select v-model="dnsType" style="width: 100px">
          <el-option v-for="t in DNS_TYPES" :key="t" :label="t" :value="t" />
        </el-select>
        <el-button type="primary" plain :loading="busy === 'q'" :disabled="!cfg || !dnsName.trim()" @click="query">查询</el-button>
      </div>
      <el-alert v-if="dnsError" type="error" :closable="false" show-icon :title="dnsError" style="margin-top: 10px" />
      <el-table v-if="dnsResult" :data="dnsResult.Answer ?? []" size="small" style="margin-top: 10px">
        <el-table-column v-if="!isMobile" label="名称" min-width="150" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column label="类型" width="84">
          <template #default="{ row }">{{ rrTypeName(row.type) }}</template>
        </el-table-column>
        <el-table-column label="TTL" width="80">
          <template #default="{ row }"><span class="mono">{{ row.TTL }}</span></template>
        </el-table-column>
        <el-table-column label="地址" min-width="150">
          <template #default="{ row }">
            <span class="mono">{{ row.data }}</span>
            <el-tag v-if="isFake(row.data)" size="small" type="info" style="margin-left: 6px">fake-ip</el-tag>
          </template>
        </el-table-column>
      </el-table>
      <p v-if="dnsResult && !dnsError && !dnsResult.Answer?.length" class="muted small gap">没有 {{ dnsType }} 记录</p>
    </div>

    <div class="card">
      <div class="card-title">界面</div>
      <el-form label-width="100px">
        <el-form-item label="主题">
          <el-radio-group :model-value="store.theme" @change="onTheme">
            <el-radio-button value="light">浅色</el-radio-button>
            <el-radio-button value="dark">深色</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="语言">
          <el-radio-group model-value="zh">
            <el-radio-button value="zh">中文</el-radio-button>
            <el-radio-button value="en" disabled>English（规划中）</el-radio-button>
          </el-radio-group>
        </el-form-item>
      </el-form>
    </div>

    <div class="card">
      <div class="card-title">内核信息</div>
      <div class="kv">
        <span>版本</span>
        <span>{{ KERNEL_LABEL[store.kernel.active] }} {{ store.kernel.version || '—' }}</span>
        <span>运行状态</span>
        <span>
          <el-tag v-if="store.kernel.running" size="small" type="success">运行中</el-tag>
          <el-tag v-else size="small" type="danger">连不上内核 API</el-tag>
        </span>
        <span>配置版本</span>
        <span>#{{ store.appliedRevisionId }}</span>
      </div>
      <el-collapse style="margin-top: 14px">
        <el-collapse-item title="危险操作" name="danger">
          <div class="danger">
            <div>
              <div class="dtitle">重启内核</div>
              <div class="muted small">所有连接会断开，DNS 和透明代理中断几秒；分组选择会保留，上面的临时运行参数会恢复为配置里的值。日常改配置不需要重启。</div>
            </div>
            <el-button type="danger" :loading="restarting" :disabled="!cfg" @click="restart">{{ restarting ? '正在重启' : '重启内核' }}</el-button>
          </div>
        </el-collapse-item>
      </el-collapse>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Download } from '@element-plus/icons-vue'
import * as api from '../api/server'
import {
  dnsQuery,
  dnsStatusText,
  flushDNS,
  flushFakeIP,
  getConfigs,
  inIPv4Range,
  MODE_LABEL,
  patchConfigs,
  restartKernel,
  rrTypeName,
  updateGeo,
  waitKernel,
  type DNSResponse,
  type KernelConfigs,
  type KernelMode,
} from '../api/kernel'
import { KERNEL_LABEL } from '../mock/render'
import { handleError, setTheme, store } from '../stores/config'
import type { KernelName, Snapshot } from '../types'

const KERNELS: KernelName[] = ['mihomo', 'singbox']
const CAP_TEXT: Record<KernelName, string[]> = {
  mihomo: ['订阅由内核拉取，更新节点零中断', '应用配置走 API 热加载，不重启', '分组支持手动选择 / 自动测速 / 故障转移 / 负载均衡', '规则集格式：mrs / yaml / text'],
  singbox: ['订阅由管理服务拉取，节点变化时重载', '应用配置走 SIGHUP 重载，会短暂断网', '分组只支持手动选择 / 自动测速', '规则集格式：srs / json'],
}
const LOG_LEVELS = ['debug', 'info', 'warning', 'error', 'silent']
const DNS_TYPES = ['A', 'AAAA', 'CNAME', 'MX', 'TXT', 'HTTPS']

const cfg = ref<KernelConfigs>()
const applied = ref<Snapshot | null>(null)
const error = ref('')
let inFlight = false
const restarting = ref(false)

async function appliedOrNull(): Promise<Snapshot | null> {
  try {
    return (await api.getApplied()).snapshot
  } catch (e) {
    if (e instanceof api.ApiError && e.status === 404) return null
    throw e
  }
}

/** 读内核当前的运行参数和已应用的配置（用来标出哪些是临时的）；内核暂时不可达时保留上次的数据并提示，重启期间不读。 */
async function load() {
  if (inFlight || restarting.value) return
  inFlight = true
  try {
    const [c, a] = await Promise.all([getConfigs(), appliedOrNull()])
    cfg.value = c
    applied.value = a
    error.value = ''
  } catch (e) {
    error.value = e instanceof api.ApiError ? e.message : String(e)
  } finally {
    inFlight = false
  }
}

const mode = computed<KernelMode | undefined>(() => (cfg.value ? (cfg.value.mode.toLowerCase() as KernelMode) : undefined))
const appliedLevel = computed(() => applied.value?.baseSettings.logLevel)
const tempLevel = computed(() => !!cfg.value && !!appliedLevel.value && cfg.value['log-level'] !== appliedLevel.value)
const fakeIP = computed(() => applied.value?.baseSettings.dns.mode === 'fake-ip')
const fakeRange = computed(() => applied.value?.baseSettings.dns.fakeIpRange || '198.18.0.1/16')
const isFake = (ip: string) => fakeIP.value && inIPv4Range(ip, fakeRange.value)

async function patch(body: { mode?: KernelMode; 'log-level'?: string }) {
  try {
    await patchConfigs(body)
    await load()
    ElMessage.success('已生效（临时）')
  } catch (e) {
    handleError(e)
  }
}
const onMode = (v: string | number | boolean | undefined) => patch({ mode: String(v) as KernelMode })
const onLevel = (v: string | number | boolean | undefined) => patch({ 'log-level': String(v) })
const onTheme = (v: string | number | boolean | undefined) => setTheme(v === 'dark' ? 'dark' : 'light')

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
  }
}

const dnsName = ref('')
const dnsType = ref('A')
const dnsResult = ref<DNSResponse | null>(null)
const dnsError = ref('')
async function query() {
  const name = dnsName.value.trim()
  if (!name) return
  busy.value = 'q'
  dnsError.value = ''
  try {
    dnsResult.value = await dnsQuery(name, dnsType.value)
    dnsError.value = dnsStatusText(dnsResult.value.Status)
  } catch (e) {
    // 内核查询失败时带上原因（例如上游不通）
    dnsResult.value = null
    dnsError.value = `查询失败：${e instanceof api.ApiError ? e.message : String(e)}`
  } finally {
    busy.value = ''
  }
}

async function restart() {
  try {
    await ElMessageBox.confirm('重启后所有连接都会断开，DNS 和透明代理中断几秒；分组选择会保留。确定继续？', '重启内核', { type: 'warning', confirmButtonText: '继续', cancelButtonText: '取消' })
    await ElMessageBox.prompt('这是危险操作，请输入「重启」确认', '二次确认', { inputPattern: /^重启$/, inputErrorMessage: '请输入「重启」', confirmButtonText: '重启内核', confirmButtonClass: 'el-button--danger' })
  } catch {
    return
  }
  restarting.value = true
  try {
    await restartKernel()
    if (!(await waitKernel(getConfigs))) {
      ElMessage.error('内核重启后 30 秒内没有恢复：请到服务器上查看内核服务的状态')
      return
    }
    ElMessage.success('内核已重启')
  } catch (e) {
    handleError(e)
  } finally {
    restarting.value = false
  }
  await load()
}

// 手机宽度（≤ 768px）下 DNS 结果不显示“名称”一列，类型、TTL 和地址不用横向滚动
const isMobile = ref(window.innerWidth < 768)
const onResize = () => (isMobile.value = window.innerWidth < 768)

let timer: number
onMounted(() => {
  load()
  timer = window.setInterval(load, 5000)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  window.clearInterval(timer)
  window.removeEventListener('resize', onResize)
})
</script>

<style scoped>
.narrow {
  max-width: 860px;
}
.kernels {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.kcard {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
  align-items: flex-start;
}
.kcard.active {
  border-color: var(--el-color-success);
  background: var(--el-color-success-light-9);
}
.khead {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.kcaps {
  margin: 0;
  padding-left: 18px;
  font-size: 12.5px;
  line-height: 1.7;
}
.small {
  font-size: 12.5px;
}
.gap {
  margin: 0 0 12px;
}
.temp {
  margin-left: 10px;
}
.actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}
.dns-row {
  display: flex;
  gap: 8px;
}
.dns-input {
  flex: 1;
  min-width: 0;
}
.danger {
  display: flex;
  align-items: center;
  gap: 16px;
}
.dtitle {
  font-weight: 600;
  margin-bottom: 4px;
}
@media (max-width: 768px) {
  .kernels {
    grid-template-columns: 1fr;
  }
  .temp {
    margin-left: 0;
    margin-top: 6px;
  }
  .dns-row {
    flex-wrap: wrap;
  }
  .dns-input {
    flex-basis: 100%;
  }
  .danger {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
