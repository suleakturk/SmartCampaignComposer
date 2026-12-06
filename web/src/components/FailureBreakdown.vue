<script setup lang="ts">
// The "failed" card split by final_reason (ARCHITECTURE §7.7.1, §11). The
// deadline (retry_deadline_exceeded) is a time-out, not a rejection, so it
// has its own card and colour, with the part that was never attempted.
// Every reason opens the delivery list filtered by it.
import { computed } from 'vue'
import type { DeliveryFilter, Stats } from '@/api/types'
import { DEADLINE_REASON, OTHER_REASONS, fmt, reasonLabel } from '@/lib/labels'
import { deadlineSummary, failureRows, totalFailed } from '@/lib/stats'

const props = defineProps<{ stats: Stats }>()
const emit = defineEmits<{ select: [filter: DeliveryFilter] }>()

const rows = computed(() => failureRows(props.stats))
const deadline = computed(() => deadlineSummary(props.stats))
const failed = computed(() => totalFailed(props.stats))
const cancelled = computed(() => Object.entries(props.stats.cancelled_by_reason ?? {}))
const skipped = computed(() => Object.entries(props.stats.skipped_by_reason ?? {}))
</script>

<template>
  <div class="breakdown">
    <div
      class="breakdown__card breakdown__card--failed"
      data-test="failed-card"
    >
      <h4>
        Başarısız <span data-test="failed-total">{{ fmt(failed) }}</span>
      </h4>
      <ul>
        <li
          v-for="r in rows"
          :key="r.reason"
          :data-reason="r.reason"
          :class="`tone-${r.tone}`"
        >
          <button
            class="link"
            :disabled="r.count === 0"
            @click="emit('select', { status: 'failed', final_reason: r.reason })"
          >
            {{ r.label }}
          </button>
          <span data-test="count">{{ fmt(r.count) }}</span>
        </li>
      </ul>
    </div>

    <div
      class="breakdown__card breakdown__card--deadline"
      :data-reason="DEADLINE_REASON"
      data-test="deadline-card"
    >
      <h4>
        <button
          class="link"
          :disabled="deadline.count === 0"
          data-test="deadline-link"
          @click="emit('select', { status: 'failed', final_reason: DEADLINE_REASON })"
        >
          {{ reasonLabel(DEADLINE_REASON) }} (30 dk)
        </button>
        <span data-test="count">{{ fmt(deadline.count) }}</span>
      </h4>
      <p class="muted">
        Hiç denenmedi: <span data-test="never-attempted">{{ fmt(deadline.neverAttempted) }}</span>
      </p>
    </div>

    <div
      v-if="cancelled.length || skipped.length"
      class="breakdown__card"
      data-test="other-card"
    >
      <h4>İptal ve atlanan</h4>
      <ul>
        <li
          v-for="[reason, n] in cancelled"
          :key="`c-${reason}`"
          :data-reason="reason"
          :class="{ 'tone-warn': reason === 'cancelled_outcome_unknown' && n > 0 }"
        >
          <button
            class="link"
            :disabled="n === 0"
            @click="emit('select', { status: 'cancelled', final_reason: reason })"
          >
            {{ OTHER_REASONS[reason] ?? reason }}
          </button>
          <span data-test="count">{{ fmt(n) }}</span>
        </li>
        <li
          v-for="[reason, n] in skipped"
          :key="`s-${reason}`"
          :data-reason="reason"
        >
          <button
            class="link"
            :disabled="n === 0"
            @click="emit('select', { status: 'skipped', final_reason: reason })"
          >
            {{ OTHER_REASONS[reason] ?? reason }}
          </button>
          <span data-test="count">{{ fmt(n) }}</span>
        </li>
      </ul>
      <p
        v-if="cancelled.some(([r, n]) => r === 'cancelled_outcome_unknown' && n > 0)"
        class="muted"
      >
        "Sonucu belirsiz": iptal sırasında yanıtı alınamayan istek; mesaj sağlayıcıya ulaşmış olabilir.
      </p>
    </div>
  </div>
</template>
