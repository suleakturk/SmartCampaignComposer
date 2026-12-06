// Comparing the audience the user saw before approving with the real numbers
// the approval transaction counted (ARCHITECTURE §11 step 4). Data can change
// between the preview and the click (consents, addresses, events), so the
// approval answer is the truth and any difference is shown.

import { BUCKETS, type ApproveResult, type AudienceView, type Bucket, type Channel } from '@/api/types'

export interface BucketDiff {
  channel: Channel
  bucket: Bucket
  previewed: number
  approved: number
}

export function audienceDiff(preview: AudienceView | null, approved: ApproveResult['audience']): BucketDiff[] {
  if (!preview) return []
  const out: BucketDiff[] = []
  for (const [ch, real] of Object.entries(approved) as [Channel, ApproveResult['audience'][Channel]][]) {
    if (!real) continue
    const seen = preview.channels[ch]
    for (const b of BUCKETS) {
      const previewed = seen ? seen[b] : 0
      if (previewed !== real[b]) out.push({ channel: ch, bucket: b, previewed, approved: real[b] })
    }
  }
  return out
}

// Violation details of RECIPIENT_LIMIT_EXCEEDED: {count, samples}.
export interface RecipientViolations {
  count: number
  samples: { user_id: number; channel: string; field: string; code: string; message: string }[]
}

export function recipientViolations(details: unknown): RecipientViolations | null {
  if (typeof details !== 'object' || details === null) return null
  const d = details as Partial<RecipientViolations>
  if (typeof d.count !== 'number' || !Array.isArray(d.samples)) return null
  return { count: d.count, samples: d.samples }
}

// Issue lists come as the details of VALIDATION_FAILED.
export function issueList<T extends { code: string; message: string }>(details: unknown): T[] {
  if (!Array.isArray(details)) return []
  return details.filter(
    (x): x is T => typeof x === 'object' && x !== null && typeof (x as T).code === 'string',
  )
}
