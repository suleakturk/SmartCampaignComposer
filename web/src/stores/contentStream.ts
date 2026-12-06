// State of one content generation stream (POST .../content/generate, SSE).
// Events (internal/httpapi generateContent):
//   delta      {attempt, partial_json}  next fragment of the attempt's tool input
//   repair     {attempt, issues}        the previous attempt failed validation; attempt starts over
//   validation {valid, saved, issues}
//   done       ContentResult            the final, server-validated answer
//   error      {code, message, details} the generation failed after the stream started
// The text shown while streaming is display only; `done` is what counts.

import { defineStore } from 'pinia'
import { ref } from 'vue'
import { ApiError, NETWORK_ERROR, api } from '@/api/client'
import type { SSEEvent } from '@/api/sse'
import type { ContentIssue, ContentResult, ErrorPayload } from '@/api/types'
import { extractStringFields, type PartialFields } from '@/lib/partialJson'
import { useCampaignStore } from './campaign'

export type StreamPhase = 'idle' | 'streaming' | 'done' | 'error'

export interface RepairNote {
  attempt: number
  issues: ContentIssue[]
}

export const useContentStreamStore = defineStore('contentStream', () => {
  const phase = ref<StreamPhase>('idle')
  const attempt = ref(0)
  const raw = ref('')
  const fields = ref<PartialFields>({})
  const repairs = ref<RepairNote[]>([])
  const valid = ref<boolean | null>(null)
  const result = ref<ContentResult | null>(null)
  const error = ref<ApiError | null>(null)
  let controller: AbortController | null = null

  function clear() {
    phase.value = 'idle'
    attempt.value = 0
    raw.value = ''
    fields.value = {}
    repairs.value = []
    valid.value = null
    result.value = null
    error.value = null
  }

  function parse<T>(ev: SSEEvent): T | null {
    try {
      return JSON.parse(ev.data) as T
    } catch {
      return null
    }
  }

  // handleEvent applies one SSE event. Exposed for tests.
  function handleEvent(ev: SSEEvent) {
    switch (ev.event) {
      case 'delta': {
        const d = parse<{ attempt: number; partial_json: string }>(ev)
        if (!d) return
        if (d.attempt !== attempt.value) {
          // A new attempt: its text replaces the previous one.
          attempt.value = d.attempt
          raw.value = ''
        }
        raw.value += d.partial_json
        fields.value = extractStringFields(raw.value)
        return
      }
      case 'repair': {
        const d = parse<{ attempt: number; issues: ContentIssue[] }>(ev)
        if (!d) return
        repairs.value = [...repairs.value, { attempt: d.attempt, issues: d.issues ?? [] }]
        attempt.value = d.attempt
        raw.value = ''
        fields.value = {}
        return
      }
      case 'validation': {
        const d = parse<{ valid: boolean }>(ev)
        if (d) valid.value = d.valid
        return
      }
      case 'done': {
        const d = parse<ContentResult>(ev)
        if (!d) return
        result.value = d
        fields.value = { sms_body: d.sms_body, email_subject: d.email_subject, email_body: d.email_body }
        phase.value = 'done'
        return
      }
      case 'error': {
        const d = parse<ErrorPayload>(ev)
        error.value = new ApiError(200, d ?? { code: NETWORK_ERROR, message: 'Akış hatası' })
        phase.value = 'error'
        return
      }
    }
  }

  // start runs a generation to its end. A failure before the stream started
  // (wrong state, unknown campaign) arrives as a JSON error and ends here as
  // well, in `error`.
  async function start(campaignId: string) {
    stop()
    clear()
    phase.value = 'streaming'
    const ctl = new AbortController()
    controller = ctl
    try {
      await api.generateContent(campaignId, handleEvent, ctl.signal)
      if (phase.value === 'streaming') {
        error.value = new ApiError(0, { code: NETWORK_ERROR, message: 'Akış sonuç gelmeden kesildi' })
        phase.value = 'error'
      }
    } catch (err) {
      if (ctl.signal.aborted) {
        phase.value = 'idle'
        return
      }
      error.value =
        err instanceof ApiError ? err : new ApiError(0, { code: NETWORK_ERROR, message: 'Akış okunamadı' })
      phase.value = 'error'
    } finally {
      if (controller === ctl) controller = null
    }
    if (result.value) await useCampaignStore().applyContentResult(result.value)
  }

  function stop() {
    controller?.abort()
    controller = null
  }

  return { phase, attempt, raw, fields, repairs, valid, result, error, clear, handleEvent, start, stop }
})
