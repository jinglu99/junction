<template>
  <div class="page">
    <div class="page-head">
      <h2>导出 Clash 配置</h2>
      <span class="desc">把家里的订阅、分组、规则导出给手机和电脑的客户端，出门在外也用同一套配置</span>
      <div class="spacer" />
      <el-button type="primary" :icon="Plus" @click="openCreate">新建导出链接</el-button>
    </div>

    <el-alert v-if="store.pending.length" type="warning" :closable="false" show-icon style="margin-bottom: 14px">
      <template #title>有 {{ store.pending.length }} 处修改未应用。导出内容始终来自运行中的版本 #{{ store.appliedRevisionId }}，不包含草稿</template>
    </el-alert>

    <div class="card howto">
      <div class="steps">
        <div class="step">
          <div class="num">1</div>
          <div>
            <b>在家导入</b>
            <div class="muted">手机连家里 Wi-Fi，用客户端扫二维码，或复制订阅链接添加为订阅</div>
          </div>
        </div>
        <div class="step">
          <div class="num">2</div>
          <div>
            <b>在家自动同步</b>
            <div class="muted">家里改了规则并应用后，客户端在家更新订阅即可拿到新的分组和规则</div>
          </div>
        </div>
        <div class="step">
          <div class="num">3</div>
          <div>
            <b>出门照常使用</b>
            <div v-if="saved.enabled" class="muted">已开启公网访问：允许公网的链接在外面也能同步分组和规则</div>
            <div v-else class="muted">局域网链接出门后用上次同步的配置和节点，远程规则集照常从公网更新；需要在外同步可开启下方的公网访问</div>
          </div>
        </div>
      </div>
      <div class="clients muted">
        支持 mihomo 内核客户端：Clash Verge Rev · Clash Meta for Android · FlClash · Clash Nyanpasu。原版 Clash / ClashX 不支持。
        常带出门的设备建议在家也用客户端，不要再加入旁路由的指定设备，避免流量被代理两次。
      </div>
    </div>

    <div class="card">
      <div class="card-title">
        导出链接 <el-tag size="small" round>{{ links.length }}</el-tag>
      </div>
      <el-empty v-if="!loading && !links.length" description="还没有导出链接" :image-size="70">
        <el-button type="primary" @click="openCreate">新建导出链接</el-button>
      </el-empty>
      <div v-else class="links">
        <div v-for="l in links" :key="l.id" class="link">
          <div class="qr" @click="showQr(l)">
            <img v-if="qrs[l.id]" :src="qrs[l.id]" alt="二维码" />
            <div class="muted qr-tip">{{ usePublic(l) ? '公网' : '局域网' }} · 点击放大</div>
          </div>
          <div class="info">
            <div class="lhead">
              <span class="lname">{{ l.name }}</span>
              <el-tag v-if="l.includeTun" size="small" type="info">含 TUN</el-tag>
              <el-tag v-else size="small" type="info" effect="plain">仅代理端口</el-tag>
              <template v-if="l.viaInbound">
                <el-tag v-if="inboundName(l.viaInbound)" size="small" type="success" effect="plain" data-test="export-via-tag">
                  经家里：{{ inboundName(l.viaInbound) }}{{ l.withNodes ? ' + 订阅节点' : '' }}
                </el-tag>
                <el-tag v-else size="small" type="danger" effect="plain">选的入站已删除，请在设置里改选</el-tag>
              </template>
              <el-tooltip v-if="l.rules.length || l.ownRules" :disabled="!l.rules.length" placement="top">
                <template #content>
                  <div v-for="(r, i) in l.rules" :key="i" class="mono">{{ exportRuleText(r, groups, ruleSets) }}</div>
                </template>
                <el-tag size="small" type="warning" effect="plain" data-test="export-rules-tag">
                  {{ l.ownRules ? '独立规则' : '额外规则' }} {{ l.rules.length }} 条
                </el-tag>
              </el-tooltip>
              <el-tag v-if="l.matchTarget" size="small" type="warning" effect="plain">兜底：{{ exportTargetLabel(l.matchTarget, groups) }}</el-tag>
              <div style="flex: 1" />
              <el-tooltip :disabled="saved.enabled" content="先在下方开启公网访问并保存">
                <span class="pub-switch">
                  <span class="muted small">允许公网访问</span>
                  <el-switch
                    :model-value="l.allowPublic"
                    size="small"
                    :disabled="!saved.enabled"
                    :loading="togglingId === l.id"
                    :aria-label="`${l.name} 允许公网访问`"
                    @change="togglePublic(l)"
                  />
                </span>
              </el-tooltip>
            </div>
            <div class="url-row">
              <el-tag size="small" effect="plain">局域网</el-tag>
              <span class="mono url">{{ maskSubUrl(lanSubUrl(l.token), l.token) }}</span>
              <el-button size="small" link type="primary" :icon="CopyDocument" @click="copy(lanSubUrl(l.token), '局域网链接已复制')">复制</el-button>
            </div>
            <div v-if="usePublic(l)" class="url-row">
              <el-tag size="small" type="warning" effect="plain">公网</el-tag>
              <span class="mono url">{{ maskSubUrl(publicSubUrl(saved, l.token), l.token) }}</span>
              <el-button size="small" link type="primary" :icon="CopyDocument" @click="copy(publicSubUrl(saved, l.token), '公网链接已复制，在外面也能更新')">复制</el-button>
            </div>
            <div class="kv small">
              <span>最近拉取</span>
              <span>
                <template v-if="l.lastFetchedAt">
                  {{ fmtAgo(l.lastFetchedAt) }} · {{ l.lastSource === 'public' ? '公网' : '局域网' }} {{ l.lastIp }} · 共 {{ l.fetchCount }} 次<template v-if="l.publicFetchCount">（公网 {{ l.publicFetchCount }} 次）</template>
                </template>
                <span v-else class="muted">还没有被拉取过</span>
              </span>
              <span>创建于</span>
              <span>{{ fmtTime(l.createdAt) }}</span>
            </div>
            <div class="actions">
              <el-button size="small" :icon="View" @click="openPreview(l)">预览</el-button>
              <el-button size="small" :icon="Download" :loading="downloadingId === l.id" @click="download(l)">下载文件</el-button>
              <el-button size="small" @click="openEdit(l)">设置</el-button>
              <el-popconfirm title="重置后旧链接立即失效，已导入的客户端需要重新导入。继续？" width="260" @confirm="reset(l)">
                <template #reference><el-button size="small" :icon="RefreshRight">重置链接</el-button></template>
              </el-popconfirm>
              <el-popconfirm title="删除后链接立即失效。继续？" @confirm="remove(l)">
                <template #reference><el-button size="small" type="danger" plain>删除</el-button></template>
              </el-popconfirm>
            </div>
          </div>
        </div>
      </div>
    </div>

    <div class="card public-card">
      <div class="card-title">
        <span class="pa-title">公网访问</span>
        <el-tag v-if="saved.enabled" size="small" type="success">已开启</el-tag>
        <el-tag v-else size="small" type="info">未开启</el-tag>
        <span v-if="saved.listening" class="muted small">订阅端口监听 {{ saved.listening }}</span>
        <div style="flex: 1" />
        <el-tooltip :disabled="saved.enabled" content="先开启公网访问并保存">
          <span><el-button size="small" :disabled="!saved.enabled" :loading="testing" @click="doTest">检测公网可达</el-button></span>
        </el-tooltip>
        <el-button size="small" type="primary" :disabled="!paDirty || !!paErrors.length" :loading="savingPa" @click="savePa">保存</el-button>
      </div>
      <div class="pa-grid">
        <el-form label-width="132px" class="pa-form" @submit.prevent>
          <el-form-item label="开启公网访问">
            <el-switch v-model="pa.enabled" aria-label="开启公网访问" />
            <div class="muted tip">订阅链接经你自己的反向代理对公网开放，还要给需要的链接单独打开「允许公网访问」。管理界面仍然只在局域网，不受影响</div>
          </el-form-item>
          <el-form-item label="公网地址">
            <el-input v-model="pa.baseUrl" placeholder="https://sub.example.com" class="mono" />
            <div class="muted tip">反向代理对外的地址，必须是 https</div>
          </el-form-item>
          <el-form-item label="订阅端口监听">
            <el-input v-model="pa.listen" class="mono listen-input" :disabled="saved.listenFixed" />
            <div v-if="saved.listenFixed" class="muted tip">由环境变量 PUBLIC_LISTEN_ADDR 固定，要修改请改部署配置后重启服务</div>
            <div v-else class="muted tip">独立于管理端口，只提供订阅链接，其他路径一律 404。反向代理在本机时用 127.0.0.1，在别的机器上时改成局域网地址</div>
          </el-form-item>
          <el-form-item label="受信任的反向代理">
            <el-select
              v-model="pa.trustedProxies"
              multiple
              filterable
              allow-create
              default-first-option
              :reserve-keyword="false"
              placeholder="输入 IP 或网段后回车"
              style="width: 100%"
            />
            <div class="muted tip">只信任这些来源传来的 X-Forwarded-For，用于按真实 IP 限流和记录。反向代理在别的机器上时加上它的 IP</div>
          </el-form-item>
          <div v-if="paErrors.length" class="errs">
            <div v-for="(e, i) in paErrors" :key="i" class="err">{{ e }}</div>
          </div>
          <el-alert
            v-if="testResult"
            :type="testResult.ok ? 'success' : 'error'"
            :title="testResult.ok ? '公网可达' : '公网不可达'"
            :description="testResult.message"
            :closable="false"
            show-icon
          />
        </el-form>
        <div class="samples">
          <div class="muted side-title">反向代理配置示例（按上面的地址和端口生成）</div>
          <el-radio-group v-model="sampleTab" size="small" style="margin-bottom: 8px">
            <el-radio-button value="caddy">Caddy</el-radio-button>
            <el-radio-button value="nginx">nginx</el-radio-button>
            <el-radio-button value="cloudflared">Cloudflare Tunnel</el-radio-button>
          </el-radio-group>
          <pre class="mono sample">{{ sample }}</pre>
          <div class="muted tip">安全限制已内置：每 IP 每分钟 10 次；10 分钟内访问错误 5 次封禁 1 小时</div>
        </div>
      </div>
    </div>

    <el-dialog v-model="form.visible" :title="form.id ? '链接设置' : '新建导出链接'" width="min(760px, 94vw)">
      <el-form label-width="96px" @submit.prevent="submit">
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="例如 我的 iPhone" maxlength="40" />
        </el-form-item>
        <el-form-item label="上网方式">
          <el-select v-model="form.via" data-test="export-via" aria-label="上网方式" style="width: 100%">
            <el-option label="订阅节点（默认）" value="" />
            <el-option v-for="x in inbounds" :key="x.id" :label="`经家里的入站：${x.name}${x.enabled ? '' : '（已停用）'}`" :value="x.id" />
          </el-select>
          <div v-if="form.via" class="muted tip">
            需要代理的流量连回家，由家里按这个入站的出口转发；直连规则仍在手机上直接走。
            需要先在<router-link to="/inbounds">入站页</router-link>填好对外地址、应用，并在路由器上转发端口
          </div>
          <div v-else-if="!inbounds.length" class="muted tip">想让客户端经家里上网，先到<router-link to="/inbounds">入站页</router-link>新建一个入站</div>
          <div v-else class="muted tip">导出订阅里的节点，客户端直接连这些节点</div>
        </el-form-item>
        <el-form-item v-if="form.via" label="订阅节点">
          <el-switch v-model="form.withNodes" data-test="export-with-nodes" aria-label="同时带上订阅节点" />
          <span class="small switch-label">同时带上订阅节点</span>
          <div v-if="form.withNodes" class="muted tip">
            客户端同时有「家里」和订阅节点：手动选择的分组里「家里」排最前（默认选它），也可以切到订阅节点直连；自动测速等分组只放订阅节点。订阅节点会写进导出的配置
          </div>
          <div v-else class="muted tip">客户端只带一个「家里」节点，订阅节点不会离开家里；不导出分组，规则只能选家里、直连或拒绝</div>
        </el-form-item>
        <el-form-item label="包含 TUN">
          <el-switch v-model="form.includeTun" />
          <div class="muted tip">开启后导出通用的 TUN 配置，适合电脑客户端接管全部流量；手机客户端一般自带 VPN 模式，不需要</div>
        </el-form-item>
        <el-form-item label="规则来源">
          <el-radio-group v-if="!form.via" v-model="form.own" data-test="export-own">
            <el-radio :value="false">沿用主规则</el-radio>
            <el-radio :value="true">独立规则</el-radio>
          </el-radio-group>
          <span v-else>独立规则</span>
          <div v-if="form.via" class="muted tip">经家里时节点和旁路由不同，需要单独配置分流规则；可以先从主规则复制一份再改</div>
          <div v-else-if="form.own" class="muted tip">这个链接只用下面的规则，不带主规则；主规则以后改了不会同步过来</div>
          <div v-else class="muted tip">客户端节点和旁路由一致，直接用主规则；可以在前面加几条额外规则</div>
        </el-form-item>
        <el-form-item :label="own ? '分流规则' : '额外规则'">
          <div class="xrules">
            <div class="muted tip">
              {{ own ? '按顺序匹配，都没命中时走兜底' : '排在主规则前面' }}；只影响这个链接导出的配置，保存后客户端下次更新订阅时生效
            </div>
            <div v-for="(r, i) in form.rules" :key="i" class="xrule" data-test="export-rule">
              <el-select v-model="r.type" class="x-type" aria-label="规则类型" @change="onTypeChange(r)">
                <el-option v-for="t in EXPORT_RULE_TYPES" :key="t" :label="t" :value="t" />
              </el-select>
              <el-select v-if="r.type === 'RULE-SET'" v-model="r.value" class="x-value" placeholder="选规则集" aria-label="规则集">
                <el-option v-for="x in ruleSets" :key="x.id" :label="x.name" :value="x.id" />
              </el-select>
              <el-input v-else v-model="r.value" class="x-value mono" :placeholder="valueHint(r.type)" aria-label="规则值" />
              <el-select v-model="r.target" class="x-target" aria-label="规则目标">
                <el-option v-for="o in targetOptions" :key="o.value" :label="o.label" :value="o.value" />
              </el-select>
              <div class="x-foot">
                <el-input v-model="r.note" class="x-note" placeholder="备注（可选）" maxlength="100" aria-label="备注" />
                <el-checkbox v-if="IP_RULE_TYPES.includes(r.type)" v-model="r.noResolve">no-resolve</el-checkbox>
                <span class="x-ops">
                  <el-button link :icon="ArrowUp" :disabled="i === 0" aria-label="上移" @click="moveRule(i, -1)" />
                  <el-button link :icon="ArrowDown" :disabled="i === form.rules.length - 1" aria-label="下移" @click="moveRule(i, 1)" />
                  <el-button link type="danger" :icon="Delete" aria-label="删除规则" @click="form.rules.splice(i, 1)" />
                </span>
              </div>
            </div>
            <div class="x-actions">
              <el-button size="small" :icon="Plus" @click="addRule">添加规则</el-button>
              <el-button v-if="own" size="small" :icon="CopyDocument" :loading="copying" @click="copyFromMain">从主规则复制</el-button>
            </div>
          </div>
        </el-form-item>
        <el-form-item label="兜底">
          <el-select v-model="form.match" data-test="export-match" :placeholder="own ? '必选' : '沿用主规则'" aria-label="兜底" style="width: 100%">
            <el-option v-if="!own" label="沿用主规则" value="" />
            <el-option v-for="o in targetOptions" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
          <div class="muted tip">没被前面任何规则命中的流量去哪里。例如选「直连」，就只有规则里列出的流量走代理</div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="form.visible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" :disabled="!form.name.trim()" @click="submit">{{ form.id ? '保存' : '创建' }}</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="qr.visible" :title="`扫码导入：${qr.name}`" width="360px" align-center>
      <div class="qr-big">
        <img v-if="qr.src" :src="qr.src" alt="二维码" />
        <div class="muted tip">{{ qr.pub ? '公网链接，在任何网络下都能导入和更新' : '局域网链接，手机需连接家里 Wi-Fi' }}；二维码包含订阅凭据，不要分享给他人</div>
      </div>
    </el-dialog>

    <el-drawer v-model="preview.visible" :title="`预览：${preview.name}`" size="720px">
      <div class="pv-bar">
        <el-switch :model-value="preview.reveal" active-text="显示完整节点信息" :loading="preview.loading" @change="onToggleReveal" />
        <div class="spacer" />
        <span v-if="preview.revisionId" class="muted small">来自运行中的版本 #{{ preview.revisionId }} · 共 {{ lineCount }} 行</span>
      </div>
      <YamlEditor :model-value="preview.config" readonly height="calc(100vh - 150px)" />
    </el-drawer>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ArrowDown, ArrowUp, CopyDocument, Delete, Download, Plus, RefreshRight, View } from '@element-plus/icons-vue'
