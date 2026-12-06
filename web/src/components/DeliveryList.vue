<script setup lang="ts">
// Deliveries of a campaign with a filter, keyset paging ("more") and the
// attempt history of one delivery (last error and attempt count, §7.7.1).
import { ref, watch } from 'vue'
import { ApiError, api } from '@/api/client'
import type { AttemptItem, DeliveryFilter, DeliveryItem } from '@/api/types'
import { CHANNEL_LABELS, DELIVERY_STATUS_LABELS, reasonLabel } from '@/lib/labels'
import ErrorBanner from './ErrorBanner.vue'

const props = defineProps<{ campaignId: string; filter: DeliveryFilter }>()
const emit = defineEmits<{ close: [] }>()

const PAGE = 50

const items = ref<DeliveryItem[]>([])
const cursor = ref('')
const loading = ref(false)
const error = ref<ApiError | null>(null)
const openId = ref<string | null>(null)
const attempts = ref<AttemptItem[]>([])

async function load(reset: boolean) {
  loading.value = true
  error.value = null
  try {
    const page = await api.deliveries(props.campaignId, {
      ...props.filter,
      cursor: reset ? undefined : cursor.value,
      limit: PAGE,
    })
    items.value = reset ? page.items : [...items.value, ...page.items]
    cursor.value = page.next_cursor
  } catch (err) {
    if (err instanceof ApiError) error.value = err
    else throw err
  } finally {
    loading.value = false
  }
}

async function toggle(d: DeliveryItem) {
  if (openId.value === d.id) {
    openId.value = null
    return
  }
  openId.value = d.id
  attempts.value = []
  try {
    attempts.value = (await api.attempts(props.campaignId, d.id)).items
  } catch (err) {
    if (err instanceof ApiError) error.value = err
    else throw err
  }
}

watch(
  () => [props.campaignId, props.filter] as const,
  () => {
    openId.value = null
    void load(true)
  },
  { immediate: true, deep: true },
)

function time(s: string | null): string {
  return s ? new Date(s).toLocaleTimeString('tr-TR') : '—'
}
</script>

<template>
  <section
    class="card delivery-list"
    data-test="delivery-list"
  >
    <header class="actions">
      <h3>
        Teslimatlar
        <span
          v-if="filter.final_reason"
          class="badge badge--muted"
          data-test="filter-reason"
        >{{ reasonLabel(filter.final_reason) }}</span>
        <span
          v-if="filter.status"
          class="badge badge--muted"
        >{{ DELIVERY_STATUS_LABELS[filter.status as keyof typeof DELIVERY_STATUS_LABELS] ?? filter.status }}</span>
      </h3>
      <button
        class="btn btn--ghost"
        @click="emit('close')"
      >
        Kapat
      </button>
    </header>
    <ErrorBanner :error="error" />
    <table>
      <thead>
        <tr>
          <th scope="col">
            Kanal
          </th>
          <th scope="col">
            Alıcı
          </th>
          <th scope="col">
            Durum
          </th>
          <th scope="col">
            Deneme
          </th>
          <th scope="col">
            Son hata
          </th>
          <th scope="col">
            Gönderim / son tarih
          </th>
        </tr>
      </thead>
      <tbody>
        <template
          v-for="d in items"
          :key="d.id"
        >
          <tr
            class="clickable"
            data-test="delivery"
            @click="toggle(d)"
          >
            <td>{{ CHANNEL_LABELS[d.channel] }}</td>
            <td>{{ d.recipient }}</td>
            <td>
              {{ DELIVERY_STATUS_LABELS[d.status] ?? d.status }}
              <span
                v-if="d.final_reason"
                class="muted"
              >· {{ reasonLabel(d.final_reason) }}</span>
            </td>
            <td>{{ d.attempt_count }} <span class="muted">(hata {{ d.error_count }}, 429 {{ d.throttle_count }})</span></td>
            <td>{{ d.last_error_code ?? '—' }}</td>
            <td>{{ d.sent_at ? time(d.sent_at) : `son: ${time(d.deadline_at)}` }}</td>
          </tr>
          <tr
            v-if="openId === d.id"
            data-test="attempts"
          >
            <td colspan="6">
              <p
                v-if="!attempts.length"
                class="muted"
              >
                Deneme kaydı yok.
              </p>
              <ol v-else>
                <li
                  v-for="a in attempts"
                  :key="a.attempt_no"
                >
                  #{{ a.attempt_no }} {{ time(a.started_at) }} · {{ a.outcome ?? 'sürüyor' }}
                  <span v-if="a.http_status">· HTTP {{ a.http_status }}</span>
                  <span v-if="a.latency_ms !== null">· {{ a.latency_ms }} ms</span>
                  <span
                    v-if="a.error"
                    class="muted"
                  >· {{ a.error }}</span>
                </li>
              </ol>
            </td>
          </tr>
        </template>
      </tbody>
    </table>
    <p
      v-if="!loading && !items.length && !error"
      class="muted"
    >
      Bu filtreyle teslimat yok.
    </p>
    <button
      v-if="cursor"
      class="btn"
      :disabled="loading"
      data-test="more"
      @click="load(false)"
    >
      Daha fazla
    </button>
  </section>
</template>
