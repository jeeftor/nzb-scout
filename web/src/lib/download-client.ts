export function downloadClientName(client: unknown): 'SABnzbd' | 'NZBGet' {
  return client === 'nzbget' ? 'NZBGet' : 'SABnzbd'
}