import QRCode from 'qrcode'
import {
  cleanExportRules,
  copyMainRules,
  createExport,
  deleteExport,
  EXPORT_RULE_TYPES,
  exportRuleText,
  exportTargetLabel,
  exportTargetOptions,
  HOME_TARGET,
  downloadExport,
  getPublicAccess,
  lanSubUrl,
  listExports,
  maskSubUrl,
  previewExport,
  proxySample,
  publicSubUrl,
  putPublicAccess,
  resetExportToken,
  testPublicAccess,
  updateExport,
  validatePublicAccess,
  type ProxySampleKind,
} from '../api/server'
import { IP_RULE_TYPES, type ExportLink, type ExportRule, type PublicAccess, type PublicAccessInfo, type PublicCheckResult } from '../types'
import { handleError, store } from '../stores/config'
import { copyText, fmtAgo, fmtTime } from '../utils'
import YamlEditor from '../components/YamlEditor.vue'

const loading = ref(false)
const links = ref<ExportLink[]>([])
const qrs = reactive<Record<string, string>>({})

async function loadExports() {
  loading.value = true
  try {
    links.value = await listExports()
  } catch (e) {
    handleError(e)
  } finally {
    loading.value = false
  }
}

const saved = ref<PublicAccessInfo>({ enabled: false, baseUrl: '', listen: '', trustedProxies: [], listenFixed: false, listening: '' })
const pa = reactive<PublicAccess>({ enabled: false, baseUrl: '', listen: '', trustedProxies: [] })
const paForm = (p: PublicAccess): PublicAccess => ({
  enabled: p.enabled,
  baseUrl: p.baseUrl,
  listen: p.listen,
  trustedProxies: [...p.trustedProxies],
})
const paDirty = computed(() => JSON.stringify(paForm(pa)) !== JSON.stringify(paForm(saved.value)))
const paErrors = computed(() => validatePublicAccess(pa))
const usePublic = (l: ExportLink) => !!publicSubUrl(saved.value, l.token) && l.allowPublic
const linkFor = (l: ExportLink) => (usePublic(l) ? publicSubUrl(saved.value, l.token) : lanSubUrl(l.token))

