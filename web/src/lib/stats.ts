// Shaping GET /campaigns/{id}/stats for the dashboard (ARCHITECTURE §7.7.1,
// §11). The failure breakdown is campaign-wide: the API returns
// failed_by_reason for the whole campaign, not per channel.

import type { Stats } from '@/api/types'
import { DEADLINE_REASON, FAILED_REASONS, fmt, reasonLabel, type ReasonInfo } from './labels'

export interface ReasonRow extends ReasonInfo {
  reason: string
  count: number
}

// failureRows lists every failure reason in a fixed order (known reasons
// first, zero counts included, then any reason the UI does not know yet),
// except the deadline, which has its own card.
export function failureRows(stats: Stats): ReasonRow[] {
  const by = stats.failed_by_reason ?? {}
  const rows: ReasonRow[] = []
  for (const [reason, info] of Object.entries(FAILED_REASONS)) {
    if (reason === DEADLINE_REASON) continue
    rows.push({ reason, ...info, count: by[reason] ?? 0 })
  }
  for (const [reason, count] of Object.entries(by)) {
    if (reason in FAILED_REASONS) continue
    rows.push({ reason, label: reasonLabel(reason), tone: 'danger', count })
  }
  return rows
}

export interface DeadlineSummary {
  count: number
  neverAttempted: number
}

export function deadlineSummary(stats: Stats): DeadlineSummary {
  return {
    count: stats.failed_by_reason?.[DEADLINE_REASON] ?? 0,
    neverAttempted: stats.deadline_never_attempted ?? 0,
  }
}

export function totalFailed(stats: Stats): number {
  return Object.values(stats.failed_by_reason ?? {}).reduce((s, n) => s + n, 0)
}

export function countOf(stats: Stats, status: string): number {
  return (stats.totals.by_status as Record<string, number | undefined>)[status] ?? 0
}

// summaryLine is the one-line result of a finished campaign, for example
// "1.240 gönderildi · 12 başarısız (5 süre aşımı)".
export function summaryLine(stats: Stats): string {
  const parts = [`${fmt(countOf(stats, 'sent'))} gönderildi`]
  const failed = totalFailed(stats)
  const deadline = deadlineSummary(stats).count
  parts.push(`${fmt(failed)} başarısız${deadline > 0 ? ` (${fmt(deadline)} süre aşımı)` : ''}`)
  const skipped = countOf(stats, 'skipped')
  if (skipped > 0) parts.push(`${fmt(skipped)} atlandı`)
  const cancelled = countOf(stats, 'cancelled')
  if (cancelled > 0) parts.push(`${fmt(cancelled)} iptal`)
  return parts.join(' · ')
}
