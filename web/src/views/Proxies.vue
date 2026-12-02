<template>
  <div class="page">
    <div class="page-head">
      <h2>代理</h2>
      <el-radio-group v-model="tab" size="small">
        <el-radio-button value="groups">分组</el-radio-button>
        <el-radio-button value="providers" :disabled="!store.kernel.caps.runtime.providers">订阅</el-radio-button>
      </el-radio-group>
      <span v-if="!store.kernel.caps.runtime.providers" class="muted small">sing-box 下订阅由管理服务拉取，详情请到「配置 › 订阅」查看</span>
      <div class="spacer" />
      <template v-if="tab === 'groups'">
        <el-checkbox v-model="hideAuto" size="small">隐藏自动生成的地区分组</el-checkbox>
        <el-button size="small" @click="expandAll(!allOpen)">{{ allOpen ? '全部收起' : '全部展开' }}</el-button>
      </template>
    </div>

    <template v-if="tab === 'groups'">
      <div v-for="g in shownGroups" :key="g.id" class="card group">
        <div class="ghead" @click="toggleOpen(g.id)">
          <el-icon class="arrow" :class="{ open: open[g.id] }"><ArrowRight /></el-icon>
          <span class="gname">{{ g.name }}</span>
          <el-tag size="small" effect="plain">{{ GROUP_TYPE_LABEL[g.type] }}</el-tag>
          <span class="now">
            <el-icon class="muted"><Right /></el-icon>
            <span>{{ nameOf(g, g.now) }}</span>
            <el-tag v-if="g.fixed" size="small" type="warning" closable @close.stop="unfix(g)">已固定</el-tag>
          </span>
          <span class="muted count hide-mobile">{{ g.options.length }} 个选项</span>
          <div class="spacer" />
          <el-button size="small" text :loading="testing[g.id]" @click.stop="testGroup(g)">
            <el-icon><Lightning /></el-icon><span class="hide-mobile">测速</span>
          </el-button>
        </div>
        <div v-if="!open[g.id]" class="dots">
          <el-tooltip v-for="o in g.options" :key="o.id" :content="`${o.name}${o.delay !== undefined ? ` · ${o.delay ? o.delay + ' ms' : '超时'}` : ''}`" :show-after="300">
            <span class="dot" :class="[delayClass(delayOfOpt(o)), { cur: o.id === g.now }]" />
          </el-tooltip>
        </div>
        <div v-else class="opts">
          <div
            v-for="o in g.options"
            :key="o.id"
            class="opt"
            :class="{ cur: o.id === g.now, clickable: true }"
            @click="choose(g, o.id)"
          >
            <div class="oname">
              <span>{{ o.name }}</span>
              <el-icon v-if="g.fixed === o.id" class="pin"><Lock /></el-icon>
            </div>
            <div class="ometa">
              <span class="muted otype">{{ o.kind === 'node' ? o.type : o.kind === 'group' ? GROUP_TYPE_LABEL[o.type ?? 'select'] : '内置' }}</span>
              <span class="delay mono" :class="delayClass(delayOfOpt(o))" @click.stop="o.kind === 'node' && testOne(o.id)">{{ delayText(delayOfOpt(o)) }}</span>
            </div>
          </div>
        </div>
        <div v-if="open[g.id] && g.type !== 'select'" class="muted hint">自动测速 / 故障转移分组：点击节点可「固定」使用，点标签上的 × 取消固定恢复自动选择</div>
      </div>
    </template>

    <div v-else class="grid-cards">
      <div v-for="p in providers" :key="p.id" class="card prov">
        <div class="phead">
          <span class="gname">{{ p.name }}</span>
          <el-tag size="small" type="info">{{ p.vehicle }}</el-tag>
          <div class="spacer" />
          <span class="muted small">{{ fmtAgo(p.updatedAt) }}更新</span>
        </div>
        <div class="kv">
          <span>节点</span>
          <span>{{ p.count }} 个</span>
          <template v-if="p.userinfo">
            <span>流量</span>
            <span>{{ fmtBytes(p.userinfo.upload + p.userinfo.download) }} / {{ fmtBytes(p.userinfo.total) }}</span>
            <span>到期</span>
            <span>{{ new Date(p.userinfo.expire * 1000).toLocaleDateString() }}</span>
          </template>
        </div>
        <el-progress v-if="p.userinfo" :percentage="Math.round(((p.userinfo.upload + p.userinfo.download) / p.userinfo.total) * 100)" :stroke-width="8" />
        <el-alert v-if="p.lastError" type="warning" :title="p.lastError" :closable="false" show-icon />
        <div class="pact">
          <el-button size="small" :icon="Refresh" :loading="busy === `r${p.id}`" @click="refreshP(p.id, p.name)">立即更新</el-button>
          <el-button size="small" :icon="FirstAidKit" :loading="busy === `h${p.id}`" @click="health(p.id)">健康检查</el-button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus'
import { ArrowRight, FirstAidKit, Lightning, Lock, Refresh, Right } from '@element-plus/icons-vue'
import * as rt from '../api/runtime'
import { refreshSubscription } from '../api'
import { store } from '../stores/config'
import { delayClass, fmtAgo, fmtBytes, GROUP_TYPE_LABEL } from '../utils'