async function loadPublicAccess() {
  try {
    saved.value = await getPublicAccess()
    Object.assign(pa, paForm(saved.value))
  } catch (e) {
    handleError(e)
  }
}

const savingPa = ref(false)
async function savePa() {
  savingPa.value = true
  try {
    saved.value = await putPublicAccess(paForm(pa))
    Object.assign(pa, paForm(saved.value))
    testResult.value = null
    ElMessage.success(saved.value.enabled ? '已保存，记得为需要的链接打开「允许公网访问」' : '已保存，订阅端口已关闭')
  } catch (e) {
    handleError(e)
  } finally {
    savingPa.value = false
  }
}

const testing = ref(false)
const testResult = ref<PublicCheckResult | null>(null)
async function doTest() {
  testing.value = true
  try {
    testResult.value = await testPublicAccess()
  } catch (e) {
    handleError(e)
  } finally {
    testing.value = false
  }
}

const sampleTab = ref<ProxySampleKind>('caddy')
const sample = computed(() => proxySample(sampleTab.value, pa.baseUrl, pa.listen, window.location.hostname))

const togglingId = ref('')
async function togglePublic(l: ExportLink) {
  togglingId.value = l.id
  try {
    await updateExport(l.id, { allowPublic: !l.allowPublic })
    await loadExports()
    ElMessage.success(l.allowPublic ? '已关闭公网访问，该链接只能在局域网使用' : '已允许公网访问，二维码已换成公网链接')
  } catch (e) {
    handleError(e)
  } finally {
    togglingId.value = ''
  }
}

