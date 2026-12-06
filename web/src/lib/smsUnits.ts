// Indicative SMS unit counter for the editor (ARCHITECTURE §9).
//
// This is a copy of internal/content/sms.go Measure, so the user sees a count
// while typing. It is NOT authoritative: the server measures every rendered
// message at preview and again inside the approval transaction, and only
// those numbers decide. The tests pin the same boundaries as the Go tests
// (160/161, 70/71, extension characters, emoji, Turkish letters).

export type Encoding = 'GSM7' | 'UCS2'

export const GSM7_LIMIT = 160
export const UCS2_LIMIT = 70

// GSM 03.38 default alphabet, one unit each. Lower-case ç and the Turkish
// ş, ğ, ı, İ are not in it; ü, ö, Ç, Ü, Ö are.
const GSM_BASIC =
  '@£$¥èéùìòÇ\nØø\rÅå' +
  'Δ_ΦΓΛΩΠΨΣΘΞ' +
  'ÆæßÉ' +
  ' !"#¤%&\'()*+,-./0123456789:;<=>?' +
  '¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§' +
  '¿abcdefghijklmnopqrstuvwxyzäöñüà'

// Extension table: escape + character, two units each.
const GSM_EXTENSION = '\f^{}\\[~]|€'

const basicSet = new Set(Array.from(GSM_BASIC))
const extSet = new Set(Array.from(GSM_EXTENSION))

export interface Measurement {
  encoding: Encoding
  units: number
  limit: number
}

export function limitFor(encoding: Encoding): number {
  return encoding === 'UCS2' ? UCS2_LIMIT : GSM7_LIMIT
}

// measure picks the encoding and counts units: GSM-7 if every character is in
// the basic or extension table, otherwise UCS-2 counted in UTF-16 code units
// (an emoji outside the BMP costs 2).
export function measure(text: string): Measurement {
  let units = 0
  for (const ch of text) {
    if (basicSet.has(ch)) units += 1
    else if (extSet.has(ch)) units += 2
    else return { encoding: 'UCS2', units: text.length, limit: UCS2_LIMIT }
  }
  return { encoding: 'GSM7', units, limit: GSM7_LIMIT }
}

// The server's default assumption for the length of a variable value when it
// does not know the audience (content.DefaultMaxValueLen).
export const DEFAULT_VALUE_LEN = 30

// Same syntax as content.Parse: {{name}}, spaces (only) allowed inside.
const PLACEHOLDER = /\{\{ *([a-z_]+) *\}\}/g

export interface TemplateEstimate {
  // The static text alone (placeholders removed).
  static: Measurement
  variables: number
  // Static units plus valueLen units per variable, in the static text's
  // encoding. A value with Turkish letters would switch a GSM-7 text to
  // UCS-2; the server warns about that, this estimate does not try.
  worstCase: number
  valueLen: number
}

// estimateTemplate is a rough, client-side estimate for a {{variable}}
// template. The server's template check and the exact per-recipient check
// are the ones that count.
export function estimateTemplate(template: string, valueLen = DEFAULT_VALUE_LEN): TemplateEstimate {
  const variables = Array.from(template.matchAll(PLACEHOLDER)).length
  const stat = measure(template.replace(PLACEHOLDER, ''))
  return { static: stat, variables, worstCase: stat.units + variables * valueLen, valueLen }
}
