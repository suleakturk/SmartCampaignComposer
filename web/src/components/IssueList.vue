<script setup lang="ts">
// Validation issues from the server: content issues carry a severity and a
// field, segment issues a JSON path. Errors first. The stable code stays in
// data-code for tests and debugging; the user reads the message only.
import { computed } from 'vue'
import { FIELD_LABELS } from '@/lib/labels'

interface AnyIssue {
  code: string
  message: string
  severity?: 'error' | 'warning'
  field?: string
  path?: string
}

const props = defineProps<{ issues: AnyIssue[]; title?: string }>()

const sorted = computed(() =>
  [...props.issues].sort((a, b) => (a.severity === 'warning' ? 1 : 0) - (b.severity === 'warning' ? 1 : 0)),
)
</script>

<template>
  <div
    v-if="issues.length"
    class="issues"
  >
    <h4 v-if="title">
      {{ title }}
    </h4>
    <ul>
      <li
        v-for="(i, n) in sorted"
        :key="n"
        :class="i.severity === 'warning' ? 'tone-warn' : 'tone-danger'"
        :data-severity="i.severity ?? 'error'"
        :data-code="i.code"
        data-test="issue"
      >
        <strong>{{ i.severity === 'warning' ? 'Uyarı!' : 'Hata!' }}</strong>{{ ' ' }}
        <span v-if="i.field">{{ FIELD_LABELS[i.field] ?? i.field }}: </span>
        <code v-else-if="i.path">{{ i.path }}</code>
        {{ i.message }}
      </li>
    </ul>
  </div>
</template>