watch(
  [links, saved],
  async ([ls]) => {
    for (const l of ls) {
      qrs[l.id] = await QRCode.toDataURL(linkFor(l), { margin: 1, width: 240 })
    }
  },
  { immediate: true },
)

onMounted(() => {
  loadExports()
  loadPublicAccess()
})

async function copy(url: string, msg: string) {
  await copyText(url)
  ElMessage.success(msg)
}

const qr = reactive({ visible: false, name: '', src: '', pub: false })
async function showQr(l: ExportLink) {
  qr.name = l.name
  qr.pub = usePublic(l)
  qr.src = await QRCode.toDataURL(linkFor(l), { margin: 2, width: 300 })
  qr.visible = true
}

const form = reactive({ visible: false, id: '', name: '', includeTun: false, via: '', withNodes: false, own: false, rules: [] as ExportRule[], match: '' })
// 经家里时节点和旁路由不同，只能用独立规则（决策 D61）
const own = computed(() => !!form.via || form.own)
const inbounds = computed(() => store.working.inbounds)
const inboundName = (id: string) => inbounds.value.find((x) => x.id === id)?.name ?? ''
const groups = computed(() => store.working.groups)
const ruleSets = computed(() => store.working.ruleSets)
const targetOptions = computed(() => exportTargetOptions(groups.value, !!form.via, !form.via || form.withNodes))
// 改成经家里时独立规则必须有兜底，默认走家里
watch(
  () => form.via,
  (via) => {
    if (via && !form.match) form.match = HOME_TARGET
  },
)

