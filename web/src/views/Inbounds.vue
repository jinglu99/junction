<template>
  <div class="page">
    <div class="page-head">
      <h2>入站</h2>
      <span class="desc">让出门在外的设备连回家里：手机导入分享链接后，按每个入站设定的出口上网。外面要连得上，需要在路由器上把端口转发到这台机器</span>
      <div class="spacer" />
      <el-tooltip :disabled="supported" :content="unsupportedReason">
        <span><el-button type="primary" :icon="Plus" :disabled="!supported" @click="openEdit()">添加入站</el-button></span>
      </el-tooltip>
    </div>

    <el-alert v-if="!supported" type="info" :closable="false" show-icon :title="unsupportedReason" style="margin-bottom: 12px" />

    <div class="card host">
      <div class="card-title">对外地址</div>
      <div class="host-row">
        <el-input v-model="host" class="mono" placeholder="公网 IP 或域名（DDNS），例如 home.example.com" clearable data-test="inbound-host" />
        <el-button :loading="savingHost" @click="saveHost">保存</el-button>
      </div>
      <div class="muted tip">生成分享链接用：外面的设备按这个地址连回来。只写 IP 或域名，不要带 http:// 和端口</div>
    </div>

    <p v-if="!inbounds.length" class="muted empty">还没有入站。添加后设备就能经它连回家里。</p>
    <div class="grid-cards">
      <div v-for="x in inbounds" :key="x.id" class="card icard" :class="{ err: errorFor('inbound', x.id), off: !x.enabled }" data-test="inbound-card">
        <div class="ihead">
          <span class="iname">{{ x.name }}</span>
          <el-tag v-if="!x.enabled" size="small" type="info">已停用</el-tag>
          <el-tag v-if="pendingOf(x)" size="small" type="warning">{{ pendingOf(x) }}</el-tag>
          <div class="spacer" />
          <el-switch :model-value="x.enabled" size="small" :disabled="!supported" @change="toggle(x)" />
        </div>
        <div v-if="errorFor('inbound', x.id)" class="ierr">{{ errorFor('inbound', x.id) }}</div>
        <div class="kv small">
          <span>协议</span>
          <span>Shadowsocks 2022<span v-if="x.udp" class="muted"> · 支持 UDP</span></span>
          <span>端口</span>
          <span class="mono">{{ x.port }}</span>
          <span>出口</span>
          <span :class="{ danger: exitLabel(x.exit, store.working.groups) === '出口分组已删除' }">{{ exitLabel(x.exit, store.working.groups) }}</span>
          <span>加密方式</span>
          <span class="mono">{{ x.cipher }}</span>
          <span>密钥</span>
          <span class="mono">{{ x.password }}</span>
        </div>
        <div class="actions">
          <el-button size="small" type="primary" plain :disabled="!supported" @click="share(x)">分享</el-button>
          <el-button size="small" :disabled="!supported" @click="openEdit(x)">编辑</el-button>
          <el-button size="small" :disabled="!supported" @click="resetKey(x)">重置密钥</el-button>
          <el-button size="small" type="danger" plain @click="remove(x)">删除</el-button>
        </div>
      </div>
    </div>

    <el-dialog v-model="edit.visible" :title="edit.form.id ? `编辑入站：${edit.origName}` : '添加入站'" width="560px" :close-on-click-modal="false">
      <el-form label-width="88px">
        <el-form-item label="名称" required>
          <el-input v-model="edit.form.name" maxlength="24" placeholder="例如 回家" />
        </el-form-item>
        <el-form-item label="协议">
          <span>Shadowsocks 2022</span>
        </el-form-item>
        <el-form-item label="端口" required :error="portConflict">
          <el-input-number v-model="edit.form.port" :min="1" :max="65535" controls-position="right" />
        </el-form-item>
        <el-form-item label="出口">
          <el-radio-group v-model="exitMode">
            <el-radio value="rules">走主规则</el-radio>
            <el-radio value="direct">全部直连</el-radio>
            <el-radio value="group">固定走分组</el-radio>
          </el-radio-group>
          <TargetSelect v-if="exitMode === 'group'" v-model="edit.groupExit" groups-only placeholder="选择分组" style="margin-top: 8px" />
          <div class="muted tip">{{ EXIT_TIP[exitMode] }}</div>
        </el-form-item>
        <el-form-item label="加密方式">
          <el-select v-model="edit.form.cipher" style="width: 100%">
            <el-option v-for="c in SS_CIPHERS" :key="c.value" :label="c.label" :value="c.value" />
          </el-select>
        </el-form-item>
        <el-form-item label="UDP">
          <el-switch v-model="edit.form.udp" />
          <span class="muted tip inline">游戏、语音通话等需要</span>
        </el-form-item>
      </el-form>
      <div class="muted tip">{{ edit.form.id ? '密钥不变；换成长度不同的加密方式时会自动重新生成。' : '密钥会自动随机生成，保存后点「分享」查看。' }}</div>
      <template #footer>
        <el-button @click="edit.visible = false">取消</el-button>
        <el-button type="primary" :disabled="!canSave" @click="submit">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="shared.visible" :title="`分享入站：${shared.name}`" width="420px" align-center>
      <el-alert v-if="shared.data && !shared.data.applied" type="warning" :closable="false" show-icon title="这个入站的当前设置还没应用，应用后才能连上" style="margin-bottom: 12px" />
      <div class="qr-big">
        <img v-if="shared.qr" :src="shared.qr" alt="二维码" data-test="inbound-qr" />
      </div>
      <div class="link mono" data-test="inbound-link">{{ shared.data?.link }}</div>
      <div class="muted tip">用 Shadowrocket、Clash Meta for Android、v2rayN 等扫码或导入链接。链接和二维码包含完整密钥，拿到的人可以经你家的网络上网，不要分享给他人</div>
      <template #footer>
        <el-button @click="shared.visible = false">关闭</el-button>
        <el-button type="primary" @click="copyLink">复制链接</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { Plus } from '@element-plus/icons-vue'
