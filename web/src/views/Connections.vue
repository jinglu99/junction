<template>
  <div class="page">
    <div class="page-head">
      <el-radio-group v-model="tab" size="small">
        <el-radio-button value="active">活动 {{ live.connections.length }}</el-radio-button>
        <el-radio-button value="closed">已关闭 {{ live.closed.length }}</el-radio-button>
      </el-radio-group>
      <el-input v-model="q" size="small" placeholder="搜索主机、规则、链路、进程" clearable :prefix-icon="Search" style="width: 220px" />
      <el-select v-model="device" size="small" placeholder="全部设备" clearable style="width: 150px">
        <el-option v-for="ip in devices" :key="ip" :label="ip" :value="ip" />
      </el-select>
      <el-select v-model="group" size="small" placeholder="全部链路" clearable style="width: 140px">
        <el-option v-for="g in chainGroups" :key="g" :label="g" :value="g" />
      </el-select>
      <div class="spacer" />
      <span class="muted small hide-mobile">↓ {{ fmtSpeed(totalDown) }} ↑ {{ fmtSpeed(totalUp) }}</span>
      <el-button size="small" :type="paused ? 'warning' : ''" :icon="paused ? VideoPlay : VideoPause" @click="togglePause">{{ paused ? '继续' : '暂停' }}</el-button>
      <el-popconfirm v-if="tab === 'active'" title="断开全部活动连接？" confirm-button-text="断开" @confirm="closeAll">
        <template #reference><el-button size="small" type="danger" plain :icon="CircleClose">全部断开</el-button></template>
      </el-popconfirm>
    </div>

    <div class="card table-card">
      <el-table :data="rows" size="small" height="calc(100vh - 200px)" row-key="id" :default-sort="{ prop: 'downSpeed', order: 'descending' }" @row-click="(r: Connection) => (detail = r)">
        <el-table-column label="主机" prop="host" :min-width="isMobile ? 120 : 220" sortable show-overflow-tooltip>
          <template #default="{ row }">
            <span class="mono">{{ row.host }}:{{ row.port }}</span>
          </template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="类型" prop="network" width="62">
          <template #default="{ row }"><span class="muted">{{ row.network.toUpperCase() }}</span></template>
        </el-table-column>
        <el-table-column label="来源" prop="sourceIP" class-name="col-source" :width="isMobile ? 100 : 128" sortable show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.sourceIP || '—' }}</span></template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="规则" min-width="190" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="mono">{{ row.rule }}</span><span v-if="row.rulePayload" class="muted mono">({{ row.rulePayload }})</span>
          </template>
        </el-table-column>
        <el-table-column label="链路" :min-width="isMobile ? 100 : 200" show-overflow-tooltip>
          <template #default="{ row }">
            <span class="chain">{{ [...row.chains].reverse().join(' → ') }}</span>
          </template>
        </el-table-column>
        <el-table-column v-if="tab === 'active' && !isMobile" label="↓ 速率" prop="downSpeed" width="100" align="right" sortable>
          <template #default="{ row }"><span class="mono">{{ fmtSpeed(row.downSpeed) }}</span></template>
        </el-table-column>
        <el-table-column v-if="tab === 'active' && !isMobile" label="↑ 速率" prop="upSpeed" width="96" align="right" sortable>
          <template #default="{ row }"><span class="mono">{{ fmtSpeed(row.upSpeed) }}</span></template>
        </el-table-column>
        <el-table-column v-if="tab === 'closed' || !isMobile" label="下载" prop="download" :width="isMobile ? 80 : 86" align="right" sortable>
          <template #default="{ row }"><span class="mono">{{ fmtBytes(row.download) }}</span></template>
        </el-table-column>
        <el-table-column v-if="!isMobile" label="上传" prop="upload" width="80" align="right" sortable>
          <template #default="{ row }"><span class="mono">{{ fmtBytes(row.upload) }}</span></template>
        </el-table-column>
        <el-table-column v-if="tab === 'closed' || !isMobile" label="时长" prop="start" :width="isMobile ? 64 : 84" sortable :sort-method="(a: Connection, b: Connection) => b.start - a.start">
          <template #default="{ row }"><span class="mono muted">{{ fmtDuration((row.closedAt ?? now) - row.start) }}</span></template>
        </el-table-column>
        <el-table-column v-if="tab === 'active'" :width="isMobile ? 44 : 52" fixed="right">
          <template #default="{ row }">
            <el-tooltip content="断开">
              <el-button link type="danger" :icon="Close" @click.stop="close(row)" />
            </el-tooltip>
          </template>
        </el-table-column>
      </el-table>
    </div>

    <el-drawer :model-value="!!detail" title="连接详情" size="420px" @close="detail = null">
      <div v-if="detail" class="kv detail">
        <span>主机</span><span class="mono">{{ detail.host }}:{{ detail.port }}</span>
        <span>网络</span><span>{{ detail.network.toUpperCase() }}</span>
        <span>来源</span><span class="mono">{{ detail.sourceIP }}</span>
        <template v-if="detail.process"><span>进程</span><span>{{ detail.process }}</span></template>
        <template v-if="!detail.closedAt">
          <span>下载速率</span><span class="mono">{{ fmtSpeed(detail.downSpeed) }}</span>
          <span>上传速率</span><span class="mono">{{ fmtSpeed(detail.upSpeed) }}</span>
        </template>
        <span>规则</span><span class="mono">{{ detail.rule }}{{ detail.rulePayload ? `(${detail.rulePayload})` : '' }}</span>
        <span>链路</span><span>{{ [...detail.chains].reverse().join(' → ') }}</span>
        <span>下载</span><span class="mono">{{ fmtBytes(detail.download) }}</span>
        <span>上传</span><span class="mono">{{ fmtBytes(detail.upload) }}</span>
        <span>开始</span><span>{{ new Date(detail.start).toLocaleTimeString() }}</span>
        <template v-if="detail.closedAt"><span>结束</span><span>{{ new Date(detail.closedAt).toLocaleTimeString() }}</span></template>
      </div>
      <el-button v-if="detail && !detail.closedAt" type="danger" plain style="margin-top: 20px" @click="close(detail!)">断开此连接</el-button>
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleClose, Close, Search, VideoPause, VideoPlay } from '@element-plus/icons-vue'
import { closeAllConnections, closeConnection, live, type Connection } from '../api/kernel'
import { handleError } from '../stores/config'
import { fmtBytes, fmtDuration, fmtSpeed } from '../utils'