const copying = ref(false)
async function copyFromMain() {
  try {
    if (form.rules.length || form.match) {
      await ElMessageBox.confirm(`会用主规则替换现在的 ${form.rules.length} 条规则和兜底，只复制一次，主规则以后改了不会同步`, '从主规则复制', {
        type: 'warning',
        confirmButtonText: '替换',
      })
    }
  } catch {
    return
  }
  copying.value = true
  try {
    const res = await copyMainRules(form.via, !!form.via && form.withNodes)
    form.rules = res.rules
    form.match = res.matchTarget
    ElMessage.success(`已复制 ${res.rules.length} 条规则`)
  } catch (e) {
    handleError(e)
  } finally {
    copying.value = false
  }
}

const VALUE_HINT: Partial<Record<ExportRule['type'], string>> = {
  DOMAIN: 'www.example.com',
  'DOMAIN-SUFFIX': 'example.com',
  'DOMAIN-KEYWORD': 'example',
  'DOMAIN-REGEX': '^.*\\.example\\.com$',
  GEOSITE: 'google',
  'IP-CIDR': '10.0.0.0/8',
  'IP-CIDR6': 'fd00::/8',
  GEOIP: 'CN',
  'SRC-IP-CIDR': '192.168.1.0/24',
  'DST-PORT': '443',
  'PROCESS-NAME': 'Telegram',
}
const valueHint = (t: ExportRule['type']) => VALUE_HINT[t] ?? ''

