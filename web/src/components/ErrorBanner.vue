<script setup lang="ts">
import type { ApiError } from '@/api/client'
import { ERROR_HINTS } from '@/lib/labels'

// Codes whose details are listed next to the banner: the hint is enough here.
const DETAILED = new Set(['VALIDATION_FAILED'])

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
    <span v-if="!DETAILED.has(error.code) || !ERROR_HINTS[error.code]">{{ error.message }}</span>
  </div>
</template>
