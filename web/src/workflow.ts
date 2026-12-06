// The five steps of the campaign flow described in the case study, which of
// them a campaign may open, and the hash route that keeps the open campaign
// and step across a page reload (no router dependency; see docs/PROGRESS.md).
import type { Campaign } from './api/types'

export type StepId = 'brief' | 'segment' | 'content' | 'approve' | 'monitor'

export interface WorkflowStep {
  id: StepId
  label: string
}

export const WORKFLOW_STEPS: readonly WorkflowStep[] = [
  { id: 'brief', label: 'Brief' },
  { id: 'segment', label: 'Hedef kitle' },
  { id: 'content', label: 'Mesajlar' },
  { id: 'approve', label: 'Onay' },
  { id: 'monitor', label: 'Canlı izleme' },
]

const STEP_IDS = new Set<string>(WORKFLOW_STEPS.map((s) => s.id))

// stepAvailable follows the campaign state machine (ARCHITECTURE §5): content
// needs a saved segment, approval needs saved content, monitoring needs an
// approval. A definition step stays viewable after approval (read-only).
export function stepAvailable(step: StepId, c: Campaign | null): boolean {
  if (step === 'brief') return true
  if (!c) return false
  switch (step) {
    case 'segment':
      return true
    case 'content':
      return c.segment_version > 0
    case 'approve':
      return c.segment_version > 0 && c.content_version > 0
    case 'monitor':
      return c.approved_at !== null
  }
}

// defaultStep is where a campaign opens: the next thing to do.
export function defaultStep(c: Campaign | null): StepId {
  if (!c) return 'brief'
  if (c.approved_at !== null) return 'monitor'
  switch (c.status) {
    case 'draft':
      return 'segment'
    case 'segment_ready':
      return 'content'
    case 'content_ready':
      return 'approve'
    default:
      return 'segment'
  }
}

// editable mirrors the server: the definition may change only before
// approval (Campaign.editable in internal/campaign).
export function editable(c: Campaign | null): boolean {
  return c !== null && (c.status === 'draft' || c.status === 'segment_ready' || c.status === 'content_ready')
}

export interface Route {
  campaignId: string | null
  step: StepId | null
}

// parseRoute reads "#/campaigns/<id>/<step>"; anything else is the start page.
export function parseRoute(hash: string): Route {
  const m = /^#\/campaigns\/([0-9a-fA-F-]{36})(?:\/([a-z]+))?\/?$/.exec(hash)
  if (!m || m[1] === undefined) return { campaignId: null, step: null }
  const step = m[2] !== undefined && STEP_IDS.has(m[2]) ? (m[2] as StepId) : null
  return { campaignId: m[1].toLowerCase(), step }
}

export function formatRoute(r: Route): string {
  if (!r.campaignId) return '#/'
  return `#/campaigns/${r.campaignId}${r.step ? `/${r.step}` : ''}`
}
