import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../App.vue'
import { currentHash, setHash } from '../lib/hash'
import { WORKFLOW_STEPS } from '../workflow'
import { CID, campaign, flush, json, mockFetch } from './helpers'

const info = { llm_provider: 'mock', llm_model: 'claude-sonnet-5-5', demo: true, auth: 'none' }

beforeEach(() => {
  setActivePinia(createPinia())
  setHash('#/')
})
afterEach(() => vi.unstubAllGlobals())

function mountApp() {
  return mount(App, { global: { plugins: [createPinia()] } })
}

describe('App shell', () => {
  it('renders the product title and the demo note', async () => {
    mockFetch({ 'GET /info': () => json(200, info), 'GET /campaigns': () => json(200, { items: [] }) })
    const wrapper = mountApp()
    await flush()
    expect(wrapper.get('h1').text()).toBe('Smart Campaign Composer')
    expect(wrapper.get('[data-test="demo-note"]').text()).toContain('kimlik doğrulama yok')
    expect(wrapper.get('[data-test="demo-note"]').text()).toContain('Model: mock')
  })

  it('lists the five campaign steps in flow order', () => {
    mockFetch({ 'GET /info': () => json(200, info), 'GET /campaigns': () => json(200, { items: [] }) })
    const wrapper = mountApp()
    const steps = wrapper.findAll('nav[aria-label="Kampanya adımları"] li')
    expect(steps.map((s) => s.attributes('data-step'))).toEqual([
      'brief',
      'segment',
      'content',
      'approve',
      'monitor',
    ])
    expect(steps).toHaveLength(WORKFLOW_STEPS.length)
  })

  it('without a campaign only the brief step can be opened', async () => {
    mockFetch({ 'GET /info': () => json(200, info), 'GET /campaigns': () => json(200, { items: [] }) })
    const wrapper = mountApp()
    await flush()
    const disabled = wrapper
      .findAll('nav li')
      .filter((li) => li.get('button').attributes('disabled') !== undefined)
      .map((li) => li.attributes('data-step'))
    expect(disabled).toEqual(['segment', 'content', 'approve', 'monitor'])
    expect(wrapper.find('[data-test="brief"]').exists()).toBe(true)
  })

  it('lists recent campaigns as a table and opens one from its row', async () => {
    mockFetch({
      'GET /info': () => json(200, info),
      'GET /campaigns': () => json(200, { items: [campaign({ status: 'completed', channels: ['email'] })] }),
      [`GET /campaigns/${CID}`]: () => json(200, campaign({ status: 'completed', channels: ['email'] })),
      [`GET /campaigns/${CID}/stats`]: () => json(404, { error: { code: 'NOT_FOUND', message: 'x' } }),
    })
    const wrapper = mountApp()
    await flush()
    const row = wrapper.get(`[data-test="campaign-list"] tbody tr[data-campaign="${CID}"]`)
    const cells = row.findAll('td')
    expect(wrapper.findAll('[data-test="campaign-list"] thead th').map((th) => th.text())).toEqual([
      'Kampanya',
      'Durum',
      'Kanallar',
      'Oluşturulma',
      'Aç',
    ])
    expect(cells[0]!.text()).toContain('Sepet hatırlatma')
    expect(cells[0]!.text()).toContain('İstanbul sepet terk edenlere SEPET30')
    expect(cells[1]!.get('.badge').classes()).toContain('status--completed')
    expect(cells[1]!.text()).toBe('Tamamlandı')
    expect(cells[2]!.text()).toBe('E-posta')
    await row.trigger('click')
    await flush()
    expect(currentHash()).toMatch(new RegExp(`^#/campaigns/${CID}/`))
    wrapper.unmount()
  })

  it('opens the campaign of the hash and moves to its next step', async () => {
    setHash(`#/campaigns/${CID}`)
    mockFetch({
      'GET /info': () => json(200, info),
      [`GET /campaigns/${CID}`]: () => json(200, campaign({ status: 'segment_ready', content_version: 0 })),
      [`GET /campaigns/${CID}/audience`]: () =>
        json(200, { matched: 0, channels: {}, reachable_any_channel: 0, samples: [] }),
    })
    const wrapper = mountApp()
    await flush()
    expect(currentHash()).toBe(`#/campaigns/${CID}/content`)
    expect(wrapper.get('li[data-step="content"]').classes()).toContain('is-active')
    expect(wrapper.get('li[data-step="approve"] button').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('creates a campaign from the brief form and opens its segment step', async () => {
    const { calls } = mockFetch({
      'GET /info': () => json(200, info),
      'GET /campaigns': () => json(200, { items: [] }),
      'POST /campaigns': () => json(201, campaign({ status: 'draft', segment_version: 0, content_version: 0 })),
    })
    const wrapper = mountApp()
    await flush()
    await wrapper.get('[data-test="name"]').setValue('Sepet')
    await wrapper.get('[data-test="brief"]').setValue('İstanbul sepet terk edenler')
    await wrapper.get('[data-test="channel-email"]').setValue(false)
    await wrapper.get('form').trigger('submit')
    await flush()
    expect(calls.find((c) => c.method === 'POST')?.body).toEqual({
      name: 'Sepet',
      brief: 'İstanbul sepet terk edenler',
      channels: ['sms'],
    })
    expect(currentHash()).toBe(`#/campaigns/${CID}/segment`)
    expect(wrapper.find('[data-test="generate"]').exists()).toBe(true)
    wrapper.unmount()
  })
})
