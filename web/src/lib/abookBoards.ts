import type { components } from './schema'

export type ForumBoard = components['schemas']['AbookForumAccountTest']['boards'][number]

const storageKey = 'nzb-scout.abook-boards'

export function readAbookBoards(): ForumBoard[] {
  try {
    const boards: unknown = JSON.parse(sessionStorage.getItem(storageKey) ?? '[]')
    if (!Array.isArray(boards)) return []
    return boards.flatMap((board) => typeof board?.name === 'string' && typeof board?.slug === 'string'
      ? [{ name: board.name, slug: board.slug }]
      : [])
  } catch {
    return []
  }
}

export function saveAbookBoards(boards: ForumBoard[]): boolean {
  try {
    if (boards.length) {
      sessionStorage.setItem(storageKey, JSON.stringify(boards.map(({ name, slug }) => ({ name, slug }))))
    } else {
      sessionStorage.removeItem(storageKey)
    }
    return true
  } catch {
    return false
  }
}
