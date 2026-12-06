// Failure reason breakdown (ARCHITECTURE §7.7.1, §11): the deadline is shown
// apart from rejections, with its never-attempted part, and every reason
// opens the filtered delivery list.
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import FailureBreakdown from '@/components/FailureBreakdown.vue'
import { failureRows, summaryLine, totalFailed } from '@/lib/stats'
import { stats } from './helpers'

const s = stats({
  failed_by_reason: {
    rejected: 3,
    throttle_exhausted: 1,
    retries_exhausted: 2,
    retry_deadline_exceeded: 5,
  },
  deadline_never_attempted: 4,
  cancelled_by_reason: { campaign_cancelled: 7, cancelled_outcome_unknown: 1 },
  skipped_by_reason: { consent_revoked: 2 },
  totals: { total: 1270, by_status: { sent: 1240, failed: 11, cancelled: 8, skipped: 2 } },
})

describe('failure rows', () => {
  it('keeps the deadline out of the rejection list and shows zero counts', () => {
    const rows = failureRows(s)
    expect(rows.map((r) => [r.reason, r.count])).toEqual([
      ['rejected', 3],
      ['attempts_exhausted', 0],
      ['throttle_exhausted', 1],
      ['retries_exhausted', 2],
    ])
    expect(totalFailed(s)).toBe(11)
  })

  it('shows a reason the UI does not know instead of hiding it', () => {
    const rows = failureRows(stats({ failed_by_reason: { new_reason: 2 } }))
    expect(rows.at(-1)).toMatchObject({ reason: 'new_reason', label: 'new_reason', count: 2 })
  })

  it('summarises a finished campaign with the deadline part', () => {
    expect(summaryLine(s)).toBe('1.240 gönderildi · 11 başarısız (5 süre aşımı) · 2 atlandı · 8 iptal')
    expect(summaryLine(stats({ totals: { total: 3, by_status: { sent: 3 } } }))).toBe('3 gönderildi · 0 başarısız')
  })
})

describe('FailureBreakdown', () => {
  it('shows the deadline in its own card, styled apart, with the never-attempted part', () => {
    const w = mount(FailureBreakdown, { props: { stats: s } })
    const failed = w.get('[data-test="failed-card"]')
    expect(failed.get('[data-test="failed-total"]').text()).toBe('11')
    expect(failed.find('[data-reason="retry_deadline_exceeded"]').exists()).toBe(false)
    expect(failed.get('[data-reason="rejected"] [data-test="count"]').text()).toBe('3')
    expect(failed.get('[data-reason="rejected"]').classes()).toContain('tone-danger')

    const deadline = w.get('[data-test="deadline-card"]')
    expect(deadline.classes()).toContain('breakdown__card--deadline')
    expect(deadline.get('[data-test="count"]').text()).toBe('5')
    expect(deadline.get('[data-test="never-attempted"]').text()).toBe('4')
    expect(deadline.text()).toContain('Süre aşımı')
  })

  it('opens the list filtered by the clicked reason', async () => {
    const w = mount(FailureBreakdown, { props: { stats: s } })
    await w.get('[data-test="deadline-link"]').trigger('click')
    await w.get('[data-reason="rejected"] button').trigger('click')
    await w.get('[data-reason="cancelled_outcome_unknown"] button').trigger('click')
    await w.get('[data-reason="consent_revoked"] button').trigger('click')
    expect(w.emitted('select')).toEqual([
      [{ status: 'failed', final_reason: 'retry_deadline_exceeded' }],
      [{ status: 'failed', final_reason: 'rejected' }],
      [{ status: 'cancelled', final_reason: 'cancelled_outcome_unknown' }],
      [{ status: 'skipped', final_reason: 'consent_revoked' }],
    ])
  })

  it('a reason with no deliveries cannot be opened', () => {
    const w = mount(FailureBreakdown, { props: { stats: s } })
    expect(w.get('[data-reason="attempts_exhausted"] button').attributes('disabled')).toBeDefined()
    const empty = mount(FailureBreakdown, { props: { stats: stats() } })
    expect(empty.get('[data-test="deadline-link"]').attributes('disabled')).toBeDefined()
  })

  it('marks ambiguous cancellations and explains them', () => {
    const w = mount(FailureBreakdown, { props: { stats: s } })
    const other = w.get('[data-test="other-card"]')
    expect(other.get('[data-reason="cancelled_outcome_unknown"]').classes()).toContain('tone-warn')
    expect(other.text()).toContain('İptal, sonucu belirsiz')
    expect(other.text()).toContain('sağlayıcıya ulaşmış olabilir')
  })

  it('zero cancellation rows are shown but cannot be opened and need no explanation', () => {
    const zero = stats({ cancelled_by_reason: { campaign_cancelled: 0, cancelled_outcome_unknown: 0 } })
    const w = mount(FailureBreakdown, { props: { stats: zero } })
    const other = w.get('[data-test="other-card"]')
    expect(other.get('[data-reason="cancelled_outcome_unknown"] button').attributes('disabled')).toBeDefined()
    expect(other.get('[data-reason="cancelled_outcome_unknown"]').classes()).not.toContain('tone-warn')
    expect(other.text()).not.toContain('sağlayıcıya ulaşmış olabilir')
  })
})
