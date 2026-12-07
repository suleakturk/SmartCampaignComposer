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
  <header class="topbar">
    <div class="topbar__inner">
      <h1 class="topbar__title">
        <span
          class="topbar__mark"
          aria-hidden="true"
        />
        Smart Campaign Composer
      </h1>
      <p
        class="topbar__demo"
        data-test="demo-note"
      >
        Demo: kimlik doğrulama yok, mesajlar sahte sağlayıcıya gider.
        <span
          v-if="info"
          class="topbar__model"
        >Model: {{ info.llm_provider }}<template v-if="info.llm_provider !== 'mock'"> ({{ info.llm_model }})</template></span>
      </p>
    </div>
  </header>
  <div class="app">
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
      <span
        class="badge"
        :class="`status--${campaign.status}`"
      >{{ CAMPAIGN_STATUS_LABELS[campaign.status] }}</span>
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
/* Palette after insiderone.com: dark plum ink, warm cream surface, an
   orange-red accent (also as a gradient) and a teal secondary. */
:root {
  --c-ink: #261a28;
  --c-ink-soft: #4a3f4c;
  --c-muted: #6e6470;
  --c-bg: #f6f3ee;
  --c-cream: #efebe4;
  --c-surface: #fff;
  --c-border: #e6dfd4;
  --c-border-strong: #d6cdc0;
  --c-dark: #18181b;
  --c-accent: #f4482b;
  --c-accent-strong: #d9341a;
  --c-accent-soft: #fdebe7;
  --c-gradient: linear-gradient(90deg, #ff6126 0%, #e92e2f 100%);
  --c-teal: #1f9e92;
  --c-teal-soft: #e0f6f3;
  --c-ok: #1d7a4a;
  --c-ok-soft: #e3f4ea;
  --c-warn: #a65c00;
  --c-warn-soft: #fdf0d9;
  --c-danger: #c4291c;
  --c-danger-soft: #fdecea;
  --c-deadline: #6b3fa0;
  --c-deadline-soft: #f1ebf8;
  --radius: 12px;
  --radius-sm: 8px;
  --shadow: 0 1px 2px rgb(38 26 40 / 0.04), 0 6px 20px rgb(38 26 40 / 0.06);
  --font: 'Figtree Variable', Figtree, system-ui, -apple-system, 'Segoe UI', sans-serif;
}
*,
*::before,
*::after {
  box-sizing: border-box;
}
body {
  margin: 0;
  font-family: var(--font);
  font-size: 15px;
  line-height: 1.5;
  color: var(--c-ink);
  background: var(--c-bg);
  -webkit-font-smoothing: antialiased;
}
h1,
h2,
h3,
h4 {
  line-height: 1.25;
  letter-spacing: -0.01em;
}
h2 {
  font-size: 1.4rem;
  margin: 0 0 0.75rem;
}
h3 {
  font-size: 1.05rem;
  margin: 1.5rem 0 0.5rem;
}
a {
  color: var(--c-accent-strong);
}
code {
  font-family: ui-monospace, 'SF Mono', Menlo, monospace;
  font-size: 0.85em;
}

/* Top bar */
.topbar {
  background: var(--c-dark);
  background-image: radial-gradient(120% 180% at 100% 0%, rgb(244 72 43 / 0.28) 0%, rgb(24 24 27 / 0) 55%);
  color: var(--c-cream);
}
.topbar__inner {
  max-width: 1080px;
  margin: 0 auto;
  padding: 1.1rem 1.5rem;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem 1.5rem;
}
.topbar__title {
  display: flex;
  align-items: center;
  gap: 0.6rem;
  margin: 0;
  font-size: 1.25rem;
  font-weight: 700;
  color: #fff;
}
.topbar__mark {
  width: 1.4rem;
  height: 1.4rem;
  border-radius: 6px;
  background: var(--c-gradient);
  box-shadow: 0 0 0 3px rgb(244 72 43 / 0.25);
}
.topbar__demo {
  margin: 0;
  font-size: 0.85rem;
  color: rgb(239 235 228 / 0.75);
}
.topbar__model {
  margin-left: 0.5rem;
  padding: 0.1rem 0.55rem;
  border-radius: 999px;
  border: 1px solid rgb(239 235 228 / 0.25);
  color: var(--c-cream);
}

/* Layout */
.app {
  max-width: 1080px;
  margin: 0 auto;
  padding: 1.5rem;
}
.app__main {
  display: grid;
  gap: 0;
}

/* Step navigation */
.app__steps {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  list-style: none;
  padding: 0;
  margin: 0 0 1.25rem;
}
.app__step {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  font: inherit;
  font-weight: 600;
  color: var(--c-ink);
  border: 1px solid var(--c-border);
  background: var(--c-surface);
  border-radius: 999px;
  padding: 0.35rem 1rem 0.35rem 0.35rem;
  cursor: pointer;
  transition:
    border-color 0.15s,
    box-shadow 0.15s;
}
.app__step:hover:not(:disabled) {
  border-color: var(--c-border-strong);
  box-shadow: var(--shadow);
}
.app__step:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}
.app__step-index {
  display: inline-grid;
  place-items: center;
  width: 1.65rem;
  height: 1.65rem;
  border-radius: 50%;
  background: var(--c-cream);
  font-size: 0.8rem;
}
.is-active .app__step {
  color: #fff;
  border-color: transparent;
  background: var(--c-gradient);
  box-shadow: 0 6px 16px rgb(233 46 47 / 0.25);
}
.is-active .app__step-index {
  background: rgb(255 255 255 / 0.25);
  color: #fff;
}
.app__campaign {
  display: flex;
  flex-wrap: wrap;
  gap: 0.75rem;
  align-items: center;
  margin-bottom: 1rem;
  font-size: 1.1rem;
}

