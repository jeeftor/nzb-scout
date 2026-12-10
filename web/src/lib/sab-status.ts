import { request } from './api'
import type { components } from './schema'

type Send = components['schemas']['SendRecord']
type SABStatus = components['schemas']['SABStatus']
type Status = components['schemas']['SABJobState']

const statuses: Record<Status, string> = {
  queued: 'Queued', downloading: 'Downloading', paused: 'Paused', completed: 'Completed', failed: 'Failed', unknown: 'Unknown',
}

const oldSendAge = 24 * 60 * 60 * 1000
const statusInterval = 3000
const statusTimeout = 10000
const concurrentLimit = 4

export function sabStatusLabel(status: Status, percent?: number) {
  if (status === 'downloading' && typeof percent === 'number' && Number.isFinite(percent)) {
    return `${statuses[status]} ${Math.min(100, Math.max(0, Math.round(percent)))}%`
  }
  return statuses[status] ?? 'Unknown'
}

export function createSABStatusPoller(onStatus: (id: string, status: SABStatus) => void) {
  const due = new Map<string, number>()
  let pending: AbortController | undefined

  async function poll(sends: Iterable<Send>, current: Readonly<Record<string, SABStatus>>) {
    if (pending) return
    const now = Date.now()
    const byID = new Map(Array.from(sends, (send) => [send.nzoId, send]))
    const eligible = Array.from(byID.values())
      .filter(({ nzoId, status }) => {
        const state = current[nzoId]?.status ?? status
        return state !== 'completed' && state !== 'failed' && (due.get(nzoId) ?? 0) <= now
      })
      .sort((first, second) => (due.get(first.nzoId) ?? 0) - (due.get(second.nzoId) ?? 0))
      .slice(0, concurrentLimit)
    if (!eligible.length) return

    const controller = new AbortController()
    pending = controller
    const { signal } = controller
    const timeout = setTimeout(() => controller.abort(), statusTimeout)
    try {
      await Promise.all(eligible.map(async (send) => {
        const { nzoId } = send
        const longDelay = now - Date.parse(send.sentAt) >= oldSendAge ? 5 * 60 * 1000 : 15000
        // Requests that error or time out retain their previous state and are retried later.
        due.set(nzoId, now + longDelay)
        try {
          const status = await request<SABStatus>(`/api/v1/sab/status/${encodeURIComponent(nzoId)}`, { signal })
          if (signal.aborted) return
          due.set(nzoId, Date.now() + (status.status === 'unknown' ? longDelay : statusInterval))
          onStatus(nzoId, status)
        } catch {
          // The current status stays visible until a later successful poll.
        }
      }))
    } finally {
      clearTimeout(timeout)
      if (pending === controller) pending = undefined
    }
  }

  function reset() {
    pending?.abort()
    pending = undefined
    due.clear()
  }

  return { poll, reset }
}
