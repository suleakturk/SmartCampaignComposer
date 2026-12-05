<script setup lang="ts">
import { WORKFLOW_STEPS } from './workflow'
</script>

<template>
  <div class="app">
    <header class="app__header">
      <h1>Smart Campaign Composer</h1>
    </header>
    <nav aria-label="Kampanya adımları">
      <ol class="app__steps">
        <li
          v-for="(step, index) in WORKFLOW_STEPS"
          :key="step.id"
          :data-step="step.id"
        >
          <span class="app__step-index">{{ index + 1 }}</span>
          {{ step.label }}
        </li>
      </ol>
    </nav>
    <main class="app__main" />
  </div>
</template>

<style scoped>
.app {
  font-family: system-ui, sans-serif;
  max-width: 960px;
  margin: 0 auto;
  padding: 1.5rem;
}
.app__steps {
  display: flex;
  gap: 1rem;
  list-style: none;
  padding: 0;
}
.app__step-index {
  display: inline-grid;
  place-items: center;
  width: 1.5rem;
  height: 1.5rem;
  margin-right: 0.25rem;
  border-radius: 50%;
  background: #e5e7eb;
  font-size: 0.8rem;
}
</style>
