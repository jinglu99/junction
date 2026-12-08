<template>
  <div class="page">
    <div class="page-head">
      <h2>高级</h2>
      <span class="desc">通用设置对两个内核都生效；原始覆盖只作用于对应内核。订阅、分组、规则集、规则只能在各自页面编辑</span>
    </div>

    <div class="cols">
      <div>
        <div class="card">
          <div class="card-title">
            通用设置
            <el-tag v-if="settingsDirty" size="small" type="warning">已修改，未保存</el-tag>
            <div style="flex: 1" />
            <el-button size="small" :disabled="!settingsDirty" @click="resetSettings">还原</el-button>
            <el-button size="small" type="primary" :disabled="!settingsDirty || !!dnsErrors.length" @click="saveSettings">保存</el-button>
          </div>
          <el-alert v-if="tunChanged" type="warning" :closable="false" show-icon title="TUN 设置有变化：应用时内核会重建网卡和路由，透明代理设备会短暂断网" style="margin-bottom: 12px" />
          <el-form label-width="120px" size="default" class="form">
            <div class="sec">入站</div>
            <el-form-item label="代理端口">
              <el-input-number v-model="form.mixedPort" :min="1" :max="65535" controls-position="right" />
              <span class="muted unit">HTTP + SOCKS 混合端口</span>
            </el-form-item>
            <el-form-item label="允许局域网">
              <el-switch v-model="form.allowLan" />
            </el-form-item>
            <el-form-item label="日志级别">
              <el-select v-model="form.logLevel" style="width: 140px">
                <el-option v-for="l in ['debug', 'info', 'warning', 'error', 'silent']" :key="l" :label="l" :value="l" />
              </el-select>
            </el-form-item>
            <el-form-item label="IPv6">
              <el-switch v-model="form.ipv6" />
              <span class="muted unit">关闭时 DNS 不返回 AAAA</span>
            </el-form-item>
            <el-form-item label="协议嗅探">
              <el-switch v-model="form.sniff" />
            </el-form-item>

            <div class="sec">DNS</div>
            <el-form-item label="监听">
              <el-input v-model="form.dns.listen" class="mono" style="width: 200px" />
              <span class="muted unit">设备把 DNS 指向这里</span>
            </el-form-item>
            <el-form-item label="模式">
              <el-radio-group v-model="form.dns.mode">
                <el-radio-button value="fake-ip">fake-ip</el-radio-button>
                <el-radio-button value="redir-host">redir-host</el-radio-button>
              </el-radio-group>
            </el-form-item>
            <el-form-item v-if="form.dns.mode === 'fake-ip'" label="fake-ip 网段">
              <el-input v-model="form.dns.fakeIpRange" class="mono" style="width: 200px" />
            </el-form-item>
            <el-form-item label="防 DNS 泄漏">
              <el-switch v-model="form.dns.preventLeak" />
              <div class="muted tip">开启后，非国内域名的查询经代理发往默认 DNS（境外 DoH），运营商和国内 DNS 看不到你访问了哪些境外网站</div>
            </el-form-item>
            <el-form-item label="默认 DNS">
              <el-select v-model="form.dns.nameservers" multiple filterable allow-create default-first-option placeholder="输入后回车，例如 https://1.1.1.1/dns-query" style="width: 100%" />
              <div class="muted tip">国内域名以外的查询用它，建议填境外 DoH</div>
            </el-form-item>
            <el-form-item label="国内域名判定">
              <el-select v-model="form.dns.domestic.ruleSets" multiple placeholder="选择规则集" style="width: 100%">
                <el-option v-for="r in domainRuleSets" :key="r.name" :label="r.name" :value="r.name" />
              </el-select>
              <div class="muted tip">命中这些规则集的域名算国内域名；列表来自「规则集」页里的域名类规则集</div>
            </el-form-item>
            <el-form-item label="国内 DNS">
              <el-select v-model="form.dns.domestic.nameservers" multiple filterable allow-create default-first-option placeholder="例如 https://dns.alidns.com/dns-query" style="width: 100%" />
              <div class="muted tip">国内域名用它，直连查询，CDN 能分配到就近节点</div>
            </el-form-item>
            <el-form-item v-if="form.dns.mode === 'fake-ip'" label="国内返回真实 IP">
              <el-switch v-model="form.dns.domestic.realIp" />
              <div class="muted tip">开启后国内域名直接返回真实 IP，不分配 198.18.x.x 假 IP；国内 App、游戏、P2P 兼容性更好，内核重启后也不受影响</div>
            </el-form-item>
            <el-form-item label="基础 DNS">
              <el-select v-model="form.dns.bootstrapNameservers" multiple filterable allow-create default-first-option placeholder="填 IP（例如 223.5.5.5），或 system 跟随系统 DNS" style="width: 100%" />
              <div class="muted tip">只用来解析代理节点服务器和上面 DoH 地址自身的域名；填 IP，或填 system 跟随系统（例如在公司网络里解析内网域名的代理服务器）</div>
            </el-form-item>
            <el-form-item v-if="form.dns.mode === 'fake-ip'" label="fake-ip 排除">
              <el-select v-model="form.dns.fakeIpFilter" multiple filterable allow-create default-first-option placeholder="例如 +.lan" style="width: 100%" />
              <div class="muted tip">这些域名始终返回真实 IP</div>
            </el-form-item>
            <div v-if="dnsErrors.length" class="errs dns-errs">
              <div v-for="(e, i) in dnsErrors" :key="i" class="err"><el-icon><CircleCloseFilled /></el-icon> {{ e.message }}</div>
            </div>

            <div class="sec">TUN（透明代理）</div>
            <el-form-item label="启用">
              <span data-test="tun-enable"><el-switch v-model="form.tun.enable" :disabled="!store.tunSupported && !form.tun.enable" /></span>
              <div v-if="!store.tunSupported" class="muted tip" data-test="tun-unsupported">docker 部署不支持 TUN（透明代理），设备请手动设置 HTTP / SOCKS 代理；需要透明代理请改用 native 部署</div>
            </el-form-item>
            <template v-if="form.tun.enable">
              <el-form-item label="协议栈">
                <el-radio-group v-model="form.tun.stack">
                  <el-radio-button value="mixed">mixed</el-radio-button>
                  <el-radio-button value="system">system</el-radio-button>
                  <el-radio-button value="gvisor">gvisor</el-radio-button>
                </el-radio-group>
              </el-form-item>
              <el-form-item label="自动路由">
                <el-switch v-model="form.tun.autoRoute" />
              </el-form-item>
              <el-form-item label="auto-redirect">
                <el-switch v-model="form.tun.autoRedirect" />
                <span class="muted unit">TCP 走 nftables redirect，性能更好</span>
              </el-form-item>
              <el-form-item label="DNS 劫持">
                <el-select v-model="form.tun.dnsHijack" multiple filterable allow-create default-first-option style="width: 100%" />
              </el-form-item>
              <el-form-item label="额外排除 uid">
                <el-select v-model="excludeUid" multiple filterable allow-create default-first-option placeholder="一般不需要填写" style="width: 100%" />
                <div class="muted tip">这些 uid 的流量不进 TUN。管理服务自身的 uid 会在渲染时自动加入，无需填写</div>
              </el-form-item>
            </template>
          </el-form>
        </div>

        <div class="card">
          <div class="card-title">
            原始覆盖
            <el-tag v-if="rawDirty" size="small" type="warning">已修改，未保存</el-tag>
            <div style="flex: 1" />
            <el-button size="small" :disabled="!rawDirty" @click="raw[rawTab] = store.working.rawOverrides[rawTab]">还原</el-button>
            <el-button size="small" type="primary" :disabled="!rawDirty || !!rawErrors.length" @click="saveRaw">保存</el-button>
          </div>
          <el-radio-group v-model="rawTab" size="small" style="margin-bottom: 10px">
            <el-radio-button value="mihomo">mihomo（YAML）</el-radio-button>
            <el-radio-button value="singbox">sing-box（JSON）</el-radio-button>
          </el-radio-group>
          <YamlEditor v-if="rawTab === 'mihomo'" v-model="raw.mihomo" height="220px" />
          <YamlEditor v-else v-model="raw.singbox" height="220px" />
          <div v-if="rawErrors.length" class="errs">
            <div v-for="(e, i) in rawErrors" :key="i" class="err"><el-icon><CircleCloseFilled /></el-icon> {{ e.message }}</div>
          </div>
          <div v-else class="muted tip">
            深度合并到渲染结果上，只写通用设置里没有的项。不能写
            <span class="mono">{{ rawTab === 'mihomo' ? MANAGED_KEYS.join(' / ') : SINGBOX_MANAGED.join(' / ') }}</span>。
          </div>
        </div>

        <AutoProbePolicy />
      </div>

      <div class="card preview-card">
        <div class="card-title">
          完整配置预览
          <el-tag size="small" type="info">只读 · 草稿渲染结果</el-tag>
          <div style="flex: 1" />
          <el-radio-group v-model="previewKernel" size="small">
            <el-radio-button value="mihomo">mihomo{{ store.kernel.active === 'mihomo' ? '（当前）' : '' }}</el-radio-button>
            <el-tooltip content="sing-box 的渲染在 M6 接入">
              <el-radio-button value="singbox" disabled>sing-box</el-radio-button>
            </el-tooltip>
          </el-radio-group>
          <el-button size="small" :icon="CopyDocument" @click="copy">复制</el-button>
        </div>
        <YamlEditor :model-value="preview" readonly height="calc(100vh - 300px)" />
        <div class="muted tip">订阅地址与 secret 已打码 · 共 {{ preview.split('\n').length }} 行</div>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage } from 'element-plus'
