<template>
  <div class="page narrow">
    <div class="card">
      <div class="card-title">内核</div>
      <div class="kernels">
        <div v-for="k in KERNELS" :key="k" class="kcard" :class="{ active: store.kernel.active === k }">
          <div class="khead">
            <b>{{ KERNEL_LABEL[k] }}</b>
            <span class="muted mono">{{ kernelVersions[k] }}</span>
            <el-tag v-if="store.kernel.active === k" size="small" type="success">运行中</el-tag>
          </div>
          <ul class="kcaps muted">
            <li v-for="c in CAP_TEXT[k]" :key="c">{{ c }}</li>
          </ul>
          <el-button v-if="store.kernel.active !== k" type="primary" plain size="small" :loading="sw.checking && sw.target === k" @click="checkSwitch(k)">切换到 {{ KERNEL_LABEL[k] }}</el-button>
        </div>
      </div>
    </div>

    <el-dialog v-model="sw.visible" :title="`切换到 ${KERNEL_LABEL[sw.target]}`" width="560px" :close-on-click-modal="!sw.running" :show-close="!sw.running">
      <template v-if="sw.issues.length">
        <el-alert type="error" :closable="false" show-icon :title="`当前已应用的配置（版本 #${store.appliedRevisionId}）在 ${KERNEL_LABEL[sw.target]} 下有 ${sw.issues.length} 处不兼容，不能切换`" />
        <div class="issues">
          <div v-for="(e, i) in sw.issues" :key="i" class="issue">
            <span>{{ e.message }}</span>
            <el-button link type="primary" size="small" @click="goFix(e)">去修改</el-button>
          </div>
        </div>
        <p class="muted small">改完并应用后再切换。</p>
      </template>
      <template v-else-if="!sw.done">
        <el-alert type="success" :closable="false" show-icon :title="`兼容性检查通过：版本 #${store.appliedRevisionId} 可以在 ${KERNEL_LABEL[sw.target]} 下运行`" />
        <div class="kv" style="margin-top: 14px">
          <span>切换方式</span><span>写入 kernel.active，s6 重启内核进程</span>
          <span>影响</span><span>所有连接断开，DNS 和透明代理中断几秒</span>
          <template v-if="sw.target === 'singbox'">
            <span>注意</span><span>sing-box 没有订阅 provider、不支持热加载：之后每次应用配置、订阅节点有变化时都会重载内核并短暂断网</span>
          </template>
        </div>
      </template>
      <el-result v-else icon="success" :title="`已切换到 ${KERNEL_LABEL[sw.target]}`" sub-title="分组选择已保留" />
      <template #footer>
        <el-button :disabled="sw.running" @click="sw.visible = false">{{ sw.done || sw.issues.length ? '关闭' : '取消' }}</el-button>
        <el-button v-if="!sw.issues.length && !sw.done" type="danger" :loading="sw.running" @click="doSwitch">切换并重启内核</el-button>
      </template>
    </el-dialog>

    <div class="card">
      <div class="card-title">运行参数</div>
      <el-alert type="info" :closable="false" show-icon title="这里的修改立即生效，但只是临时的" description="通过 PATCH /configs 修改，不写回配置文件，内核重启后恢复为配置文件中的值。需要长期保留请到「配置 › 高级」修改通用设置。" style="margin-bottom: 16px" />
      <el-form label-width="100px">
        <el-form-item label="运行模式">
          <el-radio-group :model-value="info.mode" @change="(v: string | number | boolean | undefined) => patch({ mode: v as 'rule' })">
            <el-radio-button value="rule">规则</el-radio-button>
            <el-radio-button value="global">全局</el-radio-button>
            <el-radio-button value="direct">直连</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item label="日志级别">
          <el-select :model-value="info.logLevel" style="width: 160px" @change="(v: string) => patch({ 'log-level': v as 'info' })">
            <el-option v-for="l in ['debug', 'info', 'warning', 'error', 'silent']" :key="l" :label="l" :value="l" />
          </el-select>
        </el-form-item>
      </el-form>
    </div>

    <div class="card">
      <div class="card-title">维护</div>
      <div class="actions">
        <el-tooltip :disabled="store.kernel.caps.runtime.geoUpdate" content="sing-box 不使用 Geo 数据库，规则集由内核按间隔更新">
          <span><el-button :loading="busy === 'geo'" :icon="Download" :disabled="!store.kernel.caps.runtime.geoUpdate" @click="run('geo', updateGeo, 'GeoIP / GeoSite 数据库已更新')">更新 GeoIP / GeoSite</el-button></span>
        </el-tooltip>
        <el-button :loading="busy === 'fakeip'" @click="run('fakeip', flushFakeIp, 'fake-ip 缓存已清空')">清空 fake-ip 缓存</el-button>
        <el-button :loading="busy === 'dns'" @click="run('dns', flushDns, 'DNS 缓存已清空')">清空 DNS 缓存</el-button>
      </div>
    </div>

    <div v-if="store.kernel.caps.runtime.dnsQuery" class="card">
      <div class="card-title">DNS 查询</div>
      <div class="dns-row">
        <el-input v-model="dnsName" placeholder="域名，例如 www.google.com" style="flex: 1" @keyup.enter="query" />
        <el-select v-model="dnsType" style="width: 90px">
          <el-option label="A" value="A" />
          <el-option label="AAAA" value="AAAA" />
        </el-select>
        <el-button type="primary" plain :loading="busy === 'q'" :disabled="!dnsName.trim()" @click="query">查询</el-button>
      </div>
      <el-table v-if="dnsResult" :data="dnsResult.Answer" size="small" style="margin-top: 10px">
        <el-table-column label="名称" prop="name" />
        <el-table-column label="类型" width="80">
          <template #default="{ row }">{{ row.type === 28 ? 'AAAA' : 'A' }}</template>
        </el-table-column>
        <el-table-column label="TTL" prop="TTL" width="70" />
        <el-table-column label="地址">
          <template #default="{ row }">
            <span class="mono">{{ row.data }}</span>
            <el-tag v-if="row.data.startsWith('198.18.')" size="small" type="info" style="margin-left: 6px">fake-ip</el-tag>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <div class="card">
      <div class="card-title">界面</div>
      <el-form label-width="100px">
        <el-form-item label="主题">
          <el-radio-group :model-value="store.theme" @change="(v: string | number | boolean | undefined) => setTheme(v as 'light')">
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
      <div class="card-title">内核</div>
      <div class="kv">
        <span>版本</span><span>{{ KERNEL_LABEL[store.kernel.active] }} {{ store.kernel.version }}</span>
        <span>运行时长</span><span>{{ fmtDuration(Date.now() - info.startedAt) }}</span>
        <span>升级</span><span class="muted">网页不提供在线升级。修改 docker-compose.yml 中的镜像版本后执行 <span class="mono">docker compose up -d</span> 重建容器。</span>
      </div>
      <el-collapse style="margin-top: 14px">
        <el-collapse-item title="危险操作" name="danger">
          <div class="danger">
            <div>
              <div class="dtitle">重启内核</div>
              <div class="muted small">所有连接会断开，DNS 中断几秒；分组选择会保留，上面的临时运行参数会恢复为配置文件中的值。日常改配置不需要重启。</div>
            </div>
            <el-button type="danger" :loading="live.restarting" @click="restart">重启内核</el-button>
          </div>
        </el-collapse-item>
      </el-collapse>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Download } from '@element-plus/icons-vue'
