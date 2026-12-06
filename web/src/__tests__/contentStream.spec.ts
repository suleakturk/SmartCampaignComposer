// SSE store of content generation: event order, chunking, repair, errors
// before and during the stream, a cut stream and stopping.
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ContentResult } from '@/api/types'
import { useCampaignStore } from '@/stores/campaign'
import { useContentStreamStore } from '@/stores/contentStream'
import { CID, apiError, campaign, flush, json, mockFetch, sseResponse, sseText } from './helpers'

const GEN = `POST /campaigns/${CID}/content/generate`
const GET = `GET /campaigns/${CID}`

function done(over: Partial<ContentResult> = {}): ContentResult {
  return {
    sms_body: 'Merhaba {{first_name}}',
    email_subject: 'Sepetin',
    email_body: 'Gövde',
    validation: [],
    content_version: 4,
    status: 'content_ready',
    saved: true,
    ...over,
  }
}

beforeEach(() => {
  setActivePinia(createPinia())
  useCampaignStore().campaign = campaign({ status: 'segment_ready', content_version: 3 })
})
afterEach(() => vi.unstubAllGlobals())

describe('content stream store', () => {
  it('shows the text as it arrives and applies the final answer', async () => {
    const text = sseText([
      ['delta', { attempt: 1, partial_json: '{"sms_body":"Mer' }],
      ['delta', { attempt: 1, partial_json: 'haba"' }],
      ['validation', { valid: true, saved: true, issues: [] }],
      ['done', done()],
    ])
    // Split the stream inside an event to prove chunking does not matter.
    const { calls } = mockFetch({
      [GEN]: () => sseResponse([text.slice(0, 37), text.slice(37, 90), text.slice(90)]),
      [GET]: () => json(200, campaign({ content_version: 4 })),
    })
    const gen = useContentStreamStore()
    const seen: string[] = []
    gen.$subscribe(() => {
      if (gen.fields.sms_body !== undefined && seen.at(-1) !== gen.fields.sms_body) seen.push(gen.fields.sms_body)
    }, { flush: 'sync' })
    await gen.start(CID)

    expect(seen.slice(0, 2)).toEqual(['Mer', 'Merhaba'])
    expect(gen.phase).toBe('done')
    expect(gen.valid).toBe(true)
    expect(gen.result?.content_version).toBe(4)
    // The saved answer reloads the campaign so its versions are current.
    expect(calls.map((c) => `${c.method} ${c.url}`)).toEqual([
      `POST /api/v1/campaigns/${CID}/content/generate`,
      `GET /api/v1/campaigns/${CID}`,
    ])
    expect(useCampaignStore().campaign?.content_version).toBe(4)
  })

  it('starts the text over on repair and keeps the reasons', () => {
    const gen = useContentStreamStore()
    gen.handleEvent({ event: 'delta', data: JSON.stringify({ attempt: 1, partial_json: '{"sms_body":"çok uzun' }) })
    expect(gen.fields.sms_body).toBe('çok uzun')
    const issue = { field: 'sms_body', code: 'sms_too_long', severity: 'error', message: 'too long' }
    gen.handleEvent({ event: 'repair', data: JSON.stringify({ attempt: 2, issues: [issue] }) })
    expect(gen.attempt).toBe(2)
    expect(gen.fields).toEqual({})
    expect(gen.raw).toBe('')
    expect(gen.repairs).toEqual([{ attempt: 2, issues: [issue] }])
    gen.handleEvent({ event: 'delta', data: JSON.stringify({ attempt: 2, partial_json: '{"sms_body":"kısa"}' }) })
    expect(gen.fields.sms_body).toBe('kısa')
  })

  it('a delta of a new attempt replaces the old text even without a repair event', () => {
    const gen = useContentStreamStore()
    gen.handleEvent({ event: 'delta', data: JSON.stringify({ attempt: 1, partial_json: '{"sms_body":"eski' }) })
    gen.handleEvent({ event: 'delta', data: JSON.stringify({ attempt: 2, partial_json: '{"sms_body":"yeni' }) })
    expect(gen.fields.sms_body).toBe('yeni')
  })

  it('keeps an invalid answer unsaved for hand correction', async () => {
    const issue = { field: 'sms_body', code: 'url_not_in_brief', severity: 'error' as const, message: 'x' }
    mockFetch({
      [GEN]: () =>
        sseResponse([
          sseText([
            ['validation', { valid: false, saved: false, issues: [issue] }],
            ['done', done({ saved: false, sms_body: 'bkz. evil.com', validation: [issue], content_version: 3 })],
          ]),
        ]),
    })
    const gen = useContentStreamStore()
    await gen.start(CID)
    const store = useCampaignStore()
    expect(gen.phase).toBe('done')
    expect(gen.valid).toBe(false)
    expect(store.unsavedContent?.sms_body).toBe('bkz. evil.com')
    expect(store.contentIssues).toEqual([issue])
  })

  it('an error before the stream starts is a normal API error', async () => {
    mockFetch({ [GEN]: () => apiError(409, 'INVALID_STATE') })
    const gen = useContentStreamStore()
    await gen.start(CID)
    expect(gen.phase).toBe('error')
    expect(gen.error?.code).toBe('INVALID_STATE')
    expect(gen.error?.status).toBe(409)
  })

  it('an error event during the stream ends it with that error', async () => {
    mockFetch({
      [GEN]: () =>
        sseResponse([
          sseText([
            ['delta', { attempt: 1, partial_json: '{"sms' }],
            ['error', { code: 'LLM_TIMEOUT', message: 'timeout' }],
          ]),
        ]),
    })
    const gen = useContentStreamStore()
    await gen.start(CID)
    expect(gen.phase).toBe('error')
    expect(gen.error?.code).toBe('LLM_TIMEOUT')
    expect(useCampaignStore().unsavedContent).toBeNull()
  })

  it('a stream that ends without done is an error, not a success', async () => {
    mockFetch({ [GEN]: () => sseResponse([sseText([['delta', { attempt: 1, partial_json: '{"sms_body":"ya' }]])]) })
    const gen = useContentStreamStore()
    await gen.start(CID)
    expect(gen.phase).toBe('error')
    expect(gen.error?.code).toBe('NETWORK')
  })

  it('stop() aborts the request and returns to idle', async () => {
    mockFetch({
      [GEN]: (_c, init) => sseResponse([sseText([['delta', { attempt: 1, partial_json: '{"sms_body":"a' }]])], init, true),
    })
    const gen = useContentStreamStore()
    const running = gen.start(CID)
    await flush()
    expect(gen.phase).toBe('streaming')
    expect(gen.fields.sms_body).toBe('a')
    gen.stop()
    await running
    expect(gen.phase).toBe('idle')
    expect(gen.error).toBeNull()
  })
})
