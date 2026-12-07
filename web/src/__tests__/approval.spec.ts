// Approval flow (ARCHITECTURE §6, §11 step 4): the versions on screen are
// sent, the real counts are compared with the preview, and every rejection
// the server can give is shown without a partial result.
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ApproveResult, AudienceView, PreviewResult } from '@/api/types'
import ApproveStep from '@/components/ApproveStep.vue'
import { audienceDiff } from '@/lib/approval'
import { useCampaignStore } from '@/stores/campaign'
import { CID, apiError, campaign, flush, json, mockFetch } from './helpers'

const P = `/campaigns/${CID}`

const audience: AudienceView = {
  matched: 10,
  channels: {
    sms: { eligible: 6, no_consent: 2, missing_address: 1, invalid_address: 1 },
    email: { eligible: 8, no_consent: 2, missing_address: 0, invalid_address: 0 },
  },
  reachable_any_channel: 9,
  samples: [],
}

const preview: PreviewResult = {
  sample: {
    user_id: 7,
    first_name: 'Ayşe',
    city: 'İstanbul',
    sms: { text: 'Merhaba Ayşe', encoding: 'UCS2', units: 12, limit: 70, issues: [] },
    email: { subject: 'Sepetin', body: 'Merhaba Ayşe', issues: [] },
  },
  stats: {
    sms: { recipients: 6, gsm7: 2, ucs2: 4, max_units: 40, violations: 0, violation_samples: [] },
    email: { recipients: 8, violations: 0, violation_samples: [] },
  },
}

function approved(over: Partial<ApproveResult> = {}): ApproveResult {
  return {
    status: 'sending',
    audience: {
      sms: { matched: 10, ...audience.channels.sms! },
      email: { matched: 10, ...audience.channels.email! },
    },
    deliveries_created: 14,
    replayed: false,
    ...over,
  }
}

const sending = campaign({ status: 'sending', approved_at: '2026-12-06T10:05:00Z' })

beforeEach(() => {
  setActivePinia(createPinia())
  useCampaignStore().campaign = campaign()
})
afterEach(() => vi.unstubAllGlobals())

describe('audienceDiff', () => {
  it('is empty when the approval counted what the preview showed', () => {
    expect(audienceDiff(audience, approved().audience)).toEqual([])
  })

  it('lists every bucket that changed', () => {
    const real = approved().audience
    real.sms = { ...real.sms!, eligible: 5, no_consent: 3 }
    expect(audienceDiff(audience, real)).toEqual([
      { channel: 'sms', bucket: 'eligible', previewed: 6, approved: 5 },
      { channel: 'sms', bucket: 'no_consent', previewed: 2, approved: 3 },
    ])
  })
})

describe('campaign store approve', () => {
  it('sends the versions the user looks at and reloads the campaign', async () => {
    const { calls } = mockFetch({
      [`POST ${P}/approve`]: () => json(200, approved()),
      [`GET ${P}`]: () => json(200, sending),
    })
    const store = useCampaignStore()
    store.audience = audience
    expect(await store.approve()).toBe(true)
    expect(calls[0]).toMatchObject({ method: 'POST', body: { segment_version: 2, content_version: 3 } })
    expect(store.campaign?.status).toBe('sending')
    expect(store.approveResult?.deliveries_created).toBe(14)
    expect(store.approvedFrom).toEqual(audience)
  })

  it('on VERSION_MISMATCH approves nothing and reloads the current versions', async () => {
    mockFetch({
      [`POST ${P}/approve`]: () =>
        apiError(409, 'VERSION_MISMATCH', { current_segment_version: 2, current_content_version: 4 }),
      [`GET ${P}`]: () => json(200, campaign({ content_version: 4 })),
    })
    const store = useCampaignStore()
    expect(await store.approve()).toBe(false)
    expect(store.approveResult).toBeNull()
    expect(store.error?.code).toBe('VERSION_MISMATCH')
    expect(store.campaign?.content_version).toBe(4)
  })
})

