<script setup lang="ts">
// Step 5: live delivery status over SSE (§11): counters per channel and
// status, throughput, the failure breakdown, cancellation, delivery health
// and the channel lock owner.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { DeliveryFilter, DeliveryStatus } from '@/api/types'
import { CAMPAIGN_STATUS_LABELS, CHANNEL_LABELS, DELIVERY_STATUS_LABELS, HEALTH_LABELS, fmt } from '@/lib/labels'
import { summaryLine } from '@/lib/stats'
import { useCampaignStore } from '@/stores/campaign'
import { useMonitorStore } from '@/stores/monitor'
import DeliveryList from './DeliveryList.vue'
import ErrorBanner from './ErrorBanner.vue'
import FailureBreakdown from './FailureBreakdown.vue'

const store = useCampaignStore()
const mon = useMonitorStore()

const c = computed(() => store.campaign)
const st = computed(() => mon.stats)
const filter = ref<DeliveryFilter | null>(null)
const confirmCancel = ref(false)

const STATUS_ORDER: DeliveryStatus[] = [
  'pending',
  'leased',
  'in_flight',
  'retry_scheduled',
  'sent',
  'failed',
  'skipped',
  'cancelled',
]

const progress = computed(() => {
  if (!st.value || st.value.totals.total === 0) return 0
  return Math.round(((st.value.totals.total - st.value.in_progress) / st.value.totals.total) * 100)
})

async function cancel() {
  confirmCancel.value = false
  await store.cancel()
}

watch(
  () => mon.ended,
  async (ended) => {
    // The campaign's own status changes when it finishes; show it.
    if (ended && c.value) await store.reload().catch(() => undefined)
  },
)

// The dashboard stays mounted when the route switches straight from one
// campaign's monitor to another's (a pasted link, back/forward), so follow
// the campaign id instead of starting once: a stream of the previous
// campaign must never be shown under the new one.
watch(
  () => c.value?.id,
  (id) => {
    filter.value = null
    confirmCancel.value = false
    if (id) mon.start(id)
    else mon.stop()
  },
  { immediate: true },
)
onBeforeUnmount(() => mon.stop())
</script>

<template>
  <section
    v-if="c"
    class="card"
  >
    <header class="actions">
      <h2>Canlı izleme</h2>
      <span
        class="badge"
        :class="`status--${st?.status ?? c.status}`"
        data-test="campaign-status"
      >{{ CAMPAIGN_STATUS_LABELS[st?.status ?? c.status] }}</span>
      <span
        class="muted"
        data-test="connection"
      >{{ mon.ended ? 'Akış tamamlandı' : mon.connected ? 'Canlı' : 'Yeniden bağlanıyor…' }}</span>
    </header>

    <ErrorBanner :error="mon.error" />
    <ErrorBanner :error="store.error" />

    <template v-if="st">
      <p
        v-if="st.finished"
        class="summary"
        data-test="summary"
      >
        {{ summaryLine(st) }}
      </p>
      <div
        class="progress"
        :aria-valuenow="progress"
        role="progressbar"
        aria-valuemin="0"
        aria-valuemax="100"
      >
        <div
          class="progress__bar"
          :style="{ width: `${progress}%` }"
        />
      </div>
      <p class="muted">
        {{ fmt(st.totals.total - st.in_progress) }} / {{ fmt(st.totals.total) }} sonuçlandı · {{ fmt(st.in_progress) }} sürüyor
      </p>

      <table data-test="status-table">
        <thead>
          <tr>
            <th scope="col">
              Kanal
            </th>
            <th
              v-for="s in STATUS_ORDER"
              :key="s"
              scope="col"
            >
              {{ DELIVERY_STATUS_LABELS[s] }}
            </th>
            <th scope="col">
              Hız (son 10 sn)
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="ch in c.channels"
            :key="ch"
            :data-channel="ch"
          >
            <th scope="row">
              {{ CHANNEL_LABELS[ch] }}
            </th>
            <td
              v-for="s in STATUS_ORDER"
              :key="s"
              :data-status="s"
            >
              {{ fmt(st.channels[ch]?.by_status[s] ?? 0) }}
            </td>
            <td>{{ (st.throughput[ch]?.per_second_last_10s ?? 0).toFixed(1) }}/sn</td>
          </tr>
        </tbody>
      </table>

      <FailureBreakdown
        :stats="st"
        @select="(f) => (filter = f)"
      />
    </template>
    <p
      v-else
      class="muted"
    >
      İstatistikler bekleniyor…
    </p>

    <div
      v-if="mon.health"
      class="health"
      data-test="health"
    >
      <h3>Gönderim sağlığı <span class="muted">(son {{ mon.health.window_seconds }} sn)</span></h3>
      <ul>
        <li
          v-for="ch in c.channels"
          :key="ch"
          :data-channel="ch"
        >
          <strong>{{ CHANNEL_LABELS[ch] }}</strong>
          <span
            class="badge"
            :class="`health--${mon.health.channels[ch]?.state ?? 'unknown'}`"
          >{{ HEALTH_LABELS[mon.health.channels[ch]?.state ?? 'unknown'] }}</span>
          <span class="muted">
            başarı %{{ Math.round((mon.health.channels[ch]?.success_rate ?? 0) * 100) }}
            · 429 %{{ Math.round((mon.health.channels[ch]?.throttle_rate ?? 0) * 100) }}
            · kilit: {{ mon.health.channels[ch]?.lock_owner || 'yok' }}
          </span>
        </li>
      </ul>
    </div>

    <div
      v-if="c.status === 'sending'"
      class="actions"
    >
      <button
        class="btn btn--danger"
        :disabled="store.busy !== null"
        data-test="cancel"
        @click="confirmCancel = true"
      >
        Kampanyayı iptal et
      </button>
    </div>
    <div
      v-if="confirmCancel"
      class="dialog"
      role="dialog"
      aria-modal="true"
      data-test="cancel-dialog"
    >
      <p>
        Bekleyen mesajlar gönderilmeyecek. Şu an sağlayıcıya giden istekler tamamlanır;
        yanıtı alınamayanlar "sonucu belirsiz" olarak işaretlenir.
      </p>
      <div class="actions">
        <button
          class="btn btn--danger"
          data-test="confirm-cancel"
          @click="cancel"
        >
          Evet, iptal et
        </button>
        <button
          class="btn btn--ghost"
          @click="confirmCancel = false"
        >
          Vazgeç
        </button>
      </div>
    </div>

    <DeliveryList
      v-if="filter"
      :campaign-id="c.id"
      :filter="filter"
      @close="filter = null"
    />
  </section>
</template>
