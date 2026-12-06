// Test helpers: a scripted fetch and SSE responses built from text chunks.
// The real backend is never called in the frontend tests.
import { vi } from 'vitest'
import type { Campaign, Stats } from '@/api/types'

export interface Call {
  method: string
  url: string
  body: unknown
}

type Handler = (call: Call, init: RequestInit) => Response | Promise<Response>

// mockFetch replaces global fetch. Routes are matched on "METHOD /path" with
// the /api/v1 prefix and the query string removed; a route may hold one
// handler or a queue of handlers used in order (the last one repeats).
export function mockFetch(routes: Record<string, Handler | Handler[]>) {
  const calls: Call[] = []
  const used: Record<string, number> = {}
  const fn = vi.fn(async (input: string | URL | Request, init: RequestInit = {}) => {
    const url = String(input)
    const method = (init.method ?? 'GET').toUpperCase()
    const path = url.replace(/^\/api\/v1/, '').split('?')[0]
    const body = typeof init.body === 'string' ? JSON.parse(init.body) : undefined
    const call = { method, url, body }
    calls.push(call)
    const key = `${method} ${path}`
    const route = routes[key]
    if (!route) return json(404, { error: { code: 'NOT_FOUND', message: `no mock for ${key}` } })
    if (Array.isArray(route)) {
      const n = used[key] ?? 0
      used[key] = n + 1
      const h = route[Math.min(n, route.length - 1)]
      if (!h) throw new Error(`empty route ${key}`)
      return h(call, init)
    }
    return route(call, init)
  })
  vi.stubGlobal('fetch', fn)
  return { fn, calls }
}

export function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

export function apiError(status: number, code: string, details?: unknown): Response {
  return json(status, { error: { code, message: `${code} message`, details } })
}

// sseText formats events as the server writes them (internal/httpapi/sse.go).
export function sseText(events: [string, unknown][]): string {
  return events.map(([name, data]) => `event: ${name}\ndata: ${JSON.stringify(data)}\n\n`).join('')
}

// sseResponse streams the given chunks; with keepOpen the stream stays open
// until the request's signal aborts (then it errors like a cut connection).
export function sseResponse(chunks: string[], init: RequestInit = {}, keepOpen = false): Response {
  const enc = new TextEncoder()
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      for (const ch of chunks) controller.enqueue(enc.encode(ch))
      if (!keepOpen) {
        controller.close()
        return
      }
      init.signal?.addEventListener('abort', () =>
        controller.error(new DOMException('The operation was aborted.', 'AbortError')),
      )
    },
  })
  return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

// flush lets pending promises (fetch, stream reads, store updates) settle.
export async function flush(times = 10) {
  for (let i = 0; i < times; i++) await new Promise((r) => setTimeout(r, 0))
}

export const CID = '11111111-2222-3333-4444-555555555555'

export function campaign(over: Partial<Campaign> = {}): Campaign {
  return {
    id: CID,
    name: 'Sepet hatırlatma',
    brief: 'İstanbul sepet terk edenlere SEPET30',
    status: 'content_ready',
    channels: ['sms', 'email'],
    segment: { op: 'and', children: [{ field: 'city', op: 'in', values: ['istanbul'] }] },
    segment_explanation: 'Şehri İstanbul olanlar',
    segment_version: 2,
    sms_body: 'Merhaba {{first_name}}',
    email_subject: 'Sepetin',
    email_body: 'Merhaba {{first_name}}',
    content_version: 3,
    approved_at: null,
    approved_segment_version: null,
    approved_content_version: null,
    approved_content_hash: null,
    audience_breakdown: null,
    cancelled_at: null,
    completed_at: null,
    created_at: '2026-12-06T10:00:00Z',
    updated_at: '2026-12-06T10:00:00Z',
    ...over,
  }
}

export function stats(over: Partial<Stats> = {}): Stats {
  return {
    campaign_id: CID,
    status: 'sending',
    channels: {
      sms: { total: 10, by_status: { sent: 6, pending: 4 } },
      email: { total: 10, by_status: { sent: 10 } },
    },
    totals: { total: 20, by_status: { sent: 16, pending: 4 } },
    failed_by_reason: {},
    skipped_by_reason: {},
    cancelled_by_reason: {},
    deadline_never_attempted: 0,
    in_progress: 4,
    throughput: { sms: { sent_last_minute: 6, per_second_last_10s: 0.6 } },
    finished: false,
    at: '2026-12-06T10:00:00Z',
    ...over,
  }
}
