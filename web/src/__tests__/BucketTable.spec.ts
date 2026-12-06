import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import type { AudienceView } from '@/api/types'
import BucketTable from '@/components/BucketTable.vue'

const audience: AudienceView = {
  matched: 412,
  channels: {
    sms: { eligible: 301, no_consent: 88, missing_address: 17, invalid_address: 6 },
    email: { eligible: 344, no_consent: 51, missing_address: 12, invalid_address: 5 },
  },
  reachable_any_channel: 389,
  samples: [
    { user_id: 17, first_name: 'Ayşe', city: 'İstanbul', sms: 'eligible', email: 'missing_address' },
    { user_id: 18, first_name: 'Can', city: 'İstanbul', sms: 'no_consent', email: 'eligible' },
  ],
}

function cell(w: ReturnType<typeof mount>, ch: string, bucket: string) {
  return w.get(`tbody tr[data-channel="${ch}"] td[data-bucket="${bucket}"]`).text()
}

describe('BucketTable', () => {
  it('shows the four buckets per channel in check order', () => {
    const w = mount(BucketTable, { props: { audience, channels: ['sms', 'email'] } })
    expect(w.findAll('thead th[data-bucket]').map((th) => th.attributes('data-bucket'))).toEqual([
      'eligible',
      'no_consent',
      'missing_address',
      'invalid_address',
    ])
    expect(w.findAll('thead th[data-bucket]').map((th) => th.text())).toEqual([
      'Uygun',
      'İzin yok',
      'Adres eksik',
      'Adres geçersiz',
    ])
    expect(cell(w, 'sms', 'eligible')).toBe('301')
    expect(cell(w, 'sms', 'no_consent')).toBe('88')
    expect(cell(w, 'email', 'missing_address')).toBe('12')
    expect(cell(w, 'email', 'invalid_address')).toBe('5')
  })

  it('each row adds up to the matched count', () => {
    const w = mount(BucketTable, { props: { audience, channels: ['sms', 'email'] } })
    expect(w.get('[data-test="matched"]').text()).toBe('412')
    expect(w.get('[data-test="reachable"]').text()).toBe('389')
    for (const tr of w.findAll('tbody tr[data-channel]')) {
      expect(tr.get('[data-test="sum"]').text()).toBe('412')
    }
    expect(w.find('[data-test="inconsistent"]').exists()).toBe(false)
  })

  it('flags a row whose buckets do not add up', () => {
    const broken: AudienceView = {
      ...audience,
      channels: { sms: { eligible: 300, no_consent: 88, missing_address: 17, invalid_address: 6 } },
    }
    const w = mount(BucketTable, { props: { audience: broken, channels: ['sms'] } })
    expect(w.get('[data-test="sum"]').text()).toBe('411')
    expect(w.get('[data-test="sum"]').classes()).toContain('is-inconsistent')
    expect(w.find('[data-test="inconsistent"]').exists()).toBe(true)
  })

  it('shows only the campaign channels', () => {
    const w = mount(BucketTable, { props: { audience, channels: ['email'] } })
    expect(w.findAll('tbody tr[data-channel]').map((tr) => tr.attributes('data-channel'))).toEqual(['email'])
  })

  it('formats large numbers in Turkish and lists sample users with their bucket', () => {
    const big: AudienceView = {
      ...audience,
      matched: 12400,
      channels: { sms: { eligible: 12000, no_consent: 400, missing_address: 0, invalid_address: 0 } },
    }
    const w = mount(BucketTable, { props: { audience: big, channels: ['sms'] } })
    expect(w.get('[data-test="matched"]').text()).toBe('12.400')
    const samples = w.findAll('[data-test="sample"]')
    expect(samples).toHaveLength(2)
    expect(samples[0]!.get('td[data-channel="sms"]').text()).toBe('Uygun')
    expect(samples[1]!.get('td[data-channel="sms"]').text()).toBe('İzin yok')
  })
})
