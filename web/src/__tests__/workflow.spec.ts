import { describe, expect, it } from 'vitest'
import { defaultStep, editable, formatRoute, parseRoute, stepAvailable } from '@/workflow'
import { CID, campaign } from './helpers'

describe('steps follow the campaign state machine', () => {
  it('without a campaign only the brief is open', () => {
    expect(stepAvailable('brief', null)).toBe(true)
    expect(stepAvailable('segment', null)).toBe(false)
    expect(defaultStep(null)).toBe('brief')
  })

  it.each([
    ['draft', { status: 'draft', segment_version: 0, content_version: 0 }, 'segment', ['brief', 'segment']],
    ['segment_ready', { status: 'segment_ready', content_version: 0 }, 'content', ['brief', 'segment', 'content']],
    ['content_ready', {}, 'approve', ['brief', 'segment', 'content', 'approve']],
    [
      'sending',
      { status: 'sending', approved_at: '2026-12-06T10:00:00Z' },
      'monitor',
      ['brief', 'segment', 'content', 'approve', 'monitor'],
    ],
  ] as const)('%s', (_name, over, def, open) => {
    const c = campaign(over)
    expect(defaultStep(c)).toBe(def)
    const all = ['brief', 'segment', 'content', 'approve', 'monitor'] as const
    expect(all.filter((s) => stepAvailable(s, c))).toEqual(open)
  })

  it('the definition is editable only before approval', () => {
    expect(editable(campaign({ status: 'content_ready' }))).toBe(true)
    expect(editable(campaign({ status: 'sending' }))).toBe(false)
    expect(editable(campaign({ status: 'cancelled' }))).toBe(false)
    expect(editable(null)).toBe(false)
  })
})

describe('hash route', () => {
  it('round-trips campaign and step', () => {
    const hash = formatRoute({ campaignId: CID, step: 'content' })
    expect(hash).toBe(`#/campaigns/${CID}/content`)
    expect(parseRoute(hash)).toEqual({ campaignId: CID, step: 'content' })
  })

  it('ignores an unknown step and anything that is not a campaign route', () => {
    expect(parseRoute(`#/campaigns/${CID}/nope`)).toEqual({ campaignId: CID, step: null })
    expect(parseRoute(`#/campaigns/${CID}`)).toEqual({ campaignId: CID, step: null })
    expect(parseRoute('#/campaigns/not-a-uuid')).toEqual({ campaignId: null, step: null })
    expect(parseRoute('')).toEqual({ campaignId: null, step: null })
    expect(formatRoute({ campaignId: null, step: 'segment' })).toBe('#/')
  })
})
