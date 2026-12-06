// Dashboard SSE store: stats events, `end` stops for good, a dropped stream
// reconnects after a delay, a missing campaign is not retried.
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { RECONNECT_DELAYS_MS, useMonitorStore } from '@/stores/monitor'
import { CID, apiError, flush, json, mockFetch, sseResponse, sseText, stats } from './helpers'

const STREAM = `GET /campaigns/${CID}/stream`
const HEALTH = 'GET /health/delivery'
const health = {
  window_seconds: 60,
  channels: { sms: { state: 'healthy', lock_owner: 'worker-1' } },
  at: '2026-12-06T10:00:00Z',
}

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => {
  useMonitorStore().stop()
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

function streamCalls(calls: { url: string }[]) {
  return calls.filter((c) => c.url.endsWith('/stream')).length
}

describe('monitor store', () => {
  it('takes every stats snapshot and stops for good after end', async () => {
    vi.useFakeTimers()
    const { calls } = mockFetch({
      [STREAM]: () =>
        sseResponse([
          sseText([
            ['stats', stats({ in_progress: 4 })],
            ['stats', stats({ in_progress: 0, finished: true, status: 'completed' })],
            ['end', { status: 'completed' }],
          ]),
        ]),
      [HEALTH]: () => json(200, health),
    })
    const mon = useMonitorStore()
    mon.start(CID)
    await vi.advanceTimersByTimeAsync(0)
    expect(mon.stats?.finished).toBe(true)
    expect(mon.ended).toBe(true)
    expect(mon.health?.channels.sms?.lock_owner).toBe('worker-1')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(streamCalls(calls)).toBe(1)
  })

  it('reconnects after a drop, with a growing delay', async () => {
    vi.useFakeTimers()
    const { calls } = mockFetch({
      [STREAM]: [
        () => sseResponse([]), // closes at once, no stats
        () => sseResponse([]),
        () => sseResponse([sseText([['stats', stats()]])]),
      ],
      [HEALTH]: () => json(200, health),
    })
    const mon = useMonitorStore()
    mon.start(CID)
    await vi.advanceTimersByTimeAsync(0)
    expect(streamCalls(calls)).toBe(1)
    expect(mon.ended).toBe(false)

    await vi.advanceTimersByTimeAsync(RECONNECT_DELAYS_MS[0] - 1)
    expect(streamCalls(calls)).toBe(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(streamCalls(calls)).toBe(2)

    await vi.advanceTimersByTimeAsync(RECONNECT_DELAYS_MS[1] - 1)
    expect(streamCalls(calls)).toBe(2)
    await vi.advanceTimersByTimeAsync(1)
    expect(streamCalls(calls)).toBe(3)
    expect(mon.stats).not.toBeNull()

    // That connection delivered a snapshot and then dropped as well: the
    // delay starts again from the first one instead of growing further.
    await vi.advanceTimersByTimeAsync(RECONNECT_DELAYS_MS[0] - 1)
    expect(streamCalls(calls)).toBe(3)
    await vi.advanceTimersByTimeAsync(1)
    expect(streamCalls(calls)).toBe(4)
  })

  it('does not retry a campaign that does not exist', async () => {
    vi.useFakeTimers()
    const { calls } = mockFetch({
      [STREAM]: () => apiError(404, 'NOT_FOUND'),
      [HEALTH]: () => json(200, health),
    })
    const mon = useMonitorStore()
    mon.start(CID)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(streamCalls(calls)).toBe(1)
    expect(mon.error?.code).toBe('NOT_FOUND')
    expect(mon.ended).toBe(true)
  })

  it('stop() closes the stream and schedules nothing', async () => {
    const { calls } = mockFetch({
      [STREAM]: (_c, init) => sseResponse([sseText([['stats', stats()]])], init, true),
      [HEALTH]: () => json(200, health),
    })
    const mon = useMonitorStore()
    mon.start(CID)
    await flush()
    expect(mon.connected).toBe(true)
    expect(mon.stats).not.toBeNull()
    mon.stop()
    await flush()
    expect(mon.connected).toBe(false)
    expect(streamCalls(calls)).toBe(1)
  })

  it('keeps the error event of the stream', () => {
    const mon = useMonitorStore()
    mon.handleEvent({ event: 'error', data: JSON.stringify({ code: 'INTERNAL', message: 'internal error' }) })
    expect(mon.error?.code).toBe('INTERNAL')
  })
})
