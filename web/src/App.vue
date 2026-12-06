<script setup lang="ts">
// Application shell: step navigation and the hash route
// (#/campaigns/<id>/<step>) that keeps the open campaign across a reload.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from './api/client'
import type { CreateCampaignInput, Info } from './api/types'
import ApproveStep from './components/ApproveStep.vue'
import BriefForm from './components/BriefForm.vue'
import ContentStep from './components/ContentStep.vue'
import ErrorBanner from './components/ErrorBanner.vue'
import MonitorDashboard from './components/MonitorDashboard.vue'
import SegmentStep from './components/SegmentStep.vue'
import { currentHash, onHashChange, setHash } from './lib/hash'
import { CAMPAIGN_STATUS_LABELS } from './lib/labels'
import { useCampaignStore } from './stores/campaign'
import { WORKFLOW_STEPS, defaultStep, formatRoute, parseRoute, stepAvailable, type StepId } from './workflow'

const store = useCampaignStore()
const step = ref<StepId>('brief')
const info = ref<Info | null>(null)

const campaign = computed(() => store.campaign)

function go(next: StepId, campaignId: string | null = campaign.value?.id ?? null) {
  step.value = next
  const hash = formatRoute({ campaignId, step: campaignId ? next : null })
  setHash(hash)
}

async function applyRoute() {
  const r = parseRoute(currentHash())
  if (!r.campaignId) {
    store.reset()
    step.value = 'brief'
    return
  }
  if (store.campaign?.id !== r.campaignId) await store.open(r.campaignId)
  const c = store.campaign
  if (!c) {
    step.value = 'brief'
    return
  }
  const wanted = r.step && stepAvailable(r.step, c) ? r.step : defaultStep(c)
  if (wanted !== r.step) go(wanted, c.id)
  else step.value = wanted
}

async function openCampaign(id: string) {
  if (store.campaign?.id !== id) await store.open(id)
  go(defaultStep(store.campaign), id)
}

async function createCampaign(input: CreateCampaignInput) {
  const c = await store.create(input)
  if (c) go(defaultStep(c), c.id)
}

function newCampaign() {
  store.reset()
  go('brief', null)
}

let offHash: () => void = () => undefined

onMounted(() => {
  offHash = onHashChange(() => void applyRoute())
  void applyRoute()
  api
    .info()
    .then((i) => (info.value = i))
    .catch(() => undefined)
})
onBeforeUnmount(() => offHash())
</script>

<template>
  <div class="app">
    <header class="app__header">
      <h1>Smart Campaign Composer</h1>
      <p
        class="app__demo muted"
        data-test="demo-note"
      >
        Demo: kimlik doğrulama yok, mesajlar sahte sağlayıcıya gider.
        <span v-if="info">Model: {{ info.llm_provider }}<template v-if="info.llm_provider !== 'mock'"> ({{ info.llm_model }})</template></span>
      </p>
    </header>
    <nav aria-label="Kampanya adımları">
      <ol class="app__steps">
        <li
          v-for="(s, index) in WORKFLOW_STEPS"
          :key="s.id"
          :data-step="s.id"
          :class="{ 'is-active': step === s.id }"
        >
          <button
            class="app__step"
            :disabled="!stepAvailable(s.id, campaign)"
            :aria-current="step === s.id ? 'step' : undefined"
            @click="s.id === 'brief' && !campaign ? newCampaign() : go(s.id)"
          >
            <span class="app__step-index">{{ index + 1 }}</span>
            {{ s.label }}
          </button>
        </li>
      </ol>
    </nav>
    <div
      v-if="campaign"
      class="app__campaign"
    >
      <strong>{{ campaign.name }}</strong>
      <span class="badge badge--muted">{{ CAMPAIGN_STATUS_LABELS[campaign.status] }}</span>
      <button
        class="btn btn--ghost"
        data-test="new-campaign"
        @click="newCampaign"
      >
        Yeni kampanya
      </button>
    </div>
    <main class="app__main">
      <ErrorBanner
        v-if="step !== 'content' && step !== 'approve' && step !== 'monitor'"
        :error="store.error"
      />
      <BriefForm
        v-if="step === 'brief' && !campaign"
        @open="openCampaign"
        @create="createCampaign"
      />
      <section
        v-else-if="step === 'brief' && campaign"
        class="card"
      >
        <h2>Brief</h2>
        <p data-test="brief-text">
          {{ campaign.brief }}
        </p>
      </section>
      <SegmentStep
        v-else-if="step === 'segment'"
        @next="go('content')"
      />
      <ContentStep
        v-else-if="step === 'content'"
        @next="go('approve')"
      />
      <ApproveStep
        v-else-if="step === 'approve'"
        @monitor="go('monitor')"
      />
      <MonitorDashboard v-else-if="step === 'monitor'" />
    </main>
  </div>
</template>

