import type { components } from './schema'

type FailedRange = components['schemas']['ArchiveFailedRange']

export function failedRangePositions(range: FailedRange) {
  return { first: BigInt(range.firstPosition ?? range.first), last: BigInt(range.lastPosition ?? range.last) }
}