/* Surfaces */
.card {
  background: var(--c-surface);
  border: 1px solid var(--c-border);
  border-radius: var(--radius);
  box-shadow: var(--shadow);
  padding: 1.5rem 1.75rem;
  margin-bottom: 1.25rem;
}
.dialog {
  border: 1px solid var(--c-border);
  border-radius: var(--radius);
  padding: 1.25rem;
  margin: 0.75rem 0;
  background: var(--c-surface);
  box-shadow: 0 12px 32px rgb(38 26 40 / 0.16);
}
.message {
  font-family: var(--font);
  font-size: 0.95rem;
  white-space: pre-wrap;
  background: var(--c-bg);
  border: 1px solid var(--c-border);
  padding: 0.75rem 0.9rem;
  border-radius: var(--radius-sm);
}

/* Forms */
.form,
.field {
  display: grid;
  gap: 0.9rem;
  margin-bottom: 0.75rem;
}
.form label,
.field label {
  display: grid;
  gap: 0.35rem;
  font-weight: 600;
}
.form > .btn {
  justify-self: start;
  min-width: 12rem;
}
.form label > .muted {
  justify-self: end;
  font-size: 0.8rem;
  font-weight: 400;
}
label.inline {
  display: inline-flex;
  gap: 0.4rem;
  align-items: center;
  margin-right: 1.25rem;
  font-weight: 500;
}
fieldset {
  border: 1px solid var(--c-border);
  border-radius: var(--radius-sm);
  padding: 0.6rem 1rem 0.8rem;
  margin: 0;
}
legend {
  padding: 0 0.35rem;
  font-weight: 600;
}
input,
textarea,
select {
  font: inherit;
  font-weight: 400;
  color: var(--c-ink);
  padding: 0.55rem 0.7rem;
  border: 1px solid var(--c-border-strong);
  border-radius: var(--radius-sm);
  background: var(--c-surface);
  transition:
    border-color 0.15s,
    box-shadow 0.15s;
}
input:focus,
textarea:focus,
select:focus {
  outline: none;
  border-color: var(--c-accent);
  box-shadow: 0 0 0 3px rgb(244 72 43 / 0.15);
}
input[type='checkbox'] {
  width: 1.05rem;
  height: 1.05rem;
  padding: 0;
  accent-color: var(--c-accent);
}
textarea {
  font-family: ui-monospace, 'SF Mono', Menlo, monospace;
  font-size: 0.9rem;
}
.form textarea[data-test='brief'] {
  font-family: var(--font);
  font-size: 1rem;
}