import QRCode from 'qrcode'
import * as api from '../api/server'
import { errorFor, handleError, save, store } from '../stores/config'
import type { Inbound } from '../types'
import { blankInbound, exitLabel, SS_CIPHERS, usedPorts } from '../inbound'
import { copyText } from '../utils'
import TargetSelect from '../components/TargetSelect.vue'

const inbounds = computed(() => store.working.inbounds)
const supported = computed(() => store.kernel.active === 'mihomo')
const unsupportedReason = computed(() => `当前内核 ${store.kernel.active} 暂不支持入站，切换到 mihomo 后可用`)

function pendingOf(x: Inbound): string {
  const label = `入站「${x.name}」`
  const d = store.pending.find((p) => p.entity === 'inbound' && p.label === label)
  if (!d) return ''
  return d.kind === 'added' ? '新增，待应用' : '已修改，待应用'
}

const host = ref('')
const savingHost = ref(false)
onMounted(async () => {
  try {
    host.value = (await api.getInboundSettings()).host
  } catch (e) {
    handleError(e)
  }
})
async function saveHost() {
  savingHost.value = true
  try {
    host.value = (await api.putInboundSettings(host.value)).host
    ElMessage.success('对外地址已保存')
  } catch (e) {
    handleError(e)
  } finally {
    savingHost.value = false
  }
}

async function toggle(x: Inbound) {
  await save((v) => api.saveInbound(v, { ...x, enabled: !x.enabled }), x.enabled ? '已停用' : '已启用')
}
async function remove(x: Inbound) {
  try {
    await ElMessageBox.confirm(`删除入站「${x.name}」？应用后用它连回来的设备会断开、再也连不上。`, '删除入站', { type: 'warning', confirmButtonText: '删除' })
  } catch {
    return
  }
  await save((v) => api.deleteInbound(v, x.id), '已删除')
}
async function resetKey(x: Inbound) {
  try {
    await ElMessageBox.confirm(`重新生成「${x.name}」的密钥？应用后用旧链接的设备都连不上，需要重新扫码导入。`, '重置密钥', { type: 'warning', confirmButtonText: '重置' })
  } catch {
    return
  }
  await save((v) => api.resetInboundKey(v, x.id), '密钥已重置')
}

