import { describe, expect, it } from 'vitest'
import { SSEParser, readSSE, type SSEEvent } from '@/api/sse'
import { sseResponse } from './helpers'

describe('SSEParser', () => {
  it('parses events in the format the server writes', () => {
    const p = new SSEParser()
    expect(p.push('event: stats\ndata: {"a":1}\n\nevent: end\ndata: {}\n\n')).toEqual([
      { event: 'stats', data: '{"a":1}' },
      { event: 'end', data: '{}' },
    ])
  })

  it('keeps a partial line and a partial event for the next chunk', () => {
    const p = new SSEParser()
    expect(p.push('event: del')).toEqual([])
    expect(p.push('ta\ndata: {"x"')).toEqual([])
    expect(p.push(':1}\n')).toEqual([])
    expect(p.push('\n')).toEqual([{ event: 'delta', data: '{"x":1}' }])
  })

  it('splits at every byte boundary the same way', () => {
    const text = 'event: a\ndata: 1\n\nevent: b\ndata: 2\n\n'
    for (let i = 1; i < text.length; i++) {
      const p = new SSEParser()
      const got = [...p.push(text.slice(0, i)), ...p.push(text.slice(i))]
      expect(got, `split at ${i}`).toEqual([
        { event: 'a', data: '1' },
        { event: 'b', data: '2' },
      ])
    }
  })

  it('accepts CRLF and CR line ends, also split between chunks', () => {
    const p = new SSEParser()
    const got = [...p.push('event: a\r'), ...p.push('\ndata: 1\r\n\r'), ...p.push('\nevent: b\rdata: 2\r\r')]
    expect(got).toEqual([
      { event: 'a', data: '1' },
      { event: 'b', data: '2' },
    ])
  })

  it('joins multiple data lines, ignores comments and defaults the name', () => {
    const p = new SSEParser()
    expect(p.push(': ping\ndata: a\ndata: b\n\n')).toEqual([{ event: 'message', data: 'a\nb' }])
  })

  it('drops an event block without data', () => {
    const p = new SSEParser()
    expect(p.push('event: lonely\n\nevent: x\ndata: 1\n\n')).toEqual([{ event: 'x', data: '1' }])
  })

  it('end() flushes an event without the closing blank line', () => {
    const p = new SSEParser()
    expect(p.push('event: done\ndata: {}')).toEqual([])
    expect(p.end()).toEqual([{ event: 'done', data: '{}' }])
  })
})

describe('readSSE', () => {
  it('reads a body chunk by chunk, including a multi-byte character split across chunks', async () => {
    const full = 'event: delta\ndata: {"t":"Ayşe"}\n\n'
    const bytes = new TextEncoder().encode(full)
    const cut = bytes.indexOf(0xc5) + 1 // inside "ş" (0xC5 0x9F)
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(bytes.slice(0, cut))
        c.enqueue(bytes.slice(cut))
        c.close()
      },
    })
    const got: SSEEvent[] = []
    await readSSE(body, (e) => got.push(e))
    expect(got).toEqual([{ event: 'delta', data: '{"t":"Ayşe"}' }])
  })

  it('returns when the stream ends', async () => {
    const res = sseResponse(['event: a\ndata: 1\n\n', 'event: b\ndata: 2\n\n'])
    const got: string[] = []
    await readSSE(res.body!, (e) => got.push(e.event))
    expect(got).toEqual(['a', 'b'])
  })
})
