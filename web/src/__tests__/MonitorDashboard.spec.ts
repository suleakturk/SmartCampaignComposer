// The dashboard wired to the stats stream: counters, the finished summary,
// the failure card opening the filtered delivery list, and cancellation.
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import MonitorDashboard from '@/components/MonitorDashboard.vue'
import { useCampaignStore } from '@/stores/campaign'
import { CID, campaign, flush, json, mockFetch, sseResponse, sseText, stats } from './helpers'

const P = `/campaigns/${CID}`
const sending = campaign({ status: 'sending', approved_at: '2026-12-06T10:05:00Z' })
const health = {
  window_seconds: 60,
  channels: {
    sms: { state: 'degraded', success_rate: 0.7, throttle_rate: 0.2, lock_owner: 'worker-a' },
    email: { state: 'healthy', success_rate: 1, throttle_rate: 0, lock_owner: '' },
  },
  at: '2026-12-06T10:00:00Z',
}

beforeEach(() => {
  setActivePinia(createPinia())
  useCampaignStore().campaign = sending
})
afterEach(() => vi.unstubAllGlobals())

describe('MonitorDashboard', () => {
  it('shows live counters, health and the lock owner, then the summary at the end', async () => {
    const finished = stats({
      status: 'completed',
      finished: true,
      in_progress: 0,
      channels: { sms: { total: 10, by_status: { sent: 7, failed: 3 } }, email: { total: 10, by_status: { sent: 10 } } },
      totals: { total: 20, by_status: { sent: 17, failed: 3 } },
      failed_by_reason: { rejected: 1, retry_deadline_exceeded: 2 },
      deadline_never_attempted: 2,
    })
    mockFetch({
      [`GET ${P}/stream`]: () =>
        sseResponse([sseText([['stats', stats()], ['stats', finished], ['end', { status: 'completed' }]])]),
      'GET /health/delivery': () => json(200, health),
      [`GET ${P}`]: () => json(200, campaign({ ...sending, status: 'completed' })),
    })
    const w = mount(MonitorDashboard)
    await flush()
    expect(w.get('tr[data-channel="sms"] td[data-status="sent"]').text()).toBe('7')
    expect(w.get('tr[data-channel="sms"] td[data-status="failed"]').text()).toBe('3')
    expect(w.get('[data-test="summary"]').text()).toBe('17 gönderildi · 3 başarısız (2 süre aşımı)')
    expect(w.get('[data-test="connection"]').text()).toBe('Akış tamamlandı')
    expect(w.get('[data-test="health"] li[data-channel="sms"]').text()).toContain('kilit: worker-a')
    expect(w.get('[data-test="health"] li[data-channel="email"]').text()).toContain('kilit: yok')
    // The campaign finished, so it can no longer be cancelled.
    expect(w.find('[data-test="cancel"]').exists()).toBe(false)
    w.unmount()
  })

  it('opens the delivery list filtered by the deadline reason', async () => {
    const s = stats({ failed_by_reason: { retry_deadline_exceeded: 1 }, deadline_never_attempted: 1 })
    const { calls } = mockFetch({
      [`GET ${P}/stream`]: (_c, init) => sseResponse([sseText([['stats', s]])], init, true),
      'GET /health/delivery': () => json(200, health),
      [`GET ${P}/deliveries`]: () =>
        json(200, {
          items: [
            {
              id: 'd1',
              user_id: 9,
              channel: 'sms',
              recipient: '+905551112233',
              status: 'failed',
              final_reason: 'retry_deadline_exceeded',
              attempt_count: 0,
              error_count: 0,
              throttle_count: 0,
              last_error_code: null,
              sent_at: null,
              next_attempt_at: '2026-12-06T10:00:00Z',
              deadline_at: '2026-12-06T10:30:00Z',
            },
          ],
          next_cursor: '',
        }),
    })
    const w = mount(MonitorDashboard)
    await flush()
    await w.get('[data-test="deadline-link"]').trigger('click')
    await flush()
    const list = calls.find((c) => c.url.includes('/deliveries'))
    expect(list?.url).toContain('status=failed')
    expect(list?.url).toContain('final_reason=retry_deadline_exceeded')
    expect(w.get('[data-test="filter-reason"]').text()).toBe('Süre aşımı')
    expect(w.findAll('[data-test="delivery"]')).toHaveLength(1)
    expect(w.find('[data-test="more"]').exists()).toBe(false)
    w.unmount()
  })

  it('follows a switch to another campaign while it stays mounted', async () => {
    // A route change from one campaign's monitor straight to another's keeps
    // the dashboard mounted; it must show the new campaign's stream.
    const OTHER = '99999999-8888-7777-6666-555555555555'
    const first = stats({
      status: 'completed',
      finished: true,
      in_progress: 0,
      channels: { sms: { total: 7, by_status: { sent: 7 } }, email: { total: 0, by_status: {} } },
      totals: { total: 7, by_status: { sent: 7 } },
    })
    const second = stats({
      campaign_id: OTHER,
      status: 'cancelled',
      finished: true,
      in_progress: 0,
      channels: { sms: { total: 5, by_status: { sent: 2, cancelled: 3 } }, email: { total: 0, by_status: {} } },
      totals: { total: 5, by_status: { sent: 2, cancelled: 3 } },
    })
    const { calls } = mockFetch({
      [`GET ${P}/stream`]: () => sseResponse([sseText([['stats', first], ['end', { status: 'completed' }]])]),
      [`GET /campaigns/${OTHER}/stream`]: () =>
        sseResponse([sseText([['stats', second], ['end', { status: 'cancelled' }]])]),
      'GET /health/delivery': () => json(200, health),
      [`GET ${P}`]: () => json(200, campaign({ ...sending, status: 'completed' })),
      [`GET /campaigns/${OTHER}`]: () => json(200, campaign({ ...sending, id: OTHER, status: 'cancelled' })),
    })
    const w = mount(MonitorDashboard)
    await flush()
    expect(w.get('tr[data-channel="sms"] td[data-status="sent"]').text()).toBe('7')

    useCampaignStore().campaign = campaign({ ...sending, id: OTHER, status: 'cancelled' })
    await flush()
    expect(calls.some((c) => c.url.includes(`/campaigns/${OTHER}/stream`))).toBe(true)
    expect(w.get('tr[data-channel="sms"] td[data-status="sent"]').text()).toBe('2')
    expect(w.get('tr[data-channel="sms"] td[data-status="cancelled"]').text()).toBe('3')
    w.unmount()
  })

  it('cancels only after confirmation', async () => {
    const { calls } = mockFetch({
      [`GET ${P}/stream`]: (_c, init) => sseResponse([sseText([['stats', stats()]])], init, true),
      'GET /health/delivery': () => json(200, health),
      [`POST ${P}/cancel`]: () => json(200, campaign({ ...sending, status: 'cancelled' })),
    })
    const w = mount(MonitorDashboard)
    await flush()
    await w.get('[data-test="cancel"]').trigger('click')
    expect(calls.some((c) => c.method === 'POST')).toBe(false)
    await w.get('[data-test="confirm-cancel"]').trigger('click')
    await flush()
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1)
    expect(useCampaignStore().campaign?.status).toBe('cancelled')
    expect(w.find('[data-test="cancel"]').exists()).toBe(false)
    w.unmount()
  })
})
