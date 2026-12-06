<script setup lang="ts">
// Per-channel audience buckets (ARCHITECTURE §4.2): every matched user falls
// into exactly one bucket per channel, so each row adds up to `matched`.
import { computed } from 'vue'
import { BUCKETS, type AudienceView, type Channel } from '@/api/types'
import { BUCKET_LABELS, CHANNEL_LABELS, fmt } from '@/lib/labels'

const props = defineProps<{
  audience: AudienceView
  channels: Channel[]
}>()

const rows = computed(() =>
  props.channels.map((ch) => {
    const counts = props.audience.channels[ch]
    const sum = counts ? BUCKETS.reduce((s, b) => s + counts[b], 0) : 0
    return { channel: ch, counts, sum, consistent: sum === props.audience.matched }
  }),
)
</script>

<template>
  <div class="bucket-table">
    <p class="bucket-table__summary">
      Segmente uyan: <strong data-test="matched">{{ fmt(audience.matched) }}</strong> kişi ·
      en az bir kanaldan ulaşılabilir: <strong data-test="reachable">{{ fmt(audience.reachable_any_channel) }}</strong>
    </p>
    <table>
      <thead>
        <tr>
          <th scope="col">
            Kanal
          </th>
          <th
            v-for="b in BUCKETS"
            :key="b"
            scope="col"
            :data-bucket="b"
          >
            {{ BUCKET_LABELS[b] }}
          </th>
          <th scope="col">
            Toplam
          </th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="row in rows"
          :key="row.channel"
          :data-channel="row.channel"
        >
          <th scope="row">
            {{ CHANNEL_LABELS[row.channel] }}
          </th>
          <td
            v-for="b in BUCKETS"
            :key="b"
            :data-bucket="b"
            :class="{ 'is-eligible': b === 'eligible' }"
          >
            {{ row.counts ? fmt(row.counts[b]) : '—' }}
          </td>
          <td
            data-test="sum"
            :class="{ 'is-inconsistent': !row.consistent }"
          >
            {{ fmt(row.sum) }}
          </td>
        </tr>
      </tbody>
    </table>
    <p
      v-if="rows.some((r) => !r.consistent)"
      class="tone-danger"
      data-test="inconsistent"
    >
      Kova toplamı eşleşen kişi sayısına eşit değil; sayılar tutarsız.
    </p>

    <template v-if="audience.samples.length">
      <h4>Örnek kişiler</h4>
      <table class="bucket-table__samples">
        <thead>
          <tr>
            <th scope="col">
              Kullanıcı
            </th>
            <th scope="col">
              Ad
            </th>
            <th scope="col">
              Şehir
            </th>
            <th
              v-for="ch in channels"
              :key="ch"
              scope="col"
            >
              {{ CHANNEL_LABELS[ch] }}
            </th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="s in audience.samples"
            :key="s.user_id"
            data-test="sample"
          >
            <td>#{{ s.user_id }}</td>
            <td>{{ s.first_name }}</td>
            <td>{{ s.city }}</td>
            <td
              v-for="ch in channels"
              :key="ch"
              :data-channel="ch"
            >
              <span
                v-if="s[ch]"
                class="badge"
                :class="s[ch] === 'eligible' ? 'badge--ok' : 'badge--muted'"
              >{{ BUCKET_LABELS[s[ch]!] }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </template>
  </div>
</template>
