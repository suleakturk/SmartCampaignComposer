// A Server-Sent Events parser for fetch + ReadableStream (DECISIONS D-14).
// EventSource cannot POST, and content generation is a POST, so both streams
// (content generation and the campaign dashboard) go through this parser.

export interface SSEEvent {
  event: string
  data: string
}

// SSEParser turns decoded text, in chunks of any size, into events. A chunk
// may end in the middle of a line or an event; the rest waits for the next
// chunk. Lines end in \n, \r\n or \r; comment lines (":") are ignored.
export class SSEParser {
  private buffer = ''
  private event = ''
  private data: string[] = []
  private pendingCR = false

  push(chunk: string): SSEEvent[] {
    let text = chunk
    // A \r at the end of the previous chunk may be the first half of \r\n.
    if (this.pendingCR && text.startsWith('\n')) text = text.slice(1)
    this.pendingCR = text.endsWith('\r')
    this.buffer += text
    const out: SSEEvent[] = []
    const lines = this.buffer.split(/\r\n|\r|\n/)
    this.buffer = lines.pop() ?? ''
    for (const line of lines) {
      const ev = this.line(line)
      if (ev) out.push(ev)
    }
    return out
  }

  // end flushes an event that was not followed by a blank line.
  end(): SSEEvent[] {
    const out: SSEEvent[] = []
    if (this.buffer !== '') {
      this.line(this.buffer)
      this.buffer = ''
    }
    const ev = this.line('')
    if (ev) out.push(ev)
    return out
  }

  private line(line: string): SSEEvent | null {
    if (line === '') {
      if (this.data.length === 0) {
        this.event = ''
        return null
      }
      const ev = { event: this.event || 'message', data: this.data.join('\n') }
      this.event = ''
      this.data = []
      return ev
    }
    if (line.startsWith(':')) return null
    const i = line.indexOf(':')
    const field = i < 0 ? line : line.slice(0, i)
    let value = i < 0 ? '' : line.slice(i + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    if (field === 'event') this.event = value
    else if (field === 'data') this.data.push(value)
    return null
  }
}

// readSSE reads a response body to its end and calls onEvent for every event.
// It returns when the stream ends; an aborted signal rejects with AbortError.
export async function readSSE(
  body: ReadableStream<Uint8Array>,
  onEvent: (ev: SSEEvent) => void,
): Promise<void> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  const parser = new SSEParser()
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      for (const ev of parser.push(decoder.decode(value, { stream: true }))) onEvent(ev)
    }
    for (const ev of parser.push(decoder.decode())) onEvent(ev)
    for (const ev of parser.end()) onEvent(ev)
  } finally {
    reader.releaseLock()
  }
}
