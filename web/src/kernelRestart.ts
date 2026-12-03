import { ElMessage, ElMessageBox } from 'element-plus'
import { getConfigs, restartKernel, waitKernel } from './api/kernel'
import { restartKernelBySupervisor } from './api/server'
import { handleError, refreshKernel } from './stores/config'

/** 重启内核前的两道确认：先说明影响，再输入“重启”。取消时返回 false。 */
export async function confirmRestart(): Promise<boolean> {
  try {
    await ElMessageBox.confirm('重启后所有连接都会断开，DNS 和透明代理中断几秒；分组选择会保留。确定继续？', '重启内核', { type: 'warning', confirmButtonText: '继续', cancelButtonText: '取消' })
    await ElMessageBox.prompt('这是危险操作，请输入「重启」确认', '二次确认', { inputPattern: /^重启$/, inputErrorMessage: '请输入「重启」', confirmButtonText: '重启内核', confirmButtonClass: 'el-button--danger' })
    return true
  } catch {
    return false
  }
}

let busy = false

/**
 * 重启内核并等它恢复，返回内核是否已恢复。responding 是内核现在还在不在响应：
 * 还在响应时让它自己重新执行（进程号不变，仍由监管者管着）；已经不响应时经监管它的服务重启。
 * 正在重启时不重复执行。
 */
export async function restartKernelFlow(responding: boolean): Promise<boolean> {
  if (busy) return false
  busy = true
  try {
    if (responding) await restartKernel()
    else await restartKernelBySupervisor()
    if (!(await waitKernel(getConfigs))) {
      ElMessage.error('内核重启后 30 秒内没有恢复：请到服务器上查看内核服务的状态')
      return false
    }
    ElMessage.success('内核已重启')
    return true
  } catch (e) {
    handleError(e)
    return false
  } finally {
    busy = false
    await refreshKernel(true)
  }
}
