<script setup lang="ts">
import type { ApiError } from '@/api/client'
import { ERROR_HINTS } from '@/lib/labels'

defineProps<{ error: ApiError | null }>()
</script>

<template>
  <div
    v-if="error"
    class="error-banner"
    role="alert"
    data-test="error"
    :data-code="error.code"
  >
    <strong>{{ ERROR_HINTS[error.code] ?? error.code }}</strong>
    <span>{{ error.message }}</span>
    <code class="muted">{{ error.code }}</code>
  </div>
</template>