defineOptions({ name: 'Connections' })

// 手机宽度（≤ 768px）下只留主机、来源、链路和时长（活动连接是断开按钮），速率、类型、规则在详情里看；
// 次要列用 v-if 不渲染（只用样式隐藏会让列宽表和单元格错位）
const isMobile = ref(window.innerWidth < 768)
const onResize = () => (isMobile.value = window.innerWidth < 768)

const tab = ref<'active' | 'closed'>('active')
const q = ref('')
const device = ref('')
const group = ref('')
const paused = ref(false)
const frozen = ref<{ active: Connection[]; closed: Connection[] } | null>(null)
const detail = ref<Connection | null>(null)
const now = ref(Date.now())
let t: number
onMounted(() => {
  t = window.setInterval(() => (now.value = Date.now()), 1000)
  window.addEventListener('resize', onResize)
})
onBeforeUnmount(() => {
  window.clearInterval(t)
  window.removeEventListener('resize', onResize)
})

function togglePause() {
  paused.value = !paused.value
  frozen.value = paused.value ? { active: live.connections.map((c) => ({ ...c })), closed: live.closed.map((c) => ({ ...c })) } : null
}
const source = computed(() => (frozen.value ? frozen.value[tab.value] : tab.value === 'active' ? live.connections : live.closed))
const devices = computed(() => [...new Set([...live.connections, ...live.closed].map((c) => c.sourceIP))].sort())
const chainGroups = computed(() => [...new Set([...live.connections, ...live.closed].map((c) => c.chains[c.chains.length - 1]).filter(Boolean))])
const rows = computed(() => {
  const s = q.value.trim().toLowerCase()
  return source.value.filter((c) => {
    if (device.value && c.sourceIP !== device.value) return false
    if (group.value && !c.chains.includes(group.value)) return false
    if (!s) return true
    return [c.host, c.rule, c.rulePayload, c.chains.join(' '), c.process ?? '', c.sourceIP].some((x) => x.toLowerCase().includes(s))
  })
})
const totalDown = computed(() => live.connections.reduce((a, c) => a + c.downSpeed, 0))
const totalUp = computed(() => live.connections.reduce((a, c) => a + c.upSpeed, 0))

async function close(c: Connection) {
  try {
    await closeConnection(c.id)
    if (detail.value?.id === c.id) detail.value = null
    ElMessage.success(`已断开 ${c.host}`)
  } catch (e) {
    handleError(e)
  }
}
async function closeAll() {
  const n = live.connections.length
  try {
    await closeAllConnections()
    ElMessage.success(`已断开 ${n} 条连接`)
  } catch (e) {
    handleError(e)
  }
}
</script>

<style scoped>
.small {
  font-size: 12px;
}
.table-card {
  padding: 4px;
}
.chain {
  font-size: 12.5px;
}
.detail {
  font-size: 13.5px;
  gap: 10px 16px;
}
</style>
