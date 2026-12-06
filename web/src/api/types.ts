// TypeScript mirrors of the JSON the API returns (internal/campaign,
// internal/httpapi, internal/health). Field names are the Go json tags.

export type Channel = 'sms' | 'email'
export const CHANNELS: readonly Channel[] = ['sms', 'email']

export type CampaignStatus =
  | 'draft'
  | 'segment_ready'
  | 'content_ready'
  | 'sending'
  | 'completed'
  | 'cancelled'

export interface Campaign {
  id: string
  name: string
  brief: string
  status: CampaignStatus
  channels: Channel[]
  segment: unknown | null
  segment_explanation: string | null
  segment_version: number
  sms_body: string | null
  email_subject: string | null
  email_body: string | null
  content_version: number
  approved_at: string | null
  approved_segment_version: number | null
  approved_content_version: number | null
  approved_content_hash: string | null
  audience_breakdown: Record<string, ApprovedAudience> | null
  cancelled_at: string | null
  completed_at: string | null
  created_at: string
  updated_at: string
}

export interface CreateCampaignInput {
  name: string
  brief: string
  channels: Channel[]
}

// Audience buckets (ARCHITECTURE §4.2), in the order they are checked.
export type Bucket = 'eligible' | 'no_consent' | 'missing_address' | 'invalid_address'
export const BUCKETS: readonly Bucket[] = ['eligible', 'no_consent', 'missing_address', 'invalid_address']

export type ChannelAudience = Record<Bucket, number>

export interface AudienceSample {
  user_id: number
  first_name: string
  city: string
  sms?: Bucket
  email?: Bucket
}

export interface AudienceView {
  matched: number
  channels: Partial<Record<Channel, ChannelAudience>>
  reachable_any_channel: number
  samples: AudienceSample[]
}

export interface SegmentIssue {
  path: string
  code: string
  message: string
}

export interface SegmentResult {
  segment: unknown | null
  explanation: string
  unsupported_criteria: string[]
  validation: SegmentIssue[]
  audience: AudienceView | null
  segment_version: number
  status: CampaignStatus
  saved: boolean
}

export type Severity = 'error' | 'warning'

export interface ContentIssue {
  field: string
  code: string
  severity: Severity
  message: string
}

export interface ContentResult {
  sms_body: string
  email_subject: string
  email_body: string
  validation: ContentIssue[]
  content_version: number
  status: CampaignStatus
  saved: boolean
}

export interface ContentInput {
  sms_body: string
  email_subject: string
  email_body: string
}

export type Encoding = 'GSM7' | 'UCS2'

export interface Violation {
  user_id: number
  channel: Channel
  field: string
  code: string
  message: string
}

export interface ChannelPreviewStats {
  recipients: number
  gsm7?: number
  ucs2?: number
  max_units?: number
  violations: number
  violation_samples: Violation[]
}

export interface SampleMessage {
  user_id: number
  first_name: string
  city: string
  sms?: { text: string; encoding: Encoding; units: number; limit: number; issues: ContentIssue[] }
  email?: { subject: string; body: string; issues: ContentIssue[] }
}

export interface PreviewResult {
  sample: SampleMessage | null
  stats: Partial<Record<Channel, ChannelPreviewStats>>
}

export interface ApprovedAudience extends ChannelAudience {
  matched: number
}

export interface ApproveResult {
  status: CampaignStatus
  audience: Partial<Record<Channel, ApprovedAudience>>
  deliveries_created: number
  replayed: boolean
}

export type DeliveryStatus =
  | 'pending'
  | 'leased'
  | 'in_flight'
  | 'retry_scheduled'
  | 'sent'
  | 'failed'
  | 'skipped'
  | 'cancelled'

export interface StatusCounts {
  total: number
  by_status: Partial<Record<DeliveryStatus, number>>
}

export interface Throughput {
  sent_last_minute: number
  per_second_last_10s: number
}

export interface Stats {
  campaign_id: string
  status: CampaignStatus
  channels: Partial<Record<Channel, StatusCounts>>
  totals: StatusCounts
  failed_by_reason: Record<string, number>
  skipped_by_reason: Record<string, number>
  cancelled_by_reason: Record<string, number>
  deadline_never_attempted: number
  in_progress: number
  throughput: Partial<Record<Channel, Throughput>>
  finished: boolean
  at: string
}

export interface DeliveryItem {
  id: string
  user_id: number
  channel: Channel
  recipient: string
  status: DeliveryStatus
  final_reason: string | null
  attempt_count: number
  error_count: number
  throttle_count: number
  last_error_code: string | null
  sent_at: string | null
  next_attempt_at: string
  deadline_at: string
}

export interface DeliveryPage {
  items: DeliveryItem[]
  next_cursor: string
}

export interface DeliveryFilter {
  status?: string
  channel?: string
  final_reason?: string
  cursor?: string
  limit?: number
}

export interface AttemptItem {
  attempt_no: number
  started_at: string
  finished_at: string | null
  outcome: string | null
  http_status: number | null
  error: string | null
  latency_ms: number | null
}

export type HealthState = 'healthy' | 'degraded' | 'down' | 'unknown'

export interface ChannelHealth {
  state: HealthState
  attempts: number
  success_rate: number
  throttle_rate: number
  no_response_rate: number
  p95_latency_ms: number | null
  due_deliveries: number
  lock_owner: string
  reason: string
}

export interface DeliveryHealth {
  window_seconds: number
  channels: Partial<Record<Channel, ChannelHealth>>
  at: string
}

export interface Info {
  llm_provider: string
  llm_model: string
  demo: boolean
  auth: string
}

export interface ErrorPayload {
  code: string
  message: string
  details?: unknown
}
