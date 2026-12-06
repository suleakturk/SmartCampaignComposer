// HTTP client for /api/v1. Every non-2xx answer becomes an ApiError carrying
// the stable error code from the body ({"error":{"code","message","details"}}).

import { readSSE, type SSEEvent } from './sse'
import type {
  ApproveResult,
  AttemptItem,
  AudienceView,
  Campaign,
  ContentInput,
  ContentResult,
  CreateCampaignInput,
  DeliveryFilter,
  DeliveryHealth,
  DeliveryPage,
  ErrorPayload,
  Info,
  PreviewResult,
  SegmentResult,
  Stats,
} from './types'

export const API_BASE = '/api/v1'

export class ApiError extends Error {
  readonly code: string
  readonly status: number
  readonly details: unknown

  constructor(status: number, payload: ErrorPayload) {
    super(payload.message)
    this.name = 'ApiError'
    this.code = payload.code
    this.status = status
    this.details = payload.details
  }
}

// NETWORK is used when the server could not be reached or answered with
// something that is not the API's error body (a proxy page, for example).
export const NETWORK_ERROR = 'NETWORK'

async function errorFrom(res: Response): Promise<ApiError> {
  try {
    const body = (await res.json()) as { error?: ErrorPayload }
    if (body.error && typeof body.error.code === 'string') return new ApiError(res.status, body.error)
  } catch {
    // not JSON; fall through
  }
  return new ApiError(res.status, { code: NETWORK_ERROR, message: `HTTP ${res.status}` })
}

async function send(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<Response> {
  const init: RequestInit = { method, signal, headers: { Accept: 'application/json' } }
  if (body !== undefined) {
    init.headers = { ...init.headers, 'Content-Type': 'application/json' }
    init.body = JSON.stringify(body)
  }
  let res: Response
  try {
    res = await fetch(API_BASE + path, init)
  } catch (err) {
    if (err instanceof DOMException && err.name === 'AbortError') throw err
    throw new ApiError(0, { code: NETWORK_ERROR, message: 'Sunucuya ulaşılamadı' })
  }
  if (!res.ok) throw await errorFrom(res)
  return res
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await send(method, path, body)
  return (await res.json()) as T
}

// stream opens an SSE response. A failure before the first event arrives as
// a normal JSON error and is thrown as ApiError, like any other request.
export async function stream(
  method: string,
  path: string,
  body: unknown,
  onEvent: (ev: SSEEvent) => void,
  signal?: AbortSignal,
): Promise<void> {
  const res = await send(method, path, body, signal)
  if (!res.body) throw new ApiError(res.status, { code: NETWORK_ERROR, message: 'Boş yanıt gövdesi' })
  await readSSE(res.body, onEvent)
}

const c = (id: string) => `/campaigns/${encodeURIComponent(id)}`

function query(params: Record<string, string | number | undefined>): string {
  const q = new URLSearchParams()
  for (const [k, v] of Object.entries(params)) {
    if (v !== undefined && v !== '') q.set(k, String(v))
  }
  const s = q.toString()
  return s ? `?${s}` : ''
}

export const api = {
  info: () => request<Info>('GET', '/info'),
  listCampaigns: () => request<{ items: Campaign[] }>('GET', '/campaigns'),
  createCampaign: (input: CreateCampaignInput) => request<Campaign>('POST', '/campaigns', input),
  getCampaign: (id: string) => request<Campaign>('GET', c(id)),
  generateSegment: (id: string) => request<SegmentResult>('POST', `${c(id)}/segment/generate`),
  putSegment: (id: string, segment: unknown, baseVersion: number) =>
    request<SegmentResult>('PUT', `${c(id)}/segment`, { segment, base_segment_version: baseVersion }),
  audience: (id: string) => request<AudienceView>('GET', `${c(id)}/audience`),
  generateContent: (id: string, onEvent: (ev: SSEEvent) => void, signal?: AbortSignal) =>
    stream('POST', `${c(id)}/content/generate`, undefined, onEvent, signal),
  putContent: (id: string, input: ContentInput, baseVersion: number) =>
    request<ContentResult>('PUT', `${c(id)}/content`, { ...input, base_content_version: baseVersion }),
  preview: (id: string, userId?: number) =>
    request<PreviewResult>('GET', `${c(id)}/content/preview${query({ user_id: userId })}`),
  approve: (id: string, segmentVersion: number, contentVersion: number) =>
    request<ApproveResult>('POST', `${c(id)}/approve`, {
      segment_version: segmentVersion,
      content_version: contentVersion,
    }),
  cancel: (id: string) => request<Campaign>('POST', `${c(id)}/cancel`),
  stats: (id: string) => request<Stats>('GET', `${c(id)}/stats`),
  streamStats: (id: string, onEvent: (ev: SSEEvent) => void, signal?: AbortSignal) =>
    stream('GET', `${c(id)}/stream`, undefined, onEvent, signal),
  deliveries: (id: string, f: DeliveryFilter) =>
    request<DeliveryPage>(
      'GET',
      `${c(id)}/deliveries${query({ ...f })}`,
    ),
  attempts: (id: string, deliveryId: string) =>
    request<{ items: AttemptItem[] }>('GET', `${c(id)}/deliveries/${encodeURIComponent(deliveryId)}/attempts`),
  deliveryHealth: () => request<DeliveryHealth>('GET', '/health/delivery'),
}
