// Segment and content screens: what the user sees of the model's answer and
// what is sent back when they edit by hand.
import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { SegmentResult } from '@/api/types'
import ContentStep from '@/components/ContentStep.vue'
import SegmentStep from '@/components/SegmentStep.vue'
import { useCampaignStore } from '@/stores/campaign'
import { CID, apiError, campaign, flush, json, mockFetch, sseText } from './helpers'

const P = `/campaigns/${CID}`
const audience = {
  matched: 3,
  channels: { sms: { eligible: 2, no_consent: 1, missing_address: 0, invalid_address: 0 } },
  reachable_any_channel: 2,
  samples: [],
}

beforeEach(() => setActivePinia(createPinia()))
afterEach(() => vi.unstubAllGlobals())

describe('SegmentStep', () => {
  it('shows unsupported criteria and the audience of a saved proposal', async () => {
    useCampaignStore().campaign = campaign({ status: 'draft', segment: null, segment_version: 0, channels: ['sms'] })
    const res: SegmentResult = {
      segment: { field: 'city', op: 'in', values: ['istanbul'] },
      explanation: 'Şehri İstanbul olanlar',
      unsupported_criteria: ['VIP müşteriler'],
      validation: [],
      audience,
      segment_version: 1,
      status: 'segment_ready',
      saved: true,
    }
    mockFetch({
      [`POST ${P}/segment/generate`]: () => json(200, res),
      [`GET ${P}`]: () => json(200, campaign({ status: 'segment_ready', segment_version: 1, channels: ['sms'] })),
    })
    const w = mount(SegmentStep)
    await w.get('[data-test="generate"]').trigger('click')
    await flush()
    expect(w.get('[data-test="unsupported"]').text()).toContain('VIP müşteriler')
    expect(w.get('[data-test="matched"]').text()).toBe('3')
    expect(w.find('[data-test="not-saved"]').exists()).toBe(false)
  })

  it('puts a rejected proposal in the editor with its issues', async () => {
    useCampaignStore().campaign = campaign({ status: 'draft', segment: null, segment_version: 0 })
    mockFetch({
      [`POST ${P}/segment/generate`]: () =>
        json(200, {
          segment: { field: 'city', op: 'in', values: ['atlantis'] },
          explanation: '',
          unsupported_criteria: [],
          validation: [{ path: '$.values[0]', code: 'unknown_city', message: 'unknown city' }],
          audience: null,
          segment_version: 0,
          status: 'draft',
          saved: false,
        }),
    })
    const w = mount(SegmentStep)
    await w.get('[data-test="generate"]').trigger('click')
    await flush()
    expect(w.find('[data-test="not-saved"]').exists()).toBe(true)
    expect(w.get('[data-test="issue"]').attributes('data-code')).toBe('unknown_city')
    expect((w.get('[data-test="segment-json"]').element as unknown as { value: string; readOnly: boolean }).value).toContain('atlantis')
  })

  it('sends a hand edit with the base version and rejects invalid JSON locally', async () => {
    useCampaignStore().campaign = campaign({ status: 'segment_ready', segment_version: 2 })
    const { calls } = mockFetch({
      [`PUT ${P}/segment`]: () => apiError(422, 'VALIDATION_FAILED', [{ path: '$.op', code: 'bad_op', message: 'x' }]),
    })
    const w = mount(SegmentStep)
    const editor = w.get('[data-test="segment-json"]')
    await editor.setValue('{ not json')
    await w.get('[data-test="save-segment"]').trigger('click')
    await flush()
    expect(calls).toHaveLength(0)
    expect(w.get('[data-test="issue"]').attributes('data-code')).toBe('invalid_json')

    await editor.setValue('{"field":"city","op":"xx","values":["istanbul"]}')
    await w.get('[data-test="save-segment"]').trigger('click')
    await flush()
    expect(calls[0]).toMatchObject({
      method: 'PUT',
      body: { segment: { field: 'city', op: 'xx', values: ['istanbul'] }, base_segment_version: 2 },
    })
    expect(w.get('[data-test="issue"]').attributes('data-code')).toBe('bad_op')
  })

  it('an approved campaign cannot be changed', () => {
    useCampaignStore().campaign = campaign({ status: 'sending', approved_at: '2026-12-06T10:00:00Z' })
    const w = mount(SegmentStep)
    expect(w.get('[data-test="generate"]').attributes('disabled')).toBeDefined()
    expect(w.get('[data-test="segment-json"]').attributes('readonly')).toBeDefined()
    expect(w.find('[data-test="save-segment"]').exists()).toBe(false)
  })
})

