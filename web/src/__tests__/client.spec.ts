import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, api } from '@/api/client'
import { CID, apiError, json, mockFetch } from './helpers'

afterEach(() => vi.unstubAllGlobals())

describe('api client', () => {
  it('turns the error body into an ApiError with code, status and details', async () => {
    mockFetch({ [`GET /campaigns/${CID}`]: () => apiError(404, 'NOT_FOUND', { id: CID }) })
    const err = await api.getCampaign(CID).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ code: 'NOT_FOUND', status: 404, details: { id: CID } })
  })

  it('a body that is not the API error format is a NETWORK error with the status', async () => {
    mockFetch({ [`GET /campaigns/${CID}`]: () => new Response('<html>Bad Gateway</html>', { status: 502 }) })
    const err = await api.getCampaign(CID).catch((e: unknown) => e)
    expect(err).toMatchObject({ code: 'NETWORK', status: 502 })
  })

  it('an unreachable server is a NETWORK error', async () => {
    vi.stubGlobal('fetch', vi.fn(() => Promise.reject(new TypeError('fetch failed'))))
    const err = await api.getCampaign(CID).catch((e: unknown) => e)
    expect(err).toMatchObject({ code: 'NETWORK', status: 0 })
  })

  it('sends JSON bodies and builds query strings without empty values', async () => {
    const { calls } = mockFetch({
      [`PUT /campaigns/${CID}/content`]: () => json(200, {}),
      [`GET /campaigns/${CID}/deliveries`]: () => json(200, { items: [], next_cursor: '' }),
    })
    await api.putContent(CID, { sms_body: 'a', email_subject: '', email_body: '' }, 3)
    await api.deliveries(CID, { status: 'failed', final_reason: 'retry_deadline_exceeded', cursor: undefined, limit: 50 })
    expect(calls[0]!.body).toEqual({ sms_body: 'a', email_subject: '', email_body: '', base_content_version: 3 })
    expect(calls[1]!.url).toBe(
      `/api/v1/campaigns/${CID}/deliveries?status=failed&final_reason=retry_deadline_exceeded&limit=50`,
    )
  })
})