import { dnsQuery, flushDns, flushFakeIp, kernelInfo, live, patchConfigs, restartKernel, updateGeo } from '../api/runtime'
import { kernelCompat, switchKernel } from '../api'
import { kernelVersions } from '../mock/db'
import { KERNEL_LABEL } from '../mock/render'
import { refresh, setTheme, store } from '../stores/config'
import type { KernelName, ValidationError } from '../types'
import { fmtDuration } from '../utils'

const router = useRouter()
const KERNELS: KernelName[] = ['mihomo', 'singbox']
const CAP_TEXT: Record<KernelName, string[]> = {
  mihomo: ['订阅由内核拉取，更新节点零中断', '应用配置走 API 热加载，不重启', '分组支持手动选择 / 自动测速 / 故障转移 / 负载均衡', '规则集格式：mrs / yaml / text'],
  singbox: ['订阅由管理服务拉取，节点变化时重载', '应用配置走 SIGHUP 重载，会短暂断网', '分组只支持手动选择 / 自动测速', '规则集格式：srs / json'],
}
const sw = reactive({ visible: false, target: 'singbox' as KernelName, checking: false, running: false, done: false, issues: [] as ValidationError[] })
async function checkSwitch(k: KernelName) {
  Object.assign(sw, { target: k, checking: true, done: false, issues: [] })
  await new Promise((r) => setTimeout(r, 400))
  sw.issues = kernelCompat(k)
  sw.checking = false
  sw.visible = true
}
async function doSwitch() {
  sw.running = true
  const issues = await switchKernel(sw.target, restartKernel)
  sw.running = false
  if (issues.length) {
    sw.issues = issues
    return
  }
  sw.done = true
  refresh()
  info.value = kernelInfo()
  ElMessage.success(`已切换到 ${KERNEL_LABEL[sw.target]}`)
}
const PAGE: Record<string, string> = { rule: '/rules', group: '/groups', subscription: '/subscriptions', ruleset: '/rulesets', base: '/advanced', 'raw-mihomo': '/advanced', 'raw-singbox': '/advanced' }
function goFix(e: ValidationError) {
  sw.visible = false
  router.push({ path: PAGE[e.entity], query: e.id ? { focus: e.id } : {} })
}
const info = ref(kernelInfo())
let t: number
onMounted(() => (t = window.setInterval(() => (info.value = kernelInfo()), 1000)))
onBeforeUnmount(() => window.clearInterval(t))

