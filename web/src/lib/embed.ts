// Embedded layout support for the abook.link modal integration.
// The frame-ancestors directive limits embedding to the forum origin;
// messages posted to the embedder carry no sensitive data.

export const embedded = new URL(window.location.href).searchParams.get('embed') === '1'

export function inFrame() {
  return window.parent !== window
}

export function postToEmbedder(kind: 'ready' | 'close' | 'navigate', path?: string) {
  if (inFrame()) window.parent.postMessage({ source: 'nzb-scout', kind, path }, '*')
}