function addRule() {
  form.rules.push({ type: 'DOMAIN-SUFFIX', value: '', target: form.via ? HOME_TARGET : 'DIRECT', noResolve: false, note: '' })
}
function moveRule(i: number, d: number) {
  const [r] = form.rules.splice(i, 1)
  form.rules.splice(i + d, 0, r)
}
function onTypeChange(r: ExportRule) {
  r.value = ''
  if (!IP_RULE_TYPES.includes(r.type)) r.noResolve = false
}

const submitting = ref(false)
function openCreate() {
  Object.assign(form, { visible: true, id: '', name: '', includeTun: false, via: '', withNodes: false, own: false, rules: [], match: '' })
}
function openEdit(l: ExportLink) {
  Object.assign(form, {
    visible: true,
    id: l.id,
    name: l.name,
    includeTun: l.includeTun,
    via: inboundName(l.viaInbound) ? l.viaInbound : '',
    withNodes: l.withNodes,
    own: l.ownRules,
    rules: l.rules.map((r) => ({ ...r })),
    match: l.matchTarget,
  })
}
async function submit() {
  const name = form.name.trim()
  if (!name) return
  submitting.value = true
  try {
    const rules = cleanExportRules(form.rules)
    const opts = {
      name,
      includeTun: form.includeTun,
      viaInbound: form.via,
      withNodes: !!form.via && form.withNodes,
      ownRules: own.value,
      rules,
      matchTarget: form.match,
    }
    if (form.id) {
      await updateExport(form.id, opts)
    } else {
      await createExport(opts)
    }
    form.visible = false
    await loadExports()
    ElMessage.success(form.id ? '已保存' : '已创建，扫码或复制链接导入客户端')
  } catch (e) {
    handleError(e)
  } finally {
    submitting.value = false
  }
}

