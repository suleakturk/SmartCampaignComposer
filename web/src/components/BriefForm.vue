<script setup lang="ts">
// Step 1: a new campaign from a natural-language brief, or reopen one.
import { computed, onMounted, ref } from 'vue'
import { CHANNELS, type Channel, type CreateCampaignInput } from '@/api/types'
import { CAMPAIGN_STATUS_LABELS, CHANNEL_LABELS } from '@/lib/labels'
import { useCampaignStore } from '@/stores/campaign'

// Server limits (internal/campaign MaxNameLen, MaxBriefLen).
const MAX_NAME = 200
const MAX_BRIEF = 4000

// The form only collects the input; the shell creates the campaign and
// navigates, because this form disappears as soon as a campaign is open.
const emit = defineEmits<{ open: [id: string]; create: [input: CreateCampaignInput] }>()
const store = useCampaignStore()

const name = ref('')
const brief = ref('')
const channels = ref<Channel[]>(['sms', 'email'])

const canSubmit = computed(
  () =>
    name.value.trim() !== '' &&
    brief.value.trim() !== '' &&
    name.value.length <= MAX_NAME &&
    brief.value.length <= MAX_BRIEF &&
    channels.value.length > 0 &&
    store.busy === null,
)

function submit() {
  if (!canSubmit.value) return
  emit('create', { name: name.value.trim(), brief: brief.value.trim(), channels: [...channels.value] })
}

onMounted(() => void store.loadList())
</script>

<template>
  <section class="card">
    <h2>Yeni kampanya</h2>
    <form
      class="form"
      @submit.prevent="submit"
    >
      <label>
        Kampanya adı
        <input
          v-model="name"
          type="text"
          :maxlength="MAX_NAME"
          data-test="name"
        >
      </label>
      <label>
        Brief
        <textarea
          v-model="brief"
          rows="5"
          :maxlength="MAX_BRIEF"
          placeholder="Örn. Son 30 günde sepetine ürün ekleyip satın almayan İstanbul'daki müşterilere SEPET30 koduyla %30 indirim duyur."
          data-test="brief"
        />
        <span class="muted">{{ brief.length }}/{{ MAX_BRIEF }}</span>
      </label>
      <fieldset>
        <legend>Kanallar</legend>
        <label
          v-for="ch in CHANNELS"
          :key="ch"
          class="inline"
        >
          <input
            v-model="channels"
            type="checkbox"
            :value="ch"
            :data-test="`channel-${ch}`"
          >
          {{ CHANNEL_LABELS[ch] }}
        </label>
      </fieldset>
      <button
        type="submit"
        class="btn btn--primary"
        :disabled="!canSubmit"
        data-test="create"
      >
        {{ store.busy === 'create' ? 'Oluşturuluyor…' : 'Kampanyayı oluştur' }}
      </button>
    </form>
  </section>

  <section
    v-if="store.campaigns.length"
    class="card"
  >
    <h2>Son kampanyalar</h2>
    <ul class="campaign-list">
      <li
        v-for="c in store.campaigns"
        :key="c.id"
      >
        <a
          :href="`#/campaigns/${c.id}`"
          @click.prevent="emit('open', c.id)"
        >{{ c.name }}</a>
        <span class="badge badge--muted">{{ CAMPAIGN_STATUS_LABELS[c.status] ?? c.status }}</span>
        <span class="muted">{{ c.channels.map((ch) => CHANNEL_LABELS[ch]).join(', ') }}</span>
      </li>
    </ul>
  </section>
</template>
