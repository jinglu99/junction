import type { ValidationError } from '../types'

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public errors: ValidationError[] = [],
  ) {
    super(message)
  }
}

const SESSION_HINT = 'junction-session'

/** 会话 Cookie 是 HttpOnly 的，页面读不到；这里只记一个“登录过”的提示（各标签页共享），接口返回 401 时清掉。 */
export function markLoggedIn(on: boolean) {
  if (on) localStorage.setItem(SESSION_HINT, '1')
  else localStorage.removeItem(SESSION_HINT)
}

export function isLoggedIn() {
  return localStorage.getItem(SESSION_HINT) === '1'
}

const DESKTOP_HINT = 'junction-desktop'

/** 桌面版的窗口经 /api/desktop/session 换到会话后带着 ?desktop=1 进来：记下已登录和“这是桌面版”。 */
export function takeDesktopSession(search: string): boolean {
  if (new URLSearchParams(search).get('desktop') !== '1') return false
  markLoggedIn(true)
  localStorage.setItem(DESKTOP_HINT, '1')
  return true
}

/** 这个浏览器打开过桌面版（只用于登录页的提示；功能的显示与隐藏以 /api/state 的 desktop 为准）。 */
export function isDesktop() {
  return localStorage.getItem(DESKTOP_HINT) === '1'
}

function onUnauthorized() {
  markLoggedIn(false)
  if (!location.hash.startsWith('#/login')) {
    const redirect = location.hash.replace(/^#/, '') || '/'
    location.hash = `#/login?redirect=${encodeURIComponent(redirect)}`
  }
}

export async function errorFrom(resp: Response): Promise<ApiError> {
  let body: { message?: string; errors?: ValidationError[] } = {}
  try {
    body = await resp.json()
  } catch {
    // 非 JSON 响应（例如反向代理的错误页）按状态码提示
  }
  return new ApiError(resp.status, body.message || `请求失败（HTTP ${resp.status}）`, body.errors ?? [])
}

async function doSend(method: string, path: string, body?: BodyInit | null, headers: Record<string, string> = {}): Promise<Response> {
  let resp: Response
  try {
    resp = await fetch(path, { method, headers, body, credentials: 'same-origin' })
  } catch {
    throw new ApiError(0, '无法连接管理服务，请检查网络或服务是否在运行')
  }
  if (resp.status === 401 && path !== '/api/login') onUnauthorized()
  if (!resp.ok) throw await errorFrom(resp)
  return resp
}

export async function send(method: string, path: string, body?: unknown, version?: number): Promise<Response> {
  const headers: Record<string, string> = {}
  if (body !== undefined) headers['Content-Type'] = 'application/json'
  if (version !== undefined) headers['If-Match'] = String(version)
  return doSend(method, path, body === undefined ? undefined : JSON.stringify(body), headers)
}

/** 上传表单（multipart）：Content-Type 由浏览器设置，带上分界符。 */
export const sendForm = (path: string, form: FormData) => doSend('POST', path, form)

export async function request<T>(method: string, path: string, body?: unknown, version?: number): Promise<T> {
  const resp = await send(method, path, body, version)
  return (await resp.json()) as T
}

/** 解析 text/event-stream：每遇到空行交出一个事件。 */
export async function readEvents(resp: Response, onEvent: (name: string, data: string) => void) {
  const reader = resp.body!.pipeThrough(new TextDecoderStream()).getReader()
  let buf = ''
  for (;;) {
    const { value, done } = await reader.read()
    if (done) break
    buf += value
    let i: number
    while ((i = buf.indexOf('\n\n')) >= 0) {
      const block = buf.slice(0, i)
      buf = buf.slice(i + 2)
      let name = 'message'
      const data: string[] = []
      for (const line of block.split('\n')) {
        if (line.startsWith('event: ')) name = line.slice(7)
        else if (line.startsWith('data: ')) data.push(line.slice(6))
      }
      if (data.length) onEvent(name, data.join('\n'))
    }
  }
}