<style>
:root {
  --c-ok: #15803d;
  --c-warn: #b45309;
  --c-danger: #b91c1c;
  --c-deadline: #6d28d9;
  --c-muted: #6b7280;
  --c-border: #e5e7eb;
  --c-accent: #1d4ed8;
}
body {
  margin: 0;
  color: #111827;
  background: #f9fafb;
}
.app {
  font-family: system-ui, sans-serif;
  max-width: 1040px;
  margin: 0 auto;
  padding: 1.5rem;
}
.app__header h1 {
  margin-bottom: 0.25rem;
}
.app__steps {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  list-style: none;
  padding: 0;
}
.app__step {
  border: 1px solid var(--c-border);
  background: #fff;
  border-radius: 999px;
  padding: 0.3rem 0.8rem 0.3rem 0.3rem;
  cursor: pointer;
}
.app__step:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.is-active .app__step {
  border-color: var(--c-accent);
  color: var(--c-accent);
}
.app__step-index {
  display: inline-grid;
  place-items: center;
  width: 1.5rem;
  height: 1.5rem;
  margin-right: 0.25rem;
  border-radius: 50%;
  background: var(--c-border);
  font-size: 0.8rem;
}
.app__campaign {
  display: flex;
  gap: 0.75rem;
  align-items: center;
  margin-bottom: 1rem;
}
.card {
  background: #fff;
  border: 1px solid var(--c-border);
  border-radius: 8px;
  padding: 1rem 1.25rem;
  margin-bottom: 1rem;
}
.form,
.field {
  display: grid;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}
.form label,
.field label {
  display: grid;
  gap: 0.25rem;
}
label.inline {
  display: inline-flex;
  gap: 0.35rem;
  align-items: center;
  margin-right: 1rem;
}
input,
textarea {
  font: inherit;
  padding: 0.4rem 0.5rem;
  border: 1px solid #d1d5db;
  border-radius: 6px;
}
textarea {
  font-family: ui-monospace, monospace;
  font-size: 0.9rem;
}
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: center;
  margin: 0.75rem 0;
}
.btn {
  font: inherit;
  padding: 0.4rem 0.9rem;
  border-radius: 6px;
  border: 1px solid #d1d5db;
  background: #fff;
  cursor: pointer;
}
.btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.btn--primary {
  background: var(--c-accent);
  border-color: var(--c-accent);
  color: #fff;
}
.btn--danger {
  background: var(--c-danger);
  border-color: var(--c-danger);
  color: #fff;
}
.btn--ghost {
  border-color: transparent;
}
.link {
  font: inherit;
  background: none;
  border: none;
  padding: 0;
  color: inherit;
  text-decoration: underline;
  cursor: pointer;
}
.link:disabled {
  text-decoration: none;
  cursor: default;
}
table {
  border-collapse: collapse;
  width: 100%;
  margin: 0.5rem 0;
}
th,
td {
  text-align: left;
  padding: 0.3rem 0.5rem;
  border-bottom: 1px solid var(--c-border);
}
.badge {
  display: inline-block;
  padding: 0.05rem 0.5rem;
  border-radius: 999px;
  font-size: 0.8rem;
  background: var(--c-border);
}
.badge--ok {
  background: #dcfce7;
  color: var(--c-ok);
}
.badge--warn {
  background: #fef3c7;
  color: var(--c-warn);
}
.badge--muted {
  color: var(--c-muted);
}
.muted {
  color: var(--c-muted);
}
.tone-ok {
  color: var(--c-ok);
}
.tone-warn {
  color: var(--c-warn);
}
.tone-danger,
.is-inconsistent {
  color: var(--c-danger);
}
.tone-deadline {
  color: var(--c-deadline);
}
.is-eligible {
  font-weight: 600;
}
.notice {
  border-left: 3px solid currentColor;
  padding: 0.5rem 0.75rem;
  margin: 0.75rem 0;
  background: #fafafa;
}
.error-banner {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.6rem 0.8rem;
  margin: 0.75rem 0;
  border-radius: 6px;
  background: #fef2f2;
  color: var(--c-danger);
}
.issues ul {
  padding-left: 1.2rem;
}
.dialog {
  border: 1px solid var(--c-border);
  border-radius: 8px;
  padding: 1rem;
  margin: 0.75rem 0;
  background: #fff;
  box-shadow: 0 6px 24px rgb(0 0 0 / 0.12);
}
.message {
  white-space: pre-wrap;
  background: #f3f4f6;
  padding: 0.6rem;
  border-radius: 6px;
}
.progress {
  height: 8px;
  background: var(--c-border);
  border-radius: 4px;
  overflow: hidden;
}
.progress__bar {
  height: 100%;
  background: var(--c-ok);
  transition: width 0.4s;
}
.breakdown {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 0.75rem;
  margin: 1rem 0;
}
.breakdown__card {
  border: 1px solid var(--c-border);
  border-radius: 8px;
  padding: 0.6rem 0.8rem;
}
.breakdown__card ul {
  list-style: none;
  padding: 0;
  margin: 0;
}
.breakdown__card li {
  display: flex;
  justify-content: space-between;
  padding: 0.15rem 0;
}
.breakdown__card--failed {
  border-color: #fecaca;
}
.breakdown__card--deadline {
  border-color: #ddd6fe;
  color: var(--c-deadline);
  background: #f5f3ff;
}
.breakdown__card--deadline h4 {
  display: flex;
  justify-content: space-between;
}
.health ul {
  list-style: none;
  padding: 0;
}
.health--healthy {
  background: #dcfce7;
  color: var(--c-ok);
}
.health--degraded {
  background: #fef3c7;
  color: var(--c-warn);
}
.health--down {
  background: #fee2e2;
  color: var(--c-danger);
}
.clickable {
  cursor: pointer;
}
.summary {
  font-weight: 600;
}
.sms-counter {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  align-items: center;
  font-size: 0.9rem;
}
.segment-editor textarea {
  width: 100%;
  box-sizing: border-box;
}
</style>
