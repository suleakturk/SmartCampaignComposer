<script setup lang="ts">
// Validation issues from the server: content issues carry a severity and a
// field, segment issues a JSON path. Errors first.
import { computed } from 'vue'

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
        data-test="issue"
      >
        <strong>{{ i.severity === 'warning' ? 'Uyarı' : 'Hata' }}</strong>
        <code v-if="i.field || i.path">{{ i.field ?? i.path }}</code>
        {{ i.message }}
        <code class="muted">{{ i.code }}</code>
      </li>
    </ul>
  </div>
</template>
