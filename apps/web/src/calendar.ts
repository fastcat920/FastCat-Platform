export function dateInput(stamp: number) {
  const d = new Date(stamp * 1000)
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10)
}
export function dateValue(day: string, end = false) {
  if (!day) return 0
  const d = new Date(day + 'T00:00:00')
  if (end) d.setDate(d.getDate() + 1)
  return d.getTime() / 1000
}
