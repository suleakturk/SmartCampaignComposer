import { describe, expect, it } from 'vitest'
import { extractStringFields } from '@/lib/partialJson'

describe('extractStringFields', () => {
  const full = '{"sms_body":"Merhaba {{first_name}}\\nSEPET30","email_subject":"Sepet \\"hatırlatma\\"","email_body":"Ayşe \\u00e7ok"}'

  it('reads every top-level string of a complete object', () => {
    expect(extractStringFields(full)).toEqual({
      sms_body: 'Merhaba {{first_name}}\nSEPET30',
      email_subject: 'Sepet "hatırlatma"',
      email_body: 'Ayşe çok',
    })
  })

  it('shows a string that is still being written, at every cut', () => {
    for (let i = 0; i <= full.length; i++) {
      const got = extractStringFields(full.slice(0, i))
      // Whatever is shown is a prefix of the final value.
      for (const [k, v] of Object.entries(got)) {
        const final = extractStringFields(full)[k]
        expect(final?.startsWith(v), `cut ${i}, ${k}=${JSON.stringify(v)}`).toBe(true)
      }
    }
  })

  it('drops an escape cut in half', () => {
    expect(extractStringFields('{"sms_body":"a\\')).toEqual({ sms_body: 'a' })
    expect(extractStringFields('{"sms_body":"a\\u00')).toEqual({ sms_body: 'a' })
  })

  it('hides half of a surrogate pair', () => {
    expect(extractStringFields('{"sms_body":"hi \\ud83d')).toEqual({ sms_body: 'hi ' })
    expect(extractStringFields('{"sms_body":"hi \\ud83d\\ude00"}')).toEqual({ sms_body: 'hi 😀' })
  })

  it('skips nested and non-string values', () => {
    expect(extractStringFields('{"n":1,"o":{"sms_body":"inner"},"a":["x"],"sms_body":"outer"}')).toEqual({
      sms_body: 'outer',
    })
  })

  it('returns nothing for text that is not an object yet', () => {
    expect(extractStringFields('')).toEqual({})
    expect(extractStringFields('  ')).toEqual({})
    expect(extractStringFields('{"sms_bo')).toEqual({})
  })
})