// ---- 编辑 ----
type ExitMode = 'rules' | 'direct' | 'group'
const EXIT_TIP: Record<ExitMode, string> = {
  rules: '和家里的设备一样分流：国内直连、国外按规则走代理',
  direct: '只当作回家的通道，全部从家里的宽带直接上网，不经过代理',
  group: '连进来的流量全部交给这个分组，不看规则',
}
const edit = reactive({ visible: false, origName: '', groupExit: '', form: blankInbound(store.working) })
const exitMode = ref<ExitMode>('rules')

function openEdit(x?: Inbound) {
  edit.form = x ? { ...x } : blankInbound(store.working)
  edit.origName = x?.name ?? ''
  exitMode.value = !edit.form.exit ? 'rules' : edit.form.exit === 'DIRECT' ? 'direct' : 'group'
  edit.groupExit = exitMode.value === 'group' ? edit.form.exit : ''
  edit.visible = true
}
const portConflict = computed(() => {
  const who = usedPorts(store.working, edit.form.id).get(edit.form.port)
  return who ? `端口 ${edit.form.port} 已被${/^[A-Za-z]/.test(who) ? ' ' : ''}${who}占用` : ''
})
const canSave = computed(() => !!edit.form.name.trim() && !!edit.form.port && !portConflict.value && (exitMode.value !== 'group' || !!edit.groupExit))

async function submit() {
  const exit = exitMode.value === 'rules' ? '' : exitMode.value === 'direct' ? 'DIRECT' : edit.groupExit
  const r = await save((v) => api.saveInbound(v, { ...edit.form, name: edit.form.name.trim(), exit }))
  if (r !== undefined) edit.visible = false
}

// ---- 分享 ----
const shared = reactive({ visible: false, name: '', data: null as api.InboundShare | null, qr: '' })
async function share(x: Inbound) {
  try {
    await ElMessageBox.confirm('分享链接和二维码包含完整密钥，拿到的人可以经你家的网络上网。确定显示？', '显示分享链接', { type: 'warning', confirmButtonText: '显示' })
  } catch {
    return
  }
  try {
    const data = await api.shareInbound(x.id)
    Object.assign(shared, { visible: true, name: x.name, data, qr: await QRCode.toDataURL(data.link, { margin: 1, width: 280 }) })
  } catch (e) {
    handleError(e)
  }
}
async function copyLink() {
  if (!shared.data) return
  await copyText(shared.data.link)
  ElMessage.success('链接已复制')
}
</script>

<style scoped>
.host {
  margin-bottom: 14px;
}
.host-row {
  display: flex;
  gap: 8px;
}
.tip {
  font-size: 12px;
  margin-top: 6px;
  line-height: 1.5;
}
.tip.inline {
  margin: 0 0 0 10px;
}
.empty {
  margin: 8px 0 14px;
}
.icard {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.icard.err {
  border-color: var(--el-color-danger);
}
.icard.off {
  opacity: 0.65;
}
.ihead {
  display: flex;
  align-items: center;
  gap: 8px;
}
.ihead .spacer {
  flex: 1;
}
.iname {
  font-weight: 600;
  font-size: 15px;
}
.ierr {
  color: var(--el-color-danger);
  font-size: 12.5px;
}
.danger {
  color: var(--el-color-danger);
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}
.actions .el-button + .el-button {
  margin-left: 0;
}
.qr-big {
  display: flex;
  justify-content: center;
}
.qr-big img {
  width: 240px;
  max-width: 100%;
}
.link {
  word-break: break-all;
  font-size: 12px;
  margin-top: 10px;
  padding: 8px;
  border-radius: 6px;
  background: var(--el-fill-color-light);
}
</style>
