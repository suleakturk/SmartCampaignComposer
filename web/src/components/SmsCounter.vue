<script setup lang="ts">
// Encoding badge and unit counter for an SMS template while it is edited.
// Client-side and indicative only (lib/smsUnits.ts): the server's preview
// and the approval transaction measure every rendered message exactly.
import { computed } from 'vue'
import { estimateTemplate } from '@/lib/smsUnits'

const props = defineProps<{ text: string }>()

const est = computed(() => estimateTemplate(props.text))
const over = computed(() => est.value.static.units > est.value.static.limit)
const mayExceed = computed(() => !over.value && est.value.worstCase > est.value.static.limit)
</script>

<template>
  <div
    class="sms-counter"
    data-test="sms-counter"
  >
    <span
      class="badge"
      :class="est.static.encoding === 'UCS2' ? 'badge--warn' : 'badge--ok'"
      data-test="encoding"
    >{{ est.static.encoding === 'UCS2' ? 'UCS-2' : 'GSM-7' }}</span>
    <span
      data-test="units"
      :class="{ 'tone-danger': over }"
    >{{ est.static.units }}/{{ est.static.limit }}</span>
    <span
      v-if="est.variables > 0"
      class="muted"
      data-test="worst-case"
      :class="{ 'tone-warn': mayExceed }"
    >
      + {{ est.variables }} değişken → en kötü ≈ {{ est.worstCase }}/{{ est.static.limit }}
      (değişken başına {{ est.valueLen }} karakter varsayımı)
    </span>
    <span
      v-if="over"
      class="tone-danger"
      data-test="over"
    >Tek SMS sınırını aşıyor.</span>
    <span class="muted sms-counter__note">Tahmini; kesin sayı önizlemede.</span>
  </div>
</template>
