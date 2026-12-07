<script setup lang="ts">
// Step 4: preview and approval. The preview renders the saved content for a
// sample recipient and checks every eligible recipient on the server. The
// approval sends the versions shown here; the server re-validates, renders
// and checks every message inside one transaction (ARCHITECTURE §6), and its
// counts are the real ones: a difference from the preview is shown.
import { computed, onMounted, ref } from 'vue'
import { BUCKETS } from '@/api/types'
import { audienceDiff, recipientViolations } from '@/lib/approval'
import { BUCKET_LABELS, CHANNEL_LABELS, fmt } from '@/lib/labels'
import { useCampaignStore } from '@/stores/campaign'
import BucketTable from './BucketTable.vue'
import ErrorBanner from './ErrorBanner.vue'
import IssueList from './IssueList.vue'

const emit = defineEmits<{ monitor: [] }>()
const store = useCampaignStore()

const c = computed(() => store.campaign)
const pv = computed(() => store.preview)
const confirming = ref(false)
const sampleUser = ref('')

const canApprove = computed(() => c.value?.status === 'content_ready' && store.busy === null)
const totalViolations = computed(() =>
  Object.values(pv.value?.stats ?? {}).reduce((s, st) => s + (st?.violations ?? 0), 0),
)
const eligibleTotal = computed(() =>
  Object.values(store.audience?.channels ?? {}).reduce((s, ch) => s + (ch?.eligible ?? 0), 0),
)
const diff = computed(() =>
  store.approveResult ? audienceDiff(store.approvedFrom, store.approveResult.audience) : [],
)
const violations = computed(() =>
  store.error?.code === 'RECIPIENT_LIMIT_EXCEEDED' ? recipientViolations(store.error.details) : null,
)
// Every sample is a length violation: say so; otherwise stay general.
const onlyLength = computed(
  () => !!violations.value && violations.value.samples.every((v) => v.code.endsWith('_too_long')),
)
const validationIssues = computed(() =>
  store.error?.code === 'VALIDATION_FAILED' && Array.isArray(store.error.details)
    ? (store.error.details as { code: string; message: string }[])
    : [],
)

function refresh() {
  const n = Number.parseInt(sampleUser.value, 10)
  return store.loadPreview(Number.isFinite(n) && n > 0 ? n : undefined)
}

async function approve() {
  confirming.value = false
  await store.approve()
}

onMounted(() => {
  if (c.value && c.value.content_version > 0 && !c.value.approved_at) void refresh()
})
</script>

