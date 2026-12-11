export const postDateFormat = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeZone: 'UTC' })
export const postTimestampFormat = new Intl.DateTimeFormat(undefined, {
  dateStyle: 'medium', timeStyle: 'long', timeZone: 'UTC',
})

export function parsePostDate(value: string) {
  const timestamp = Date.parse(value)
  return Number.isFinite(timestamp) && timestamp > 0 ? timestamp : undefined
}
