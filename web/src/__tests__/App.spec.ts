import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import App from '../App.vue'
import { WORKFLOW_STEPS } from '../workflow'

describe('App shell', () => {
  it('renders the product title', () => {
    const wrapper = mount(App)
    expect(wrapper.get('h1').text()).toBe('Smart Campaign Composer')
  })

  it('lists the five campaign steps in flow order', () => {
    const wrapper = mount(App)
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
})
