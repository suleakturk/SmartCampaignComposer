// The open campaign and every definition step: brief, segment, audience,
// content, preview and approval. Versions always come from the last campaign
// the server returned; a VERSION_MISMATCH reloads it, so the next action uses
// the current versions and the user sees what changed.

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { ApiError, api } from '@/api/client'
import type {
  ApproveResult,
  AudienceView,
  Campaign,
  ContentInput,
  ContentIssue,
  ContentResult,
  CreateCampaignInput,
  PreviewResult,
  SegmentIssue,
  SegmentResult,
} from '@/api/types'
import { issueList } from '@/lib/approval'

export const useCampaignStore = defineStore('campaign', () => {
  const campaign = ref<Campaign | null>(null)
  const campaigns = ref<Campaign[]>([])

  // Last segment answer. unsupported_criteria is not stored by the server
  // (D-21), so it lives only here and is lost on reload.
  const segmentResult = ref<SegmentResult | null>(null)
  const segmentIssues = ref<SegmentIssue[]>([])
  const audience = ref<AudienceView | null>(null)

  const contentIssues = ref<ContentIssue[]>([])
  // An invalid generated proposal (saved: false) to correct by hand.
  const unsavedContent = ref<ContentInput | null>(null)

  const preview = ref<PreviewResult | null>(null)
  // The audience shown when the user pressed approve, for the difference.
  const approvedFrom = ref<AudienceView | null>(null)
  const approveResult = ref<ApproveResult | null>(null)

  const busy = ref<string | null>(null)
  const error = ref<ApiError | null>(null)

  const id = computed(() => campaign.value?.id ?? null)

  function reset() {
    campaign.value = null
    segmentResult.value = null
    segmentIssues.value = []
    audience.value = null
    contentIssues.value = []
    unsavedContent.value = null
    preview.value = null
    approvedFrom.value = null
    approveResult.value = null
    error.value = null
  }

  // run wraps an action: one busy label at a time, errors kept in `error`.
  // A VERSION_MISMATCH reloads the campaign before the error is shown.
  async function run<T>(label: string, fn: () => Promise<T>): Promise<T | undefined> {
    busy.value = label
    error.value = null
    try {
      return await fn()
    } catch (err) {
      if (!(err instanceof ApiError)) throw err
      error.value = err
      if (err.code === 'VERSION_MISMATCH' && campaign.value) {
        try {
          campaign.value = await api.getCampaign(campaign.value.id)
        } catch {
          // keep the first error
        }
      }
      return undefined
    } finally {
      busy.value = null
    }
  }

  function requireId(): string {
    if (!campaign.value) throw new Error('no campaign is open')
    return campaign.value.id
  }

  async function loadList() {
    await run('list', async () => {
      campaigns.value = (await api.listCampaigns()).items
    })
  }

  async function open(campaignId: string) {
    if (campaign.value?.id !== campaignId) reset()
    await run('load', async () => {
      campaign.value = await api.getCampaign(campaignId)
      if (campaign.value.segment_version > 0) audience.value = await api.audience(campaignId)
    })
  }

  async function create(input: CreateCampaignInput): Promise<Campaign | undefined> {
    return run('create', async () => {
      reset()
      campaign.value = await api.createCampaign(input)
      return campaign.value
    })
  }

  async function reload() {
    const cid = requireId()
    campaign.value = await api.getCampaign(cid)
  }

  async function generateSegment() {
    const cid = requireId()
    await run('segment', async () => {
      const res = await api.generateSegment(cid)
      segmentResult.value = res
      segmentIssues.value = res.validation
      if (res.saved) {
        audience.value = res.audience
        await reload()
      }
    })
  }

  // saveSegment stores a hand-edited AST given as JSON text.
  async function saveSegment(json: string): Promise<boolean> {
    const cid = requireId()
    let parsed: unknown
    try {
      parsed = JSON.parse(json)
    } catch (e) {
      segmentIssues.value = [{ path: '$', code: 'invalid_json', message: (e as Error).message }]
      return false
    }
    const res = await run('segment', async () => {
      const r = await api.putSegment(cid, parsed, campaign.value?.segment_version ?? 0)
      segmentResult.value = { ...r, unsupported_criteria: [] }
      segmentIssues.value = []
      audience.value = r.audience
      await reload()
      return r
    })
    if (!res && error.value?.code === 'VALIDATION_FAILED') {
      segmentIssues.value = issueList<SegmentIssue>(error.value.details)
    }
    return res !== undefined
  }

  async function loadAudience() {
    const cid = requireId()
    await run('audience', async () => {
      audience.value = await api.audience(cid)
    })
  }

  // applyContentResult takes the final answer of a generation stream.
  async function applyContentResult(res: ContentResult) {
    contentIssues.value = res.validation
    if (res.saved) {
      unsavedContent.value = null
      preview.value = null
      await run('content', reload)
    } else {
      unsavedContent.value = { sms_body: res.sms_body, email_subject: res.email_subject, email_body: res.email_body }
    }
  }

  async function saveContent(input: ContentInput): Promise<boolean> {
    const cid = requireId()
    const res = await run('content', async () => {
      const r = await api.putContent(cid, input, campaign.value?.content_version ?? 0)
      contentIssues.value = r.validation
      unsavedContent.value = null
      preview.value = null
      await reload()
      return r
    })
    if (!res && error.value?.code === 'VALIDATION_FAILED') {
      contentIssues.value = issueList<ContentIssue>(error.value.details)
    }
    return res !== undefined
  }

  async function loadPreview(userId?: number) {
    const cid = requireId()
    await run('preview', async () => {
      preview.value = await api.preview(cid, userId)
      audience.value = await api.audience(cid)
    })
  }

  // approve sends the versions the user is looking at. If anything changed
  // in between, the server answers VERSION_MISMATCH and nothing is approved.
  async function approve(): Promise<boolean> {
    const c = campaign.value
    if (!c) throw new Error('no campaign is open')
    approvedFrom.value = audience.value
    const res = await run('approve', async () => {
      const r = await api.approve(c.id, c.segment_version, c.content_version)
      approveResult.value = r
      await reload()
      return r
    })
    return res !== undefined
  }

  async function cancel(): Promise<boolean> {
    const cid = requireId()
    const res = await run('cancel', async () => {
      campaign.value = await api.cancel(cid)
      return campaign.value
    })
    return res !== undefined
  }

  return {
    campaign,
    campaigns,
    segmentResult,
    segmentIssues,
    audience,
    contentIssues,
    unsavedContent,
    preview,
    approvedFrom,
    approveResult,
    busy,
    error,
    id,
    reset,
    loadList,
    open,
    create,
    reload,
    generateSegment,
    saveSegment,
    loadAudience,
    applyContentResult,
    saveContent,
    loadPreview,
    approve,
    cancel,
  }
})