/* Buttons */
.actions {
  display: flex;
  flex-wrap: wrap;
  gap: 0.6rem;
  align-items: center;
  margin: 1rem 0;
}
.btn {
  font: inherit;
  font-weight: 600;
  color: var(--c-ink);
  padding: 0.55rem 1.1rem;
  border-radius: var(--radius-sm);
  border: 1px solid var(--c-border-strong);
  background: var(--c-surface);
  cursor: pointer;
  transition:
    background 0.15s,
    border-color 0.15s,
    box-shadow 0.15s,
    filter 0.15s;
}
.btn:hover:not(:disabled) {
  border-color: var(--c-ink-soft);
}
.btn:focus-visible,
.app__step:focus-visible,
.link:focus-visible {
  outline: 2px solid var(--c-accent);
  outline-offset: 2px;
}
.btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.btn--primary {
  color: #fff;
  border-color: transparent;
  background: var(--c-gradient);
  box-shadow: 0 4px 14px rgb(233 46 47 / 0.25);
}
.btn--primary:hover:not(:disabled) {
  border-color: transparent;
  filter: brightness(1.06);
  box-shadow: 0 6px 18px rgb(233 46 47 / 0.35);
}
.btn--danger {
  color: #fff;
  background: var(--c-danger);
  border-color: var(--c-danger);
}
.btn--danger:hover:not(:disabled) {
  border-color: var(--c-danger);
  filter: brightness(1.08);
}
.btn--ghost {
  background: transparent;
  border-color: transparent;
  color: var(--c-accent-strong);
}
.btn--ghost:hover:not(:disabled) {
  background: var(--c-accent-soft);
  border-color: transparent;
}
.link {
  font: inherit;
  background: none;
  border: none;
  padding: 0;
  color: var(--c-accent-strong);
  text-decoration: underline;
  text-underline-offset: 2px;
  cursor: pointer;
}
.link:disabled {
  color: inherit;
  text-decoration: none;
  cursor: default;
}

/* Tables */
table {
  border-collapse: separate;
  border-spacing: 0;
  width: 100%;
  margin: 0.5rem 0 1rem;
  font-size: 0.95rem;
}
th,
td {
  text-align: left;
  padding: 0.6rem 0.75rem;
  border-bottom: 1px solid var(--c-border);
}
thead th {
  font-size: 0.75rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--c-muted);
  background: var(--c-bg);
  border-bottom-color: var(--c-border-strong);
}
thead th:first-child {
  border-top-left-radius: var(--radius-sm);
}
thead th:last-child {
  border-top-right-radius: var(--radius-sm);
}
tbody th {
  font-weight: 700;
  white-space: nowrap;
}
tbody tr:hover > * {
  background: #fbf9f6;
}
tbody tr:last-child > * {
  border-bottom: none;
}

