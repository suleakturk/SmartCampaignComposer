// Reads string fields out of an unfinished JSON object, for showing the
// content tool input while the model is still writing it. The stream carries
// raw JSON fragments (SSE `delta` events); only the final `done` event is the
// validated result, so this is display only.

export type PartialFields = Record<string, string>

// extractStringFields scans the top-level object of a possibly truncated JSON
// text and returns every top-level member whose value is a string, including
// a string that is still open at the end. Escapes are decoded; an escape cut
// off at the end is dropped. Nested values are skipped.
export function extractStringFields(text: string): PartialFields {
  const out: PartialFields = {}
  let i = 0
  const n = text.length
  const ws = () => {
    while (i < n && /\s/.test(text.charAt(i))) i++
  }

  // readString reads a JSON string starting at the opening quote. complete is
  // false if the text ended first.
  const readString = (): { value: string; complete: boolean } => {
    i++ // opening quote
    let value = ''
    while (i < n) {
      const ch = text.charAt(i)
      if (ch === '"') {
        i++
        return { value, complete: true }
      }
      if (ch !== '\\') {
        value += ch
        i++
        continue
      }
      if (i + 1 >= n) {
        i = n
        break
      }
      const esc = text.charAt(i + 1)
      if (esc === 'u') {
        const hex = text.slice(i + 2, i + 6)
        if (hex.length < 4 || !/^[0-9a-fA-F]{4}$/.test(hex)) {
          i = n
          break
        }
        value += String.fromCharCode(parseInt(hex, 16))
        i += 6
        continue
      }
      const map: Record<string, string> = { '"': '"', '\\': '\\', '/': '/', b: '\b', f: '\f', n: '\n', r: '\r', t: '\t' }
      value += map[esc] ?? esc
      i += 2
    }
    // An unpaired high surrogate at the cut is half an emoji; hide it.
    if (/[\uD800-\uDBFF]$/.test(value)) value = value.slice(0, -1)
    return { value, complete: false }
  }

  // skipValue skips a non-string value (number, literal, array, object).
  const skipValue = () => {
    let depth = 0
    while (i < n) {
      const ch = text.charAt(i)
      if (ch === '"') {
        readString()
        continue
      }
      if (ch === '{' || ch === '[') depth++
      else if (ch === '}' || ch === ']') {
        if (depth === 0) return
        depth--
      } else if (ch === ',' && depth === 0) return
      i++
    }
  }

  ws()
  if (text.charAt(i) !== '{') return out
  i++
  while (i < n) {
    ws()
    if (text.charAt(i) !== '"') return out
    const key = readString()
    if (!key.complete) return out
    ws()
    if (text.charAt(i) !== ':') return out
    i++
    ws()
    if (i >= n) return out
    if (text.charAt(i) === '"') {
      const val = readString()
      out[key.value] = val.value
      if (!val.complete) return out
    } else {
      skipValue()
    }
    ws()
    if (text.charAt(i) === ',') i++
    else return out
  }
  return out
}