describe('ContentStep', () => {
  it('fills the fields while streaming and shows a repair', async () => {
    useCampaignStore().campaign = campaign({ status: 'segment_ready', content_version: 0, channels: ['sms'] })
    const issue = { field: 'sms_body', code: 'sms_too_long', severity: 'error', message: 'too long' }
    let release: () => void = () => undefined
    mockFetch({
      [`POST ${P}/content/generate`]: () => {
        const enc = new TextEncoder()
        const body = new ReadableStream<Uint8Array>({
          start(c) {
            c.enqueue(
              enc.encode(
                sseText([
                  ['delta', { attempt: 1, partial_json: '{"sms_body":"çok uzun' }],
                  ['repair', { attempt: 2, issues: [issue] }],
                  ['delta', { attempt: 2, partial_json: '{"sms_body":"Merhaba {{first_name}}' }],
                ]),
              ),
            )
            release = () => {
              c.enqueue(
                enc.encode(
                  sseText([
                    [
                      'done',
                      {
                        sms_body: 'Merhaba {{first_name}}',
                        email_subject: '',
                        email_body: '',
                        validation: [],
                        content_version: 1,
                        status: 'content_ready',
                        saved: true,
                      },
                    ],
                  ]),
                ),
              )
              c.close()
            }
          },
        })
        return new Response(body, { headers: { 'Content-Type': 'text/event-stream' } })
      },
      [`GET ${P}`]: () => json(200, campaign({ content_version: 1, channels: ['sms'], sms_body: 'Merhaba {{first_name}}' })),
    })
    const w = mount(ContentStep)
    await w.get('[data-test="generate"]').trigger('click')
    await flush()
    const sms = w.get('[data-test="sms-body"]').element as unknown as { value: string; readOnly: boolean }
    expect(sms.value).toBe('Merhaba {{first_name}}')
    expect(sms.readOnly).toBe(true)
    expect(w.get('[data-test="repair"] [data-test="issue"]').attributes('data-code')).toBe('sms_too_long')
    expect(w.get('[data-test="attempt"]').text()).toBe('Deneme 2')

    release()
    await flush()
    expect(w.find('[data-test="attempt"]').exists()).toBe(false)
    expect(useCampaignStore().campaign?.content_version).toBe(1)
    expect(w.get('[data-test="next"]').attributes('disabled')).toBeUndefined()
    w.unmount()
  })

  it('saves a hand edit with the base version and shows rejected issues', async () => {
    useCampaignStore().campaign = campaign({ status: 'content_ready', content_version: 3, channels: ['sms'] })
    const { calls } = mockFetch({
      [`PUT ${P}/content`]: () =>
        apiError(422, 'VALIDATION_FAILED', [
          { field: 'sms_body', code: 'coupon_not_in_brief', severity: 'error', message: 'kupon' },
        ]),
    })
    const w = mount(ContentStep)
    await w.get('[data-test="sms-body"]').setValue('Kod: INDIRIM99')
    expect(w.get('[data-test="next"]').attributes('disabled')).toBeDefined() // unsaved edits block moving on
    await w.get('[data-test="save-content"]').trigger('click')
    await flush()
    expect(calls[0]!.body).toEqual({
      sms_body: 'Kod: INDIRIM99',
      email_subject: 'Sepetin',
      email_body: 'Merhaba {{first_name}}',
      base_content_version: 3,
    })
    expect(w.get('[data-test="issue"]').attributes('data-code')).toBe('coupon_not_in_brief')
    expect(w.get('[data-test="error"]').attributes('data-code')).toBe('VALIDATION_FAILED')
  })
})
