const names: Record<string, string> = {
  nzbindex: 'NZBIndex',
  binsearch: 'BinSearch',
  nzbking: 'NZBKing',
  easynews: 'Easynews',
  directsearch: 'Direct search',
}

export function engineName(name: string): string {
  if (Object.hasOwn(names, name)) return names[name]
  // Indexers synced from Prowlarr carry their own names.
  return name.startsWith('prowlarr-') ? `${name.slice('prowlarr-'.length)} (Prowlarr)` : name
}