import { CircleCloseFilled, CopyDocument } from '@element-plus/icons-vue'
import * as api from '../api/server'
import { handleError, save, store } from '../stores/config'
import type { BaseSettings, KernelName, ValidationError } from '../types'
import YamlEditor from '../components/YamlEditor.vue'
import AutoProbePolicy from '../components/AutoProbePolicy.vue'

const MANAGED_KEYS = ['proxies', 'proxy-groups', 'proxy-providers', 'rules', 'rule-providers']
const SINGBOX_MANAGED = ['outbounds', 'route.rules', 'route.rule_set', 'route.final']

const clone = <T,>(v: T): T => JSON.parse(JSON.stringify(v))
const form = reactive<BaseSettings>(clone(store.working.baseSettings))
const excludeUid = computed({
  get: () => form.tun.excludeUid.map(String),
  set: (v: string[]) => (form.tun.excludeUid = v.map(Number).filter((x) => Number.isInteger(x))),
})
const domainRuleSets = computed(() => store.working.ruleSets.filter((r) => r.behavior !== 'ipcidr'))
const settingsDirty = computed(() => JSON.stringify(form) !== JSON.stringify(store.working.baseSettings))
const appliedTun = ref<BaseSettings['tun'] | null>(null)
async function loadApplied() {
  try {
    appliedTun.value = (await api.getApplied()).snapshot.baseSettings.tun
  } catch {
    appliedTun.value = null // 还没有应用过
  }
}
onMounted(loadApplied)
watch(() => store.appliedRevisionId, loadApplied)
const tunChanged = computed(() => !!appliedTun.value && JSON.stringify(form.tun) !== JSON.stringify(appliedTun.value))
function resetSettings() {
  Object.assign(form, clone(store.working.baseSettings))
}
watch(
  () => store.working.baseSettings,
  (v, old) => {
    if (JSON.stringify(form) === JSON.stringify(old)) Object.assign(form, clone(v))
  },
)
async function saveSettings() {
  await save((v) => api.putBaseSettings(v, form))
}