const tab = ref<'groups' | 'providers'>('groups')
const hideAuto = ref(false)
const tick = ref(0)
const groups = computed(() => (tick.value, store.appliedRevisionId, rt.proxyGroups()))
const shownGroups = computed(() => groups.value.filter((g) => !hideAuto.value || !g.auto))
const providers = computed(() => (tick.value, store.appliedRevisionId, rt.proxyProviders()))
const open = reactive<Record<string, boolean>>({})
groups.value.slice(0, 2).forEach((g) => (open[g.id] = true))
const allOpen = computed(() => shownGroups.value.every((g) => open[g.id]))
const toggleOpen = (id: string) => (open[id] = !open[id])
const expandAll = (v: boolean) => shownGroups.value.forEach((g) => (open[g.id] = v))

const nameOf = (g: rt.ProxyGroupView, id?: string) => g.options.find((o) => o.id === id)?.name ?? '—'
function delayOfOpt(o: rt.ProxyGroupView['options'][number]): number | undefined {
  if (o.kind === 'node') return rt.delayOf(o.id)
  if (o.kind === 'builtin') return undefined
  // 分组：取其当前选择的延迟
  const g = groups.value.find((x) => x.id === o.id)
  const cur = g?.options.find((x) => x.id === g.now)
  return cur ? delayOfOpt(cur) : undefined
}
const delayText = (d?: number) => (d === undefined ? '—' : d === 0 ? '超时' : `${d} ms`)

async function choose(g: rt.ProxyGroupView, id: string) {
  if (g.type === 'select') {
    await rt.selectProxy(g.id, id)
    ElMessage.success(`「${g.name}」已切换到 ${nameOf(g, id)}`)
  } else if (g.type === 'url-test' || g.type === 'fallback') {
    await rt.fixProxy(g.id, id)
    ElMessage.success(`「${g.name}」已固定使用 ${nameOf(g, id)}`)
  } else {
    ElMessage.info('负载均衡分组不能手动选择')
  }
  tick.value++
}
async function unfix(g: rt.ProxyGroupView) {
  await rt.fixProxy(g.id, null)
  ElMessage.success(`「${g.name}」已恢复自动选择`)
  tick.value++
}
const testing = reactive<Record<string, boolean>>({})
async function testGroup(g: rt.ProxyGroupView) {
  testing[g.id] = true
  open[g.id] = true
  const names = new Set<string>()
  const collect = (gg: rt.ProxyGroupView, depth = 0) => {
    for (const o of gg.options) {
      if (o.kind === 'node') names.add(o.id)
      else if (o.kind === 'group' && depth < 3) {
        const sub = groups.value.find((x) => x.id === o.id)
        if (sub) collect(sub, depth + 1)
      }
    }
  }
  collect(g)
  await rt.testDelay([...names])
  testing[g.id] = false
  tick.value++
}
async function testOne(name: string) {
  await rt.testDelay([name])
  tick.value++
}

const busy = ref('')
async function refreshP(id: string, name: string) {
  busy.value = `r${id}`
  const r = await refreshSubscription(id)
  busy.value = ''
  tick.value++
  ElMessage({ type: r.ok ? 'success' : 'warning', message: `「${name}」${r.message}` })
}
async function health(id: string) {
  busy.value = `h${id}`
  await rt.healthcheck(id)
  busy.value = ''
  tick.value++
  ElMessage.success('健康检查完成')
}
</script>

<style scoped>
.group {
  padding: 12px 14px;
}
.group + .group {
  margin-top: 10px;
}
.ghead {
  display: flex;
  align-items: center;
  gap: 8px;
  cursor: pointer;
  user-select: none;
}
.ghead .spacer,
.phead .spacer {
  flex: 1;
}
.arrow {
  transition: transform 0.2s;
  color: var(--muted);
}
.arrow.open {
  transform: rotate(90deg);
}
.gname {
  font-weight: 600;
}
.now {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
}
.count,
.small {
  font-size: 12px;
}
.dots {
  display: flex;
  flex-wrap: wrap;
  gap: 5px;
  margin: 10px 0 2px 24px;
}
.dot {
  width: 9px;
  height: 9px;
  border-radius: 50%;
  background: currentColor;
}
.dot.cur {
  outline: 2px solid var(--el-color-primary);
  outline-offset: 1px;
}
.opts {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(170px, 1fr));
  gap: 8px;
  margin-top: 12px;
}
.opt {
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 8px 10px;
  cursor: pointer;
  transition: all 0.15s;
  background: var(--card-bg);
}
.opt:hover {
  border-color: var(--el-color-primary-light-5);
}
.opt.cur {
  border-color: var(--el-color-primary);
  background: var(--el-color-primary-light-9);
}
.oname {
  font-size: 13px;
  font-weight: 500;
  display: flex;
  align-items: center;
  gap: 4px;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}
.pin {
  color: var(--el-color-warning);
}
.ometa {
  display: flex;
  justify-content: space-between;
  margin-top: 4px;
  font-size: 12px;
}
.delay {
  cursor: pointer;
}
.hint {
  font-size: 12px;
  margin-top: 8px;
}
.prov {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.phead {
  display: flex;
  align-items: center;
  gap: 8px;
}
.pact {
  display: flex;
  gap: 8px;
}
</style>