async function reset(l: ExportLink) {
  try {
    await resetExportToken(l.id)
    await loadExports()
    ElMessage.success('已重置，旧链接已失效')
  } catch (e) {
    handleError(e)
  }
}

async function remove(l: ExportLink) {
  try {
    await deleteExport(l.id)
    await loadExports()
    ElMessage.success('已删除')
  } catch (e) {
    handleError(e)
  }
}

const downloadingId = ref('')
async function download(l: ExportLink) {
  downloadingId.value = l.id
  try {
    const filename = await downloadExport(l.id)
    ElMessage.success(`已下载 ${filename}。文件含完整节点信息（服务器、密码），请妥善保管`)
  } catch (e) {
    handleError(e)
  } finally {
    downloadingId.value = ''
  }
}

const preview = reactive({
  visible: false,
  id: '',
  name: '',
  reveal: false,
  loading: false,
  revisionId: 0,
  config: '',
})

const lineCount = computed(() => (preview.config ? preview.config.trimEnd().split('\n').length : 0))

async function fetchPreview(id: string, reveal: boolean) {
  preview.loading = true
  try {
    const res = await previewExport(id, reveal)
    preview.revisionId = res.revisionId
    preview.config = res.config
    preview.reveal = reveal
  } catch (e) {
    handleError(e)
  } finally {
    preview.loading = false
  }
}

async function openPreview(l: ExportLink) {
  Object.assign(preview, { visible: true, id: l.id, name: l.name, reveal: false, revisionId: 0, config: '' })
  await fetchPreview(l.id, false)
}

async function onToggleReveal(val: string | number | boolean) {
  const next = Boolean(val)
  if (next) {
    try {
      await ElMessageBox.confirm('将显示节点的服务器、密码等信息，它等同账号凭据。确认周围没有其他人？', '显示完整节点', {
        type: 'warning',
        confirmButtonText: '显示',
        cancelButtonText: '取消',
      })
    } catch {
      return
    }
  }
  await fetchPreview(preview.id, next)
}

