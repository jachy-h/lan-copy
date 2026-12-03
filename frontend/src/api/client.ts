export interface ApiErrorBody {
  error?: string
  requiresConfirmation?: boolean
  [key: string]: unknown
}

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly body: ApiErrorBody,
  ) {
    super(message)
    this.name = 'ApiError'
  }
}

export async function requestJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers)
  headers.set('Accept', 'application/json')
  let response: Response
  try {
    response = await fetch(path, {
      ...init,
      headers,
      signal: init.signal ?? AbortSignal.timeout(30000),
    })
  } catch (cause) {
    if (cause instanceof DOMException && cause.name === 'AbortError') throw cause
    if (cause instanceof DOMException && cause.name === 'TimeoutError') {
      throw new ApiError('请求超时，请检查网络后重试', 0, {})
    }
    if (cause instanceof TypeError) throw new ApiError('网络连接中断，请检查局域网连接后重试', 0, {})
    throw cause
  }
  const body: unknown = await response.json().catch(() => ({}))
  if (!response.ok) {
    const errorBody = isRecord(body) ? body as ApiErrorBody : {}
    throw new ApiError(errorBody.error || `请求失败（${response.status}）`, response.status, errorBody)
  }
  return body as T
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}