async function patch(body: Parameters<typeof patchConfigs>[0]) {
  await patchConfigs(body)
  info.value = kernelInfo()
  ElMessage.success('已生效（临时）')
}
const busy = ref('')
async function run(key: string, fn: () => Promise<void>, msg: string) {
  busy.value = key
  await fn()
  busy.value = ''
  ElMessage.success(msg)
}
const dnsName = ref('www.google.com')
const dnsType = ref('A')
const dnsResult = ref<Awaited<ReturnType<typeof dnsQuery>> | null>(null)
async function query() {
  busy.value = 'q'
  dnsResult.value = await dnsQuery(dnsName.value.trim(), dnsType.value)
  busy.value = ''
}
async function restart() {
  await ElMessageBox.confirm('重启后所有连接都会断开，确定继续？', '重启内核', { type: 'warning', confirmButtonText: '继续' })
  await ElMessageBox.prompt('请输入「重启」确认', '二次确认', { inputPattern: /^重启$/, inputErrorMessage: '请输入「重启」', confirmButtonText: '重启内核', confirmButtonClass: 'el-button--danger' })
  await restartKernel()
  info.value = kernelInfo()
  ElMessage.success('内核已重启')
}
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
}
.kcaps {
  margin: 0;
  padding-left: 18px;
  font-size: 12.5px;
  line-height: 1.7;
}
.issues {
  margin: 12px 0 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.issue {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13px;
  justify-content: space-between;
}
@media (max-width: 768px) {
  .kernels {
    grid-template-columns: 1fr;
  }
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
.danger {
  display: flex;
  align-items: center;
  gap: 16px;
}
.dtitle {
  font-weight: 600;
  margin-bottom: 4px;
}
.small {
  font-size: 12.5px;
}
</style>