watch(
  () => store.appliedRevisionId,
  () => {
    if (preview.visible && preview.id) {
      fetchPreview(preview.id, preview.reveal)
    }
  },
)
</script>

<style scoped>
.pa-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
  gap: 18px;
}
.pa-form :deep(.el-form-item) {
  margin-bottom: 14px;
}
.listen-input {
  width: 220px;
  max-width: 100%;
}
.samples {
  min-width: 0;
}
.side-title {
  font-size: 12.5px;
  margin-bottom: 8px;
}
.sample {
  margin: 0;
  padding: 12px 14px;
  border-radius: 6px;
  background: var(--el-fill-color-lighter);
  font-size: 12px;
  line-height: 1.6;
  white-space: pre;
  overflow-x: auto;
}
.errs {
  margin: -4px 0 12px 132px;
}
.err {
  color: var(--el-color-danger);
  font-size: 12.5px;
}
.public-card {
  margin-top: 14px;
}
.public-card .card-title {
  flex-wrap: wrap;
  row-gap: 8px;
}
.pa-title {
  white-space: nowrap;
}
.pub-switch {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.howto {
  margin-bottom: 14px;
}
.steps {
  display: grid;
  grid-template-columns: repeat(3, 1fr);
  gap: 16px;
}
.step {
  display: flex;
  gap: 10px;
  font-size: 13px;
  line-height: 1.6;
}
.num {
  flex-shrink: 0;
  width: 24px;
  height: 24px;
  border-radius: 50%;
  background: var(--el-color-primary-light-9);
  color: var(--el-color-primary);
  font-weight: 700;
  display: grid;
  place-items: center;
}
.clients {
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px dashed var(--border);
  font-size: 12.5px;
  line-height: 1.7;
}
.links {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.link {
  display: flex;
  gap: 16px;
  border: 1px solid var(--border);
  border-radius: 8px;
  padding: 14px;
}
.qr {
  flex-shrink: 0;
  width: 112px;
  text-align: center;
  cursor: zoom-in;
}
.qr img {
  width: 112px;
  height: 112px;
  border-radius: 6px;
  background: #fff;
}
.qr-tip {
  font-size: 11.5px;
}
.info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.lhead {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.lname {
  font-weight: 600;
  font-size: 15px;
}
.url-row {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}
.url {
  color: var(--el-text-color-regular);
  word-break: break-all;
}
.small {
  font-size: 12.5px;
}
.x-actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.switch-label {
  margin-left: 8px;
}
.actions {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}
.tip {
  font-size: 12px;
  line-height: 1.5;
  margin-top: 4px;
  width: 100%;
}
.qr-big {
  text-align: center;
}
.xrules {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}
.xrule {
  width: 100%;
  display: grid;
  grid-template-columns: 150px minmax(0, 1fr) 150px;
  gap: 6px;
  padding: 8px;
  border: 1px solid var(--border);
  border-radius: 6px;
}
.x-type,
.x-value,
.x-target {
  width: 100%;
}
.x-foot {
  grid-column: 1 / -1;
  display: flex;
  align-items: center;
  gap: 10px;
}
.x-note {
  flex: 1;
  min-width: 0;
}
.x-ops {
  display: inline-flex;
}
.x-ops .el-button + .el-button {
  margin-left: 4px;
}
.qr-big img {
  width: 260px;
  height: 260px;
  max-width: 100%;
  height: auto;
}
.pv-bar {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 10px;
  flex-wrap: wrap;
}
.pv-bar .spacer {
  flex: 1;
}
@media (max-width: 900px) {
  .pa-grid {
    grid-template-columns: 1fr;
  }
  .errs {
    margin-left: 0;
  }
  .steps {
    grid-template-columns: 1fr;
  }
  .link {
    flex-direction: column;
  }
  .xrule {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .x-value {
    grid-column: 1 / -1;
    order: 1;
  }
  .x-foot {
    order: 2;
    flex-wrap: wrap;
  }
  .x-note {
    flex-basis: 100%;
  }
  .x-ops {
    margin-left: auto;
  }
}
</style>
