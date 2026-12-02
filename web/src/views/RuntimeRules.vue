<template>
  <div class="page">
    <div class="page-head">
      <el-radio-group v-model="tab" size="small">
        <el-radio-button value="rules">规则 {{ rules.length }}</el-radio-button>
        <el-radio-button value="sets">规则集 {{ sets.length }}</el-radio-button>
      </el-radio-group>
      <el-input v-if="tab === 'rules'" v-model="q" size="small" placeholder="搜索" clearable :prefix-icon="Search" style="width: 220px" />
      <span class="desc">内核当前生效的规则（版本 #{{ store.appliedRevisionId }}），只读；要修改请到「配置 › 规则」</span>
    </div>

    <div v-if="tab === 'rules'" class="card">
      <el-table :data="shown" size="small">
        <el-table-column label="#" width="56">
          <template #default="{ row }"><span class="muted">{{ row.index + 1 }}</span></template>
        </el-table-column>
        <el-table-column label="类型" width="160">
          <template #default="{ row }"><span class="mono">{{ row.type }}</span></template>
        </el-table-column>
        <el-table-column label="内容" min-width="200">
          <template #default="{ row }"><span class="mono">{{ row.payload || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="目标" width="150" prop="proxy" />
        <el-table-column label="命中次数" width="110" align="right">
          <template #default="{ row }"><span class="mono">{{ row.hits.toLocaleString() }}</span></template>
        </el-table-column>
      </el-table>
    </div>

    <div v-else class="card">
      <el-table :data="sets" size="small">
        <el-table-column label="名称" min-width="180">
          <template #default="{ row }"><span class="mono">{{ row.name }}</span></template>
        </el-table-column>
        <el-table-column label="behavior" width="110" prop="behavior" />
        <el-table-column label="格式" width="80" prop="format" />
        <el-table-column label="条目" width="100" align="right">
          <template #default="{ row }">{{ row.entries.toLocaleString() }}</template>
        </el-table-column>
        <el-table-column label="更新时间" width="130">
          <template #default="{ row }"><span class="muted">{{ fmtAgo(row.updatedAt) }}</span></template>
        </el-table-column>
        <el-table-column width="100">
          <template #default="{ row }">
            <el-button link type="primary" :loading="busy === row.id" @click="refresh(row.id, row.name)">立即更新</el-button>
          </template>
        </el-table-column>
      </el-table>
      <el-button style="margin-top: 12px" :loading="busy === 'all'" @click="refreshAll">全部更新</el-button>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { Search } from '@element-plus/icons-vue'
import { runtimeRules, runtimeRuleSets } from '../api/runtime'
import { refreshRuleSet } from '../api'
import { store } from '../stores/config'
import { fmtAgo } from '../utils'

const tab = ref<'rules' | 'sets'>('rules')
const q = ref('')
const tick = ref(0)
let t: number
onMounted(() => (t = window.setInterval(() => tick.value++, 3000)))
onBeforeUnmount(() => window.clearInterval(t))
const rules = computed(() => (tick.value, store.appliedRevisionId, runtimeRules()))
const sets = computed(() => (tick.value, store.appliedRevisionId, runtimeRuleSets()))
const shown = computed(() => {
  const s = q.value.trim().toLowerCase()
  return s ? rules.value.filter((r) => [r.type, r.payload, r.proxy].some((x) => x.toLowerCase().includes(s))) : rules.value
})
const busy = ref('')
async function refresh(id: string, name: string) {
  busy.value = id
  await refreshRuleSet(id)
  busy.value = ''
  tick.value++
  ElMessage.success(`「${name}」已更新`)
}
async function refreshAll() {
  busy.value = 'all'
  await Promise.all(sets.value.map((s) => refreshRuleSet(s.id)))
  busy.value = ''
  tick.value++
  ElMessage.success('全部规则集已更新')
}
</script>
