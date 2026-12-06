<script setup lang="ts">
// Step 3: message content. Generation streams the model's tool input (SSE);
// the final `done` answer is validated on the server and saved only if it has
// no errors. The user can edit by hand; PUT /content validates again.
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import type { ContentInput } from '@/api/types'
import { CHANNEL_LABELS } from '@/lib/labels'
import { useCampaignStore } from '@/stores/campaign'
import { useContentStreamStore } from '@/stores/contentStream'
import { editable } from '@/workflow'
import ErrorBanner from './ErrorBanner.vue'
import IssueList from './IssueList.vue'
import SmsCounter from './SmsCounter.vue'

const emit = defineEmits<{ next: [] }>()
const store = useCampaignStore()
const gen = useContentStreamStore()

const c = computed(() => store.campaign)
const canEdit = computed(() => editable(c.value))
const hasSMS = computed(() => c.value?.channels.includes('sms') ?? false)
const hasEmail = computed(() => c.value?.channels.includes('email') ?? false)
const streaming = computed(() => gen.phase === 'streaming')

const form = ref<ContentInput>({ sms_body: '', email_subject: '', email_body: '' })
const dirty = ref(false)

function fromCampaign(): ContentInput {
  return {
    sms_body: c.value?.sms_body ?? '',
    email_subject: c.value?.email_subject ?? '',
    email_body: c.value?.email_body ?? '',
  }
}

// The form follows the stored content, or an unsaved proposal to fix, unless
// the user is editing.
watch(
  () => [c.value?.content_version, store.unsavedContent] as const,
  () => {
    if (dirty.value || streaming.value) return
    form.value = store.unsavedContent ? { ...store.unsavedContent } : fromCampaign()
  },
  { immediate: true },
)

// While streaming, the fields show the model's text as it arrives.
watch(
  () => gen.fields,
  (f) => {
    if (!streaming.value) return
    form.value = {
      sms_body: f.sms_body ?? '',
      email_subject: f.email_subject ?? '',
      email_body: f.email_body ?? '',
    }
  },
)

async function generate() {
  if (!c.value) return
  dirty.value = false
  await gen.start(c.value.id)
  if (gen.phase === 'error') form.value = store.unsavedContent ? { ...store.unsavedContent } : fromCampaign()
}

async function save() {
  if (await store.saveContent(form.value)) dirty.value = false
}

function revert() {
  dirty.value = false
  form.value = fromCampaign()
}

const issues = computed(() => (gen.phase === 'streaming' ? [] : store.contentIssues))

onBeforeUnmount(() => gen.stop())
</script>

<template>
  <section
    v-if="c"
    class="card"
  >
    <h2>Mesajlar</h2>
    <p class="muted">
      Kullanılabilir değişkenler: <code v-pre>{{first_name}}</code>, <code v-pre>{{last_name}}</code>, <code v-pre>{{city}}</code>
    </p>

    <div class="actions">
      <button
        class="btn btn--primary"
        :disabled="!canEdit || streaming || store.busy !== null"
        data-test="generate"
        @click="generate"
      >
        {{ streaming ? 'Model yazıyor…' : c.content_version > 0 ? 'Yeniden üret' : 'İçerik üret' }}
      </button>
      <button
        v-if="streaming"
        class="btn btn--ghost"
        data-test="stop"
        @click="gen.stop()"
      >
        Durdur
      </button>
      <span
        v-if="streaming"
        class="muted"
        data-test="attempt"
      >Deneme {{ gen.attempt || 1 }}</span>
      <span
        v-if="!canEdit"
        class="muted"
      >Kampanya onaylandı; içerik artık değişemez.</span>
    </div>

    <div
      v-for="r in gen.repairs"
      :key="r.attempt"
      class="notice tone-warn"
      data-test="repair"
    >
      Deneme {{ r.attempt - 1 }} doğrulamadan geçmedi; model hataları düzeltiyor (deneme {{ r.attempt }}).
      <IssueList :issues="r.issues" />
    </div>

    <ErrorBanner :error="gen.error" />
    <ErrorBanner :error="store.error" />

    <p
      v-if="gen.phase === 'done' && gen.result && !gen.result.saved"
      class="tone-danger"
      data-test="not-saved"
    >
      Üretilen içerik hatalı olduğu için kaydedilmedi; elle düzeltip kaydedebilirsiniz.
    </p>

    <div
      v-if="hasSMS"
      class="field"
    >
      <label>
        {{ CHANNEL_LABELS.sms }}
        <textarea
          v-model="form.sms_body"
          rows="4"
          :readonly="!canEdit || streaming"
          data-test="sms-body"
          @input="dirty = true"
        />
      </label>
      <SmsCounter :text="form.sms_body" />
    </div>

    <template v-if="hasEmail">
      <div class="field">
        <label>
          E-posta konusu
          <input
            v-model="form.email_subject"
            type="text"
            :readonly="!canEdit || streaming"
            data-test="email-subject"
            @input="dirty = true"
          >
        </label>
        <span
          class="muted"
          :class="{ 'tone-danger': [...form.email_subject].length > 80 }"
        >{{ [...form.email_subject].length }}/80 (değişkenler hariç)</span>
      </div>
      <div class="field">
        <label>
          E-posta gövdesi
          <textarea
            v-model="form.email_body"
            rows="8"
            :readonly="!canEdit || streaming"
            data-test="email-body"
            @input="dirty = true"
          />
        </label>
      </div>
    </template>

    <IssueList
      :issues="issues"
      title="Doğrulama"
    />

    <div
      v-if="canEdit"
      class="actions"
    >
      <button
        class="btn"
        :disabled="streaming || store.busy !== null || (!dirty && !store.unsavedContent && c.status !== 'segment_ready')"
        data-test="save-content"
        @click="save"
      >
        Kaydet
      </button>
      <button
        v-if="dirty"
        class="btn btn--ghost"
        @click="revert"
      >
        Değişiklikleri geri al
      </button>
      <span
        v-if="c.content_version > 0 && !dirty"
        class="muted"
      >Kayıtlı sürüm {{ c.content_version }}</span>
    </div>
    <div class="actions">
      <button
        class="btn btn--primary"
        :disabled="c.content_version === 0 || dirty || streaming || c.status === 'segment_ready'"
        data-test="next"
        @click="emit('next')"
      >
        Önizleme ve onaya geç
      </button>
      <span
        v-if="c.status === 'segment_ready' && c.content_version > 0"
        class="muted"
      >Segment değişti; onay için içeriği yeniden kaydedin.</span>
    </div>
  </section>
</template>
