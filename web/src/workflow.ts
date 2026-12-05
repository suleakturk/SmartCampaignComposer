// The five steps of the campaign flow described in the case study.
export interface WorkflowStep {
  id: 'brief' | 'segment' | 'content' | 'approve' | 'monitor'
  label: string
}

export const WORKFLOW_STEPS: readonly WorkflowStep[] = [
  { id: 'brief', label: 'Brief' },
  { id: 'segment', label: 'Hedef kitle' },
  { id: 'content', label: 'Mesajlar' },
  { id: 'approve', label: 'Onay' },
  { id: 'monitor', label: 'Canlı izleme' },
]