const rawTab = ref<KernelName>(store.kernel.active)
const raw = reactive({ ...store.working.rawOverrides })
watch(
  () => store.working.rawOverrides,
  (v, old) => {
    for (const k of ['mihomo', 'singbox'] as const) if (raw[k] === old[k]) raw[k] = v[k]
  },
)
const rawDirty = computed(() => raw[rawTab.value] !== store.working.rawOverrides[rawTab.value])
async function saveRaw() {
  await save((v) => api.putRawOverride(v, rawTab.value, raw[rawTab.value]))
}

// 预览和检查都由服务端按草稿计算（与保存时的检查一致），输入停顿后刷新
const previewKernel = ref<KernelName>('mihomo')
const preview = ref('')
const draftErrors = ref<ValidationError[]>([])
const dnsErrors = computed(() => draftErrors.value.filter((e) => e.entity === 'base'))
const rawErrors = computed(() => draftErrors.value.filter((e) => e.entity === (rawTab.value === 'mihomo' ? 'raw-mihomo' : 'raw-singbox')))
let timer: number | undefined
watch(
  () => [JSON.stringify(form), raw.mihomo, raw.singbox, store.version],
  () => {
    window.clearTimeout(timer)
    timer = window.setTimeout(async () => {
      try {
        const r = await api.previewDraft(clone(form), { ...raw })
        preview.value = r.config
        draftErrors.value = r.errors
      } catch (e) {
        handleError(e)
      }
    }, 300)
  },
  { immediate: true },
)

async function copy() {
  await navigator.clipboard.writeText(preview.value)
  ElMessage.success('已复制')
}
</script>

<style scoped>
.cols {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  gap: 14px;
  align-items: start;
}
.preview-card {
  position: sticky;
  top: 12px;
}
.cols .preview-card {
  margin-top: 0;
}
.form :deep(.el-form-item) {
  margin-bottom: 12px;
}
.sec {
  font-size: 12px;
  font-weight: 600;
  color: var(--muted);
  margin: 6px 0 10px;
  padding-bottom: 4px;
  border-bottom: 1px dashed var(--border);
}
.unit {
  margin-left: 10px;
  font-size: 12px;
}
.errs {
  margin-top: 10px;
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.err {
  color: var(--el-color-danger);
  font-size: 13px;
  display: flex;
  align-items: center;
  gap: 6px;
}
.tip {
  font-size: 12px;
  margin-top: 8px;
  line-height: 1.5;
}
.dns-errs {
  margin: -4px 0 12px 120px;
}
.compat {
  font-size: 12.5px;
}
@media (max-width: 1100px) {
  .cols {
    grid-template-columns: 1fr;
  }
  .preview-card {
    position: static;
  }
}
</style>
