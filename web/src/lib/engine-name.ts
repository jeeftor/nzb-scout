const names: Record<string, string> = {
  nzbindex: 'NZBIndex',
  binsearch: 'BinSearch',
  nzbking: 'NZBKing',
  easynews: 'Easynews',
  directsearch: 'Direct search',
}

export function engineName(name: string): string {
  return Object.hasOwn(names, name) ? names[name] : name
}
