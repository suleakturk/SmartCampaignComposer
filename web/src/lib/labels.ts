// Turkish labels for the stable codes the API returns. Unknown codes are
// shown as they are, so a new backend code is visible rather than hidden.

import type { Bucket, CampaignStatus, Channel, DeliveryStatus, HealthState } from '@/api/types'

export const CHANNEL_LABELS: Record<Channel, string> = { sms: 'SMS', email: 'E-posta' }

// Message fields named in content issues.
export const FIELD_LABELS: Record<string, string> = {
  sms_body: 'SMS',
  email_subject: 'E-posta konusu',
  email_body: 'E-posta gövdesi',
}

export const BUCKET_LABELS: Record<Bucket, string> = {
  eligible: 'Uygun',
  no_consent: 'İzin yok',
  missing_address: 'Adres eksik',
  invalid_address: 'Adres geçersiz',
}

export const CAMPAIGN_STATUS_LABELS: Record<CampaignStatus, string> = {
  draft: 'Taslak',
  segment_ready: 'Kitle hazır',
  content_ready: 'İçerik hazır',
  sending: 'Gönderiliyor',
  completed: 'Tamamlandı',
  cancelled: 'İptal edildi',
}

export const DELIVERY_STATUS_LABELS: Record<DeliveryStatus, string> = {
  pending: 'Bekliyor',
  leased: 'Alındı',
  in_flight: 'Gönderimde',
  retry_scheduled: 'Yeniden denenecek',
  sent: 'Gönderildi',
  failed: 'Başarısız',
  skipped: 'Atlandı',
  cancelled: 'İptal',
}

export const HEALTH_LABELS: Record<HealthState, string> = {
  healthy: 'Sağlıklı',
  degraded: 'Zayıf',
  down: 'Çalışmıyor',
  unknown: 'Bilinmiyor',
}

// Failure reasons in display order (ARCHITECTURE §7.7, §11). The deadline is
// last and styled apart: it is a time-out, not a rejection by the provider.
export const DEADLINE_REASON = 'retry_deadline_exceeded'

export interface ReasonInfo {
  label: string
  tone: 'danger' | 'deadline' | 'muted'
}

export const FAILED_REASONS: Record<string, ReasonInfo> = {
  rejected: { label: 'Reddedildi', tone: 'danger' },
  attempts_exhausted: { label: 'Deneme hakkı tükendi', tone: 'danger' },
  throttle_exhausted: { label: '429 sınırı tükendi', tone: 'danger' },
  retries_exhausted: { label: 'Hata sınırı tükendi', tone: 'danger' },
  [DEADLINE_REASON]: { label: 'Süre aşımı', tone: 'deadline' },
}

export const OTHER_REASONS: Record<string, string> = {
  consent_revoked: 'İzin geri alındı',
  campaign_cancelled: 'Kampanya iptal edildi',
  cancelled_outcome_unknown: 'İptal, sonucu belirsiz',
  sent: 'Gönderildi',
}

export function reasonLabel(code: string): string {
  return FAILED_REASONS[code]?.label ?? OTHER_REASONS[code] ?? code
}

// Error codes from the API (DECISIONS D-21) with a short Turkish hint.
export const ERROR_HINTS: Record<string, string> = {
  NOT_FOUND: 'Kampanya bulunamadı.',
  BAD_REQUEST: 'İstek geçersiz.',
  INVALID_STATE: 'Kampanya bu işlem için uygun durumda değil.',
  VERSION_MISMATCH: 'Kampanya başka bir yerde değişti; güncel hali yüklendi.',
  ALREADY_APPROVED: 'Kampanya farklı sürümlerle zaten onaylanmış.',
  VALIDATION_FAILED: 'Doğrulama hatası var.',
  RECIPIENT_LIMIT_EXCEEDED: 'Bazı alıcıların mesajı kuralları aşıyor; hiçbir şey onaylanmadı.',
  EMPTY_AUDIENCE: 'Hiçbir kanalda uygun alıcı yok.',
  LLM_FAILED: 'Model yanıtı alınamadı.',
  LLM_TIMEOUT: 'Model zaman aşımına uğradı.',
  NETWORK: 'Sunucuya ulaşılamadı.',
  INTERNAL: 'Sunucu hatası.',
}

const numberFormat = new Intl.NumberFormat('tr-TR')

export function fmt(n: number): string {
  return numberFormat.format(n)
}
