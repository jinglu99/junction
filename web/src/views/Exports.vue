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
            <div class="muted">局域网链接出门后用上次同步的配置，机场节点和远程规则集照常从公网更新；需要在外同步可开启下方的公网访问</div>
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
            <div class="muted qr-tip">局域网 · 点击放大</div>
          </div>
          <div class="info">
            <div class="lhead">
              <span class="lname">{{ l.name }}</span>
              <el-tag v-if="l.includeTun" size="small" type="info">含 TUN</el-tag>
              <el-tag v-else size="small" type="info" effect="plain">仅代理端口</el-tag>
              <div style="flex: 1" />
              <el-tooltip content="公网访问将在 M7-I3 启用">
                <span class="pub-switch">
                  <span class="muted small">允许公网访问</span>
                  <el-switch :model-value="false" size="small" disabled />
                </span>
              </el-tooltip>
            </div>
            <div class="url-row">
              <el-tag size="small" effect="plain">局域网</el-tag>
              <span class="mono url">{{ maskSubUrl(lanSubUrl(l.token), l.token) }}</span>
              <el-button size="small" link type="primary" :icon="CopyDocument" @click="copy(lanSubUrl(l.token), '局域网链接已复制')">复制</el-button>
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

    <div class="card">
      <div class="card-title">
        公网访问
        <el-tag size="small" type="info">将在 M7-I3 启用</el-tag>
        <div style="flex: 1" />
        <el-tooltip content="公网访问将在 M7-I3 启用">
          <span><el-button size="small" disabled>检测公网可达</el-button></span>
        </el-tooltip>
      </div>
      <div class="muted small" style="line-height: 1.7">
        订阅链接可经你自己的反向代理（Caddy / nginx / Cloudflare Tunnel）通过独立端口对公网开放，管理界面仍然只在局域网。公网访问设置与可达检测将在 M7-I3 启用。
      </div>
    </div>

    <el-dialog v-model="form.visible" :title="form.id ? '链接设置' : '新建导出链接'" width="480px">
      <el-form label-width="96px" @submit.prevent="submit">
        <el-form-item label="名称" required>
          <el-input v-model="form.name" placeholder="例如 我的 iPhone" maxlength="40" />
        </el-form-item>
        <el-form-item label="包含 TUN">
          <el-switch v-model="form.includeTun" />
          <div class="muted tip">开启后导出通用的 TUN 配置，适合电脑客户端接管全部流量；手机客户端一般自带 VPN 模式，不需要</div>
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
        <div class="muted tip">局域网链接，手机需连接家里 Wi-Fi；二维码包含订阅凭据，不要分享给他人</div>
      </div>
    </el-dialog>

    <el-drawer v-model="preview.visible" :title="`预览：${preview.name}`" size="720px">
      <div class="pv-bar">
        <el-switch :model-value="preview.reveal" active-text="显示真实订阅地址" :loading="preview.loading" @change="onToggleReveal" />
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
import { CopyDocument, Download, Plus, RefreshRight, View } from '@element-plus/icons-vue'
import QRCode from 'qrcode'
import {
  createExport,
  deleteExport,
  downloadExport,
  lanSubUrl,
  listExports,
  maskSubUrl,
  previewExport,
  resetExportToken,
  updateExport,
} from '../api/server'
import type { ExportLink } from '../types'
import { handleError, store } from '../stores/config'
import { fmtAgo, fmtTime } from '../utils'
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

watch(
  links,
  async (ls) => {
    for (const l of ls) {
      qrs[l.id] = await QRCode.toDataURL(lanSubUrl(l.token), { margin: 1, width: 240 })
    }
  },
  { immediate: true },
)

onMounted(loadExports)

async function copyText(text: string) {
  if (navigator.clipboard?.writeText) {
    try {
      await navigator.clipboard.writeText(text)
      return
    } catch {
      /* 局域网 http 非安全上下文退回选区复制 */
    }
  }
  const ta = document.createElement('textarea')
  ta.value = text
  ta.style.position = 'fixed'
  ta.style.opacity = '0'
  document.body.appendChild(ta)
  ta.select()
  document.execCommand('copy')
  document.body.removeChild(ta)
}

async function copy(url: string, msg: string) {
  await copyText(url)
  ElMessage.success(msg)
}

const qr = reactive({ visible: false, name: '', src: '' })
async function showQr(l: ExportLink) {
  qr.name = l.name
  qr.src = await QRCode.toDataURL(lanSubUrl(l.token), { margin: 2, width: 300 })
  qr.visible = true
}

const form = reactive({ visible: false, id: '', name: '', includeTun: false })
const submitting = ref(false)
function openCreate() {
  Object.assign(form, { visible: true, id: '', name: '', includeTun: false })
}
function openEdit(l: ExportLink) {
  Object.assign(form, { visible: true, id: l.id, name: l.name, includeTun: l.includeTun })
}
async function submit() {
  const name = form.name.trim()
  if (!name) return
  submitting.value = true
  try {
    if (form.id) {
      await updateExport(form.id, { name, includeTun: form.includeTun })
    } else {
      await createExport(name, form.includeTun)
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
    ElMessage.success(`已下载 ${filename}。文件含真实订阅地址，请妥善保管`)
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
      await ElMessageBox.confirm('将显示完整的订阅地址，它等同账号凭据。确认周围没有其他人？', '显示真实地址', {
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
  .steps {
    grid-template-columns: 1fr;
  }
  .link {
    flex-direction: column;
  }
}
</style>