/* Badges and tones */
.badge {
  display: inline-block;
  padding: 0.15rem 0.65rem;
  border-radius: 999px;
  font-size: 0.78rem;
  font-weight: 600;
  white-space: nowrap;
  color: var(--c-ink-soft);
  background: var(--c-cream);
}
.badge--ok {
  background: var(--c-ok-soft);
  color: var(--c-ok);
}
.badge--warn {
  background: var(--c-warn-soft);
  color: var(--c-warn);
}
.badge--muted {
  color: var(--c-muted);
}
.status--draft {
  background: var(--c-cream);
  color: var(--c-ink-soft);
}
.status--segment_ready,
.status--content_ready {
  background: var(--c-teal-soft);
  color: var(--c-teal);
}
.status--sending {
  background: var(--c-accent-soft);
  color: var(--c-accent-strong);
}
.status--completed {
  background: var(--c-ok-soft);
  color: var(--c-ok);
}
.status--cancelled {
  background: #ece9ec;
  color: var(--c-muted);
}
.chip {
  display: inline-block;
  padding: 0.1rem 0.5rem;
  margin-right: 0.3rem;
  border: 1px solid var(--c-border-strong);
  border-radius: 6px;
  font-size: 0.78rem;
  font-weight: 600;
  color: var(--c-ink-soft);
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
  font-weight: 700;
}
.notice {
  border-left: 4px solid currentColor;
  border-radius: var(--radius-sm);
  padding: 0.7rem 0.9rem;
  margin: 0.75rem 0;
  background: var(--c-bg);
}
.notice.tone-danger {
  background: var(--c-danger-soft);
}
.notice.tone-ok {
  background: var(--c-ok-soft);
}
.notice.tone-warn {
  background: var(--c-warn-soft);
}
.error-banner {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  margin: 0.75rem 0;
  border-radius: var(--radius-sm);
  border: 1px solid #f6c7c0;
  background: var(--c-danger-soft);
  color: var(--c-danger);
}
.issues ul {
  list-style: none;
  padding: 0;
  margin: 0.5rem 0;
  display: grid;
  gap: 0.4rem;
}
.issues li {
  padding: 0.55rem 0.8rem;
  border-radius: var(--radius-sm);
  background: var(--c-danger-soft);
}
.issues li.tone-warn {
  background: var(--c-warn-soft);
}

/* Monitor */
.progress {
  height: 10px;
  background: var(--c-cream);
  border-radius: 999px;
  overflow: hidden;
}
.progress__bar {
  height: 100%;
  background: var(--c-gradient);
  border-radius: 999px;
  transition: width 0.4s;
}
.breakdown {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 0.9rem;
  margin: 1rem 0;
}
.breakdown__card {
  border: 1px solid var(--c-border);
  border-radius: var(--radius);
  padding: 0.85rem 1rem;
  background: var(--c-surface);
}
.breakdown__card ul {
  list-style: none;
  padding: 0;
  margin: 0;
}
.breakdown__card li {
  display: flex;
  justify-content: space-between;
  padding: 0.2rem 0;
}
.breakdown__card--failed {
  border-color: #f6c7c0;
}
.breakdown__card--deadline {
  border-color: #dccdee;
  color: var(--c-deadline);
  background: var(--c-deadline-soft);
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
  background: var(--c-ok-soft);
  color: var(--c-ok);
}
.health--degraded {
  background: var(--c-warn-soft);
  color: var(--c-warn);
}
.health--down {
  background: var(--c-danger-soft);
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
}

.visually-hidden {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
  white-space: nowrap;
}

/* Recent campaigns */
.campaign-table td {
  vertical-align: middle;
}
.campaign-table__date,
.campaign-table td:nth-child(3) {
  white-space: nowrap;
}
.campaign-table tbody tr {
  cursor: pointer;
}
.campaign-table__name {
  font-weight: 700;
  color: var(--c-ink);
  text-decoration: none;
}
.campaign-table__name:hover {
  color: var(--c-accent-strong);
}
.campaign-table__brief {
  display: block;
  max-width: 34rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 0.85rem;
  color: var(--c-muted);
}
.campaign-table__open {
  text-align: right;
  white-space: nowrap;
  color: var(--c-accent-strong);
  font-weight: 600;
}
@media (max-width: 640px) {
  .campaign-table__brief,
  .campaign-table__date {
    display: none;
  }
}
</style>
