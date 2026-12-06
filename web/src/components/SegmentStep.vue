<script setup lang="ts">
// Step 2: the segment. The model proposes a JSON AST; the server validates it
// and counts the audience. The user can edit the AST by hand (PUT /segment,
// validated again on the server). LLM output is never run as SQL.
import { computed, ref, watch } from 'vue'
import { useCampaignStore } from '@/stores/campaign'
import { editable } from '@/workflow'
import BucketTable from './BucketTable.vue'
import IssueList from './IssueList.vue'

const emit = defineEmits<{ next: [] }>()
const store = useCampaignStore()

const c = computed(() => store.campaign)
const canEdit = computed(() => editable(c.value))
const result = computed(() => store.segmentResult)

const editorText = ref('')
const editing = ref(false)

function pretty(v: unknown): string {
  return v === null || v === undefined ? '' : JSON.stringify(v, null, 2)
}

// The editor shows the stored segment, or a rejected proposal to fix.
watch(
  () => [c.value?.segment, result.value] as const,
  ([stored, res]) => {
    if (editing.value) return
    editorText.value = pretty(res && !res.saved ? res.segment : stored)
  },
  { immediate: true },
)

async function save() {
  if (await store.saveSegment(editorText.value)) editing.value = false
}

async function generate() {
  editing.value = false
  await store.generateSegment()
}

function startEdit() {
  editing.value = true
}

function cancelEdit() {
  editing.value = false
  editorText.value = pretty(c.value?.segment)
  store.segmentIssues = []
}
</script>

<template>
  <section
    v-if="c"
    class="card"
  >
    <h2>Hedef kitle</h2>
    <p class="muted">
      Brief: {{ c.brief }}
    </p>

    <div class="actions">
      <button
        class="btn btn--primary"
        :disabled="!canEdit || store.busy !== null"
        data-test="generate"
        @click="generate"
      >
        {{ store.busy === 'segment' ? 'Model çalışıyor…' : c.segment_version > 0 ? 'Yeniden üret' : 'Brief\'ten segment üret' }}
      </button>
      <span
        v-if="!canEdit"
        class="muted"
      >Kampanya onaylandı; segment artık değişemez.</span>
    </div>

    <div
      v-if="result && result.unsupported_criteria.length"
      class="notice tone-warn"
      data-test="unsupported"
    >
      <strong>Desteklenmeyen kriterler</strong> (segmente eklenmedi):
      <ul>
        <li
          v-for="u in result.unsupported_criteria"
          :key="u"
        >
          {{ u }}
        </li>
      </ul>
    </div>

    <p
      v-if="result && !result.saved"
      class="tone-danger"
      data-test="not-saved"
    >
      Modelin önerisi doğrulamadan geçmedi ve kaydedilmedi. Aşağıda elle düzeltebilirsiniz.
    </p>
    <IssueList
      :issues="store.segmentIssues"
      title="Doğrulama"
    />

    <p
      v-if="c.segment_explanation"
      data-test="explanation"
    >
      <strong>Kural:</strong> {{ c.segment_explanation }}
      <span class="muted">(sürüm {{ c.segment_version }})</span>
    </p>

    <details
      :open="editing || (result !== null && !result.saved)"
      class="segment-editor"
    >
      <summary>Segment kuralı (JSON)</summary>
      <textarea
        v-model="editorText"
        rows="12"
        spellcheck="false"
        :readonly="!canEdit"
        data-test="segment-json"
        @input="startEdit"
      />
      <div
        v-if="canEdit"
        class="actions"
      >
        <button
          class="btn"
          :disabled="store.busy !== null || editorText.trim() === ''"
          data-test="save-segment"
          @click="save"
        >
          Kuralı kaydet
        </button>
        <button
          v-if="editing"
          class="btn btn--ghost"
          @click="cancelEdit"
        >
          Vazgeç
        </button>
      </div>
    </details>

    <template v-if="store.audience">
      <h3>Kanal başına kitle</h3>
      <BucketTable
        :audience="store.audience"
        :channels="c.channels"
      />
      <div class="actions">
        <button
          class="btn"
          :disabled="store.busy !== null"
          @click="store.loadAudience()"
        >
          Sayıları yenile
        </button>
        <button
          class="btn btn--primary"
          :disabled="c.segment_version === 0"
          data-test="next"
          @click="emit('next')"
        >
          Mesajlara geç
        </button>
      </div>
    </template>
  </section>
</template>