describe('ApproveStep', () => {
  function routes(approve: () => Response) {
    return mockFetch({
      [`GET ${P}/content/preview`]: () => json(200, preview),
      [`GET ${P}/audience`]: () => json(200, audience),
      [`POST ${P}/approve`]: approve,
      [`GET ${P}`]: () => json(200, sending),
    })
  }

  it('loads the preview, asks for confirmation, then shows the result', async () => {
    const { calls } = routes(() => json(200, approved()))
    const w = mount(ApproveStep)
    await flush()
    expect(w.get('[data-test="sample-sms-units"]').text()).toBe('UCS-2 · 12/70')
    expect(w.get('[data-test="preview-stats"] tr[data-channel="sms"]').text()).toContain('2 / 4')

    await w.get('[data-test="approve"]').trigger('click')
    expect(w.find('[data-test="confirm-dialog"]').text()).toContain('14 mesaj')
    expect(calls.some((c) => c.method === 'POST')).toBe(false) // nothing sent before confirming

    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1)
    expect(w.get('[data-test="approved"]').text()).toContain('Kampanya onaylandı.')
    expect(w.get('[data-test="approved"]').text()).toContain('14 mesaj kuyruğa alındı')
    expect(w.find('[data-test="approve-diff"]').exists()).toBe(false)
    expect(w.emitted('monitor')).toBeUndefined()
    await w.get('[data-test="to-monitor"]').trigger('click')
    expect(w.emitted('monitor')).toHaveLength(1)
  })

  it('dismissing the dialog sends nothing', async () => {
    const { calls } = routes(() => json(200, approved()))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="dismiss"]').trigger('click')
    expect(w.find('[data-test="confirm-dialog"]').exists()).toBe(false)
    expect(calls.some((c) => c.method === 'POST')).toBe(false)
  })

  it('shows where the approval counted differently from the preview', async () => {
    const real = approved()
    real.audience.sms = { ...real.audience.sms!, eligible: 5, no_consent: 3 }
    routes(() => json(200, { ...real, deliveries_created: 13 }))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    const items = w.findAll('[data-test="approve-diff"] li')
    expect(items.map((li) => li.attributes('data-bucket'))).toEqual(['eligible', 'no_consent'])
    expect(items[0]!.text()).toContain('önizleme 6 → onay 5')
  })

  it('says so when the same versions were already approved (replay)', async () => {
    routes(() => json(200, approved({ replayed: true })))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    expect(w.get('[data-test="approved"]').text()).toContain('zaten onaylanmıştı')
  })

  it('shows recipients whose message breaks a rule and approves nothing', async () => {
    const samples = [{ user_id: 42, channel: 'sms', field: 'sms_body', code: 'sms_too_long', message: '71/70' }]
    routes(() => apiError(422, 'RECIPIENT_LIMIT_EXCEEDED', { count: 3, samples }))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    expect(w.find('[data-test="approved"]').exists()).toBe(false)
    // One short sentence: no second banner, no per-recipient list, no codes.
    expect(w.find('[data-test="error"]').exists()).toBe(false)
    const notice = w.get('[data-test="approve-violations"]')
    expect(notice.attributes('data-code')).toBe('RECIPIENT_LIMIT_EXCEEDED')
    expect(notice.text()).toContain('3 alıcının mesajı karakter sınırını aşıyor')
    expect(notice.text()).not.toContain('#42')
    expect(notice.text()).not.toContain('sms_too_long')
    // The button is still there: the user can fix the content and try again.
    expect(w.find('[data-test="approve"]').exists()).toBe(true)
  })

  it('stays general when a recipient breaks a rule other than length', async () => {
    const samples = [
      { user_id: 42, channel: 'sms', field: 'sms_body', code: 'sms_too_long', message: '71/70' },
      { user_id: 43, channel: 'email', field: 'email_subject', code: 'missing_value', message: 'x' },
    ]
    routes(() => apiError(422, 'RECIPIENT_LIMIT_EXCEEDED', { count: 2, samples }))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    expect(w.get('[data-test="approve-violations"]').text()).toContain('2 alıcının mesajı kurallara uymuyor')
  })

  it('lists validation issues of a VALIDATION_FAILED rejection', async () => {
    const issues = [{ field: 'sms_body', code: 'url_not_in_brief', severity: 'error', message: 'link' }]
    routes(() => apiError(422, 'VALIDATION_FAILED', issues))
    const w = mount(ApproveStep)
    await flush()
    await w.get('[data-test="approve"]').trigger('click')
    await w.get('[data-test="confirm"]').trigger('click')
    await flush()
    const issue = w.get('[data-test="issue"]')
    expect(issue.attributes('data-code')).toBe('url_not_in_brief')
    // The browser collapses runs of spaces; compare what is displayed.
    expect(issue.text().replace(/\s+/g, ' ')).toBe('Hata! SMS: link')
    expect(issue.text()).not.toContain('url_not_in_brief')
  })

  it('cannot approve before the content is saved for the current segment', async () => {
    useCampaignStore().campaign = campaign({ status: 'segment_ready' })
    routes(() => json(200, approved()))
    const w = mount(ApproveStep)
    await flush()
    expect(w.get('[data-test="approve"]').attributes('disabled')).toBeDefined()
    expect(w.find('[data-test="approve-blocked"]').exists()).toBe(true)
  })

  it('warns before approval when the preview found violations', async () => {
    const bad: PreviewResult = {
      ...preview,
      stats: { ...preview.stats, sms: { ...preview.stats.sms!, violations: 2 } },
    }
    mockFetch({
      [`GET ${P}/content/preview`]: () => json(200, bad),
      [`GET ${P}/audience`]: () => json(200, audience),
    })
    const w = mount(ApproveStep)
    await flush()
    expect(w.get('[data-test="preview-violations"]').text()).toContain('2 alıcının')
  })

  it('an approved campaign shows its approval instead of the button', async () => {
    useCampaignStore().campaign = sending
    const { calls } = routes(() => json(200, approved()))
    const w = mount(ApproveStep)
    await flush()
    expect(w.find('[data-test="already-approved"]').exists()).toBe(true)
    expect(w.find('[data-test="approve"]').exists()).toBe(false)
    expect(calls).toHaveLength(0)
  })
})
