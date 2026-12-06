// Live dashboard state: the campaign's stats stream (GET .../stream, SSE:
// `stats` every interval, one `end` when nothing more will change) and the
// delivery health (GET /health/delivery, polled).
//
// A stream that drops before `end` is reopened after a growing delay; after
// `end` it is never reopened. The server sends a full snapshot on every
// event, so a reconnect loses nothing.

import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { ApiError, api } from '@/api/client'
import type { SSEEvent } from '@/api/sse'
import type { DeliveryHealth, ErrorPayload, Stats } from '@/api/types'

export const RECONNECT_DELAYS_MS = [1000, 2000, 5000, 10000] as const
export const HEALTH_INTERVAL_MS = 5000

export const useMonitorStore = defineStore('monitor', () => {
  const campaignId = ref<string | null>(null)
  const stats = ref<Stats | null>(null)
  const ended = ref(false)
  const connected = ref(false)
  const reconnects = ref(0)
  const error = ref<ApiError | null>(null)
  const health = ref<DeliveryHealth | null>(null)
  const healthError = ref<ApiError | null>(null)

  let controller: AbortController | null = null
  let retryTimer: ReturnType<typeof setTimeout> | null = null
  let healthTimer: ReturnType<typeof setInterval> | null = null

  const running = computed(() => campaignId.value !== null && !ended.value)

  function handleEvent(ev: SSEEvent) {
    let data: unknown
    try {
      data = JSON.parse(ev.data)
    } catch {
      return
    }
    switch (ev.event) {
      case 'stats':
        stats.value = data as Stats
        error.value = null
        reconnects.value = 0 // the connection works; a later drop starts from the first delay
        return
      case 'end':
        ended.value = true
        return
      case 'error':
        error.value = new ApiError(200, data as ErrorPayload)
        return
    }
  }

  async function connect(id: string) {
    const ctl = new AbortController()
    controller = ctl
    try {
      connected.value = true
      await api.streamStats(id, handleEvent, ctl.signal)
    } catch (err) {
      if (ctl.signal.aborted) return
      error.value = err instanceof ApiError ? err : null
      // A campaign that does not exist will not appear by retrying.
      if (err instanceof ApiError && err.status === 404) {
        ended.value = true
      }
    } finally {
      connected.value = false
      if (controller === ctl) controller = null
    }
    if (ctl.signal.aborted || ended.value || campaignId.value !== id) {
      if (ended.value) stopHealth()
      return
    }
    const delay = RECONNECT_DELAYS_MS[Math.min(reconnects.value, RECONNECT_DELAYS_MS.length - 1)]
    reconnects.value++
    retryTimer = setTimeout(() => {
      retryTimer = null
      if (campaignId.value === id && !ended.value) void connect(id)
    }, delay)
  }

  async function refreshHealth() {
    try {
      health.value = await api.deliveryHealth()
      healthError.value = null
    } catch (err) {
      if (err instanceof ApiError) healthError.value = err
    }
  }

  function stopHealth() {
    if (healthTimer) clearInterval(healthTimer)
    healthTimer = null
  }

  function start(id: string) {
    if (campaignId.value === id && (connected.value || retryTimer || ended.value)) return
    stop()
    campaignId.value = id
    stats.value = null
    ended.value = false
    reconnects.value = 0
    error.value = null
    void connect(id)
    void refreshHealth()
    healthTimer = setInterval(() => void refreshHealth(), HEALTH_INTERVAL_MS)
  }

  function stop() {
    controller?.abort()
    controller = null
    if (retryTimer) clearTimeout(retryTimer)
    retryTimer = null
    stopHealth()
    campaignId.value = null
    connected.value = false
  }

  return {
    campaignId,
    stats,
    ended,
    connected,
    reconnects,
    error,
    health,
    healthError,
    running,
    handleEvent,
    start,
    stop,
    refreshHealth,
  }
})