<template>
  <section
    v-if="c"
    class="card"
  >
    <h2>Önizleme ve onay</h2>

    <div class="actions">
      <label class="inline">
        Örnek alıcı (kullanıcı no)
        <input
          v-model="sampleUser"
          type="number"
          min="1"
          placeholder="ilk uygun alıcı"
          data-test="sample-user"
        >
      </label>
      <button
        class="btn"
        :disabled="store.busy !== null"
        data-test="refresh-preview"
        @click="refresh"
      >
        {{ store.busy === 'preview' ? 'Hesaplanıyor…' : 'Önizlemeyi yenile' }}
      </button>
    </div>

    <template v-if="pv">
      <div
        v-if="pv.sample"
        class="sample"
        data-test="sample"
      >
        <h3>#{{ pv.sample.user_id }} · {{ pv.sample.first_name }} · {{ pv.sample.city }}</h3>
        <div v-if="pv.sample.sms">
          <h4>
            SMS
            <span
              class="badge"
              :class="pv.sample.sms.encoding === 'UCS2' ? 'badge--warn' : 'badge--ok'"
              data-test="sample-sms-units"
            >{{ pv.sample.sms.encoding === 'UCS2' ? 'UCS-2' : 'GSM-7' }} · {{ pv.sample.sms.units }}/{{ pv.sample.sms.limit }}</span>
          </h4>
          <pre class="message">{{ pv.sample.sms.text }}</pre>
          <IssueList :issues="pv.sample.sms.issues" />
        </div>
        <div v-if="pv.sample.email">
          <h4>E-posta</h4>
          <p><strong>Konu:</strong> {{ pv.sample.email.subject }}</p>
          <pre class="message">{{ pv.sample.email.body }}</pre>
          <IssueList :issues="pv.sample.email.issues" />
        </div>
      </div>
      <p
        v-else
        class="muted"
      >
        Uygun alıcı yok; örnek gösterilemiyor.
      </p>

      <h3>Kitle geneli</h3>
      <table data-test="preview-stats">
        <thead>
          <tr>
            <th scope="col">
              Kanal
            </th>
            <th scope="col">
              Uygun alıcı
            </th>
            <th scope="col">
              GSM-7 / UCS-2
            </th>
            <th scope="col">
              En büyük birim
            </th>
            <th scope="col">
              Kural ihlali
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
            <td>{{ fmt(pv.stats[ch]?.recipients ?? 0) }}</td>
            <td>{{ ch === 'sms' ? `${fmt(pv.stats[ch]?.gsm7 ?? 0)} / ${fmt(pv.stats[ch]?.ucs2 ?? 0)}` : '—' }}</td>
            <td>{{ ch === 'sms' ? (pv.stats[ch]?.max_units ?? 0) : '—' }}</td>
            <td :class="{ 'tone-danger': (pv.stats[ch]?.violations ?? 0) > 0 }">
              {{ fmt(pv.stats[ch]?.violations ?? 0) }}
            </td>
          </tr>
        </tbody>
      </table>
      <p
        v-if="totalViolations > 0"
        class="tone-danger"
        data-test="preview-violations"
      >
        {{ fmt(totalViolations) }} alıcının mesajı kuralları aşıyor. Bu haliyle onay reddedilir; içeriği kısaltın.
      </p>
    </template>

    <template v-if="store.audience">
      <h3>Kanal başına kitle</h3>
      <BucketTable
        :audience="store.audience"
        :channels="c.channels"
      />
    </template>

    <ErrorBanner
      v-if="!violations"
      :error="store.error"
    />
    <p
      v-if="violations"
      class="notice tone-danger"
      role="alert"
      :data-code="store.error?.code"
      data-test="approve-violations"
    >
      <template v-if="onlyLength">
        {{ fmt(violations.count) }} alıcının mesajı karakter sınırını aşıyor; hiçbir mesaj gönderilmedi. Metni kısaltıp tekrar deneyin.
      </template>
      <template v-else>
        {{ fmt(violations.count) }} alıcının mesajı kurallara uymuyor; hiçbir mesaj gönderilmedi. İçeriği düzeltip tekrar deneyin.
      </template>
    </p>
    <IssueList :issues="validationIssues" />

    <div
      v-if="!store.approveResult && c.approved_at"
      class="notice tone-ok"
      data-test="already-approved"
    >
      Kampanya {{ new Date(c.approved_at).toLocaleString('tr-TR') }} tarihinde onaylandı
      (segment sürümü {{ c.approved_segment_version }}, içerik sürümü {{ c.approved_content_version }}).
      <button
        class="btn btn--primary"
        @click="emit('monitor')"
      >
        Canlı izlemeye geç
      </button>
    </div>
    <div
      v-else-if="!store.approveResult"
      class="actions"
    >
      <button
        class="btn btn--primary"
        :disabled="!canApprove"
        data-test="approve"
        @click="confirming = true"
      >
        Onayla ve gönder
      </button>
      <span
        v-if="c.status !== 'content_ready'"
        class="muted"
        data-test="approve-blocked"
      >Onay için kampanyanın içeriği kayıtlı ve güncel olmalı (durum: {{ c.status }}).</span>
    </div>

    <div
      v-if="confirming"
      class="dialog"
      role="dialog"
      aria-modal="true"
      aria-labelledby="approve-title"
      data-test="confirm-dialog"
    >
      <h3 id="approve-title">
        Kampanya onaylansın mı?
      </h3>
      <p>
        Segment sürümü {{ c.segment_version }}, içerik sürümü {{ c.content_version }}.
        Önizlemeye göre yaklaşık {{ fmt(eligibleTotal) }} mesaj kuyruğa alınacak.
        Onaydan sonra segment ve içerik değiştirilemez.
      </p>
      <div class="actions">
        <button
          class="btn btn--primary"
          data-test="confirm"
          @click="approve"
        >
          Evet, onayla
        </button>
        <button
          class="btn btn--ghost"
          data-test="dismiss"
          @click="confirming = false"
        >
          Vazgeç
        </button>
      </div>
    </div>

    <div
      v-if="store.approveResult"
      class="notice tone-ok"
      data-test="approved"
    >
      <p>
        <strong>{{ store.approveResult.replayed ? 'Kampanya bu sürümlerle zaten onaylanmıştı.' : 'Kampanya onaylandı.' }}</strong>
        {{ fmt(store.approveResult.deliveries_created) }} mesaj kuyruğa alındı.
      </p>
      <div
        v-if="diff.length"
        data-test="approve-diff"
      >
        <p>Onay anındaki gerçek sayılar önizlemeden farklı:</p>
        <ul>
          <li
            v-for="d in diff"
            :key="`${d.channel}-${d.bucket}`"
            :data-channel="d.channel"
            :data-bucket="d.bucket"
          >
            {{ CHANNEL_LABELS[d.channel] }} · {{ BUCKET_LABELS[d.bucket] }}: önizleme {{ fmt(d.previewed) }} → onay {{ fmt(d.approved) }}
          </li>
        </ul>
      </div>
      <table
        v-else
        class="muted"
      >
        <tbody>
          <tr
            v-for="(a, ch) in store.approveResult.audience"
            :key="ch"
          >
            <th scope="row">
              {{ CHANNEL_LABELS[ch] }}
            </th>
            <td
              v-for="b in BUCKETS"
              :key="b"
            >
              {{ BUCKET_LABELS[b] }}: {{ fmt(a?.[b] ?? 0) }}
            </td>
          </tr>
        </tbody>
      </table>
      <button
        class="btn btn--primary"
        data-test="to-monitor"
        @click="emit('monitor')"
      >
        Canlı izlemeye geç
      </button>
    </div>
  </section>
</template>
