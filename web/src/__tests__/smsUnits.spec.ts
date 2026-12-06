// Unit counter (ARCHITECTURE §9). Boundaries mirror internal/content tests:
// if this table and the Go one disagree, the client counter is wrong.
import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import SmsCounter from '@/components/SmsCounter.vue'
import { DEFAULT_VALUE_LEN, estimateTemplate, measure } from '@/lib/smsUnits'

describe('measure', () => {
  const cases: [string, string, 'GSM7' | 'UCS2', number][] = [
    ['empty', '', 'GSM7', 0],
    ['plain ASCII', 'Merhaba', 'GSM7', 7],
    ['160 GSM-7 characters fit', 'a'.repeat(160), 'GSM7', 160],
    ['161 GSM-7 characters', 'a'.repeat(161), 'GSM7', 161],
    ['extension characters cost 2', '{}[]~|^\\€', 'GSM7', 18],
    ['form feed is an extension character', '\f', 'GSM7', 2],
    ['upper-case Ç Ü Ö and ü ö are GSM-7', 'ÇÜÖüö', 'GSM7', 5],
    ['newline is GSM-7', 'a\nb', 'GSM7', 3],
    ['lower-case ç forces UCS-2', 'ç', 'UCS2', 1],
    ['ş forces UCS-2', 'Alışveriş', 'UCS2', 9],
    ['ğ ı İ force UCS-2', 'ğıİ', 'UCS2', 3],
    ['70 UCS-2 characters fit', 'ş'.repeat(70), 'UCS2', 70],
    ['71 UCS-2 characters', 'ş'.repeat(71), 'UCS2', 71],
    ['emoji is two UTF-16 units', '😀', 'UCS2', 2],
    ['emoji with text', 'Hi 😀', 'UCS2', 5],
    ['UCS-2 counts an extension character as 1', 'ş€', 'UCS2', 2],
    ['typographic apostrophe forces UCS-2', 'Ali’nin', 'UCS2', 7],
  ]
  it.each(cases)('%s', (_name, text, encoding, units) => {
    const m = measure(text)
    expect(m.encoding).toBe(encoding)
    expect(m.units).toBe(units)
    expect(m.limit).toBe(encoding === 'GSM7' ? 160 : 70)
  })
})

describe('estimateTemplate', () => {
  it('measures the static text without placeholders and adds a worst case per variable', () => {
    const e = estimateTemplate('Merhaba {{first_name}}, {{ city }} seni bekliyor')
    expect(e.variables).toBe(2)
    expect(e.static.units).toBe('Merhaba ,  seni bekliyor'.length)
    expect(e.worstCase).toBe(e.static.units + 2 * DEFAULT_VALUE_LEN)
  })

  it('does not treat a malformed placeholder as a variable', () => {
    const e = estimateTemplate('{{first-name}} {{}}')
    expect(e.variables).toBe(0)
    // 11 basic characters + 8 braces, which are extension characters (2 each)
    expect(e.static.units).toBe(11 + 8 * 2)
  })

  it('takes the encoding from the static text', () => {
    expect(estimateTemplate('Şimdi {{first_name}}').static.encoding).toBe('UCS2')
  })
})

describe('SmsCounter', () => {
  it('shows the encoding badge and units against the limit', () => {
    const w = mount(SmsCounter, { props: { text: 'Merhaba' } })
    expect(w.get('[data-test="encoding"]').text()).toBe('GSM-7')
    expect(w.get('[data-test="units"]').text()).toBe('7/160')
    expect(w.find('[data-test="over"]').exists()).toBe(false)
    expect(w.find('[data-test="worst-case"]').exists()).toBe(false)
  })

  it('switches to UCS-2 and 70 for a Turkish letter', () => {
    const w = mount(SmsCounter, { props: { text: 'Alışveriş' } })
    expect(w.get('[data-test="encoding"]').text()).toBe('UCS-2')
    expect(w.get('[data-test="units"]').text()).toBe('9/70')
  })

  it('marks a text over the single-SMS limit', async () => {
    const w = mount(SmsCounter, { props: { text: 'ş'.repeat(70) } })
    expect(w.find('[data-test="over"]').exists()).toBe(false)
    await w.setProps({ text: 'ş'.repeat(71) })
    expect(w.get('[data-test="units"]').text()).toBe('71/70')
    expect(w.find('[data-test="over"]').exists()).toBe(true)
  })

  it('shows the worst case when the template has variables', () => {
    const w = mount(SmsCounter, { props: { text: 'Merhaba {{first_name}}' } })
    expect(w.get('[data-test="worst-case"]').text()).toContain(`${'Merhaba '.length + DEFAULT_VALUE_LEN}/160`)
  })
})
