// Access to the location hash. The test type configuration
// (tsconfig.vitest.json) has no DOM library, only Node types, so the few
// browser globals the shell needs are declared here instead of using
// `window` directly.

interface HashWindow {
  location: { hash: string }
  addEventListener(type: 'hashchange', fn: () => void): void
  removeEventListener(type: 'hashchange', fn: () => void): void
}

const win = (globalThis as unknown as { window?: HashWindow }).window

export function currentHash(): string {
  return win?.location.hash ?? ''
}

export function setHash(hash: string) {
  if (win && win.location.hash !== hash) win.location.hash = hash
}

export function onHashChange(fn: () => void): () => void {
  win?.addEventListener('hashchange', fn)
  return () => win?.removeEventListener('hashchange', fn)
}
