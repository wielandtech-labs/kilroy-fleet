// SPDX-License-Identifier: AGPL-3.0-or-later

// Puts the values of an audit entry into words. The server stores them for each action in its own
// form, so this file knows every field that the server writes. One that it does not know is only
// named, without its value.
import type { AuditEntry, Person, Site, Vehicle, VehicleType, VehicleZones } from '../../api/client.gen.ts'
import { shortDay, dateTime } from '../../text/dates.ts'
import { t } from '../../text/index.ts'

/** What the IDs in the entries stand for. */
export interface Lookups {
  people: Person[]
  vehicles: Vehicle[]
  sites: Site[]
  types: VehicleType[]
  zones: VehicleZones[]
}

export interface Detail {
  label: string
  text: string
}

type Values = Record<string, unknown>

const isValues = (value: unknown): value is Values => typeof value === 'object' && value !== null && !Array.isArray(value)
const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b)
const isEmpty = (value: unknown) => value === undefined || value === null || value === '' || (Array.isArray(value) && value.length === 0)

/** IDs and hashes that say nothing to a reader, and the vehicle, which is beside the record. */
const hidden = new Set([
  'revision', 'record_sha256', 'hold_id', 'draft_id', 'from_version_id', 'amendment_id', 'report_id', 'certification_id',
])
/** What an entry is about, which it says even if it did not change. */
const fixed = new Set(['day', 'inspection_type'])
/** Values that do not replace the ones before them. */
const separate = new Set(['reason', 'restored_backup_at'])
/** An empty value means something in these. */
const meansSomething = new Set(['keep_months'])

/** The name of something that is not in the lists, such as a zone that no template has any more. */
const named = (found: string | undefined) => found ?? t('audit.unknown_name')

const list = (value: unknown, text: (item: string) => string) => (value as string[]).map(text).join(', ')
const yesOrNo = (value: unknown) => t(value ? 'users.yes' : 'users.no')
// A value is one of an enum in the API, which the texts cover.
const word = (group: string, value: unknown) => t(`${group}.${String(value)}` as 'role.admin')

const countKinds = ['inspections', 'defects', 'report_reviews', 'expected_inspections', 'photos'] as const
const countsText = (counts: Values) => countKinds
  .map((kind) => t(`audit.count.${kind}`, { number: Number(counts[kind]).toLocaleString('en') })).join(', ')

interface Scheduled { inspection_type: string; deadline: string; grace_minutes: number }
interface Held { unit_number: string; driver_id: string; signed_at: string }
interface Alerts { site_id: string; alerts: string[] }

function statusText(value: unknown, entry: AuditEntry): string {
  switch (entry.record_kind) {
    case 'defect':
      return word('status.defect', value)
    case 'expected_inspection':
      return word('status.expected', value)
    case 'tag':
      return word('status.tag', value)
    default:
      return word('vehicles', value) // active or retired
  }
}

/** Every field that the server writes, apart from the hidden ones. */
const formats: Record<string, (value: unknown, lookups: Lookups, entry: AuditEntry) => string> = {
  day: (value) => shortDay(String(value)),
  inspection_type: (value) => word('inspection_type', value),
  name: String,
  email: String,
  driver_code: String,
  issuer: String,
  client_id: String,
  host: String,
  unit_number: String,
  vin: String,
  serial_number: String,
  plate: String,
  time_zone: String,
  public_id: String,
  number: String,
  starter: String,
  starter_version: String,
  pin_offline_days: String,
  active: (value) => t(value ? 'users.active' : 'users.deactivated'),
  roles: (value) => list(value, (role) => word('role', role)),
  work_account_roles: (value) => list(value, (role) => word('role', role)),
  permissions: (value) => yesOrNo((value as string[]).includes('certify_repairs')),
  new_client_secret: () => t('audit.replaced'), // the secret itself is not in the log
  includes_tag_keys: yesOrNo,
  severity: (value) => word('severity', value),
  status: (value, _, entry) => statusText(value, entry),
  kind: (value, _, entry) => word(entry.record_kind === 'device' ? 'devices' : 'audit.certification', value),
  rule_set: (value) => word('rule_set', value),
  can_tow: yesOrNo,
  can_be_towed: yesOrNo,
  meter_unit: (value) => word('meter_unit', value),
  inspection_types: (value) => list(value, (type) => word('inspection_type', type)),
  confirmed_uncovered_items: (value) => list(value, (item) => word('fmcsa_item', item)),
  event_types: (value) => list(value, (type) => word('event_type', type)),
  format: (value) => word('exports.formats', value),
  weekdays: (value) => list(value, (day) => word('audit.weekday', day)),
  inspections: (value) => (value as Scheduled[]).map(({ inspection_type: type, deadline, grace_minutes: grace }) =>
    t('audit.scheduled', { inspection: word('inspection_type', type), deadline, count: grace })).join('; '),
  from_day: (value) => shortDay(String(value)),
  to_day: (value) => shortDay(String(value)),
  backup_created_at: (value) => dateTime(String(value)),
  restored_backup_at: (value) => dateTime(String(value)),
  keep_months: (value) => (value === null ? t('audit.no_limit') : t('audit.months', { count: Number(value) })),
  confirmed: (value) => countsText(value as Values),
  sites: (value, { sites }) => (value as Alerts[]).map(({ site_id: id, alerts }) =>
    t('audit.alerts_at', { site: named(nameIn(sites, id)), alerts: list(alerts, (kind) => word('alert_kind', kind)) })).join('; '),
  user_id: (value, { people }) => named(nameIn(people, value)),
  assignee_id: (value, { people }) => named(nameIn(people, value)),
  emergency_admin_id: (value, { people }) => named(nameIn(people, value)),
  site_id: (value, { sites }) => named(nameIn(sites, value)),
  type_id: (value, { types }) => named(nameIn(types, value)),
  vehicle_type_id: (value, { types }) => named(nameIn(types, value)),
  vehicle_id: (value, { vehicles }) => named(vehicles.find(({ id }) => id === value)?.unit_number),
  zone_id: (value, { zones }) => named(zones.flatMap((vehicle) => vehicle.zones).find((zone) => zone.zone_id === value)?.name),
  new_tag_id: () => t('users.yes'),
  replaced_by_tag_id: () => t('users.yes'),
  held_reports: (value, { people }) => (value as Held[]).map(({ unit_number: unit, driver_id: driver, signed_at: time }) =>
    t('audit.held_report', { unit, driver: named(nameIn(people, driver)), time: dateTime(time) })).join('; '),
  reason: String,
}

function nameIn(rows: { id: string; name: string }[], id: unknown): string | undefined {
  return rows.find((row) => row.id === id)?.name
}

/** What an entry says beyond its action and record: the new values, and the old ones if they changed. */
export function details(entry: AuditEntry, lookups: Lookups): Detail[] {
  if (Array.isArray(entry.after)) return verdicts(entry)
  const before = isValues(entry.before) ? entry.before : undefined
  const after = isValues(entry.after) ? entry.after : undefined
  if (entry.action === 'vehicle.records_removed' && after) {
    return [
      { label: t('audit.field.keep_months'), text: formats.keep_months(after.keep_months, lookups, entry) },
      { label: t('audit.field.removed'), text: countsText(after) },
    ]
  }
  const found: Detail[] = []
  // Postgres does not keep the order of the fields, so they come in the order above.
  const order = Object.keys(formats)
  const place = (field: string) => (field in formats ? order.indexOf(field) : order.length)
  const fields = [...new Set([...Object.keys(before ?? {}), ...Object.keys(after ?? {})])].sort((a, b) => place(a) - place(b))
  for (const field of fields) {
    if (hidden.has(field)) continue
    const format = formats[field]
    if (!format) {
      found.push({ label: t('audit.unknown_field'), text: field })
      continue
    }
    const text = change(field, before, after, (value) => format(value, lookups, entry), entry)
    if (text !== undefined) found.push({ label: t(`audit.field.${field}` as 'audit.field.name'), text })
  }
  return found
}

function change(field: string, before: Values | undefined, after: Values | undefined, format: (value: unknown) => string, entry: AuditEntry): string | undefined {
  const [old, now] = [before?.[field], after?.[field]]
  const isSet = (value: unknown) => !isEmpty(value) || (value === null && meansSomething.has(field))
  const show = (value: unknown) => {
    if (field === 'permissions') return format(value ?? []) // yes or no
    return isSet(value) ? format(value) : t('audit.nothing')
  }
  if (field === 'vehicle_id' && (old === undefined || now === undefined || same(old, now)) && entry.vehicle_id) return undefined // beside the record
  // A value that is new in the entry is no change from nothing, and a deleted record has only old ones.
  const isPlain = !before || !after || separate.has(field) || !(field in before)
  if (isPlain || fixed.has(field)) {
    const value = now ?? old
    return isSet(value) ? format(value) : undefined
  }
  return same(old, now) ? undefined : t('audit.change', { before: show(old), after: show(now) })
}

interface Judged { scan_id: string; verdict: string }

/** `kilroy verdicts recompute` logs a list with one row for each scan whose verdict changed. */
function verdicts({ before, after }: AuditEntry): Detail[] {
  const old = Array.isArray(before) ? before as Judged[] : []
  return (after as Judged[]).map(({ scan_id: id, verdict }) => {
    const earlier = old.find((scan) => scan.scan_id === id)?.verdict
    return {
      label: t('audit.field.verdict'),
      text: t('audit.change', { before: earlier ? word('status.scan', earlier) : t('audit.nothing'), after: word('status.scan', verdict) }),
    }
  })
}

/** The name of what an entry is about, if it has one: a vehicle, a person, a site or what the record was called. */
export function subject(entry: AuditEntry, lookups: Lookups): string | undefined {
  const { vehicles, people, sites, types } = lookups
  if (entry.record_kind === 'user') return nameIn(people, entry.record_id)
  if (entry.vehicle_id) return vehicles.find(({ id }) => id === entry.vehicle_id)?.unit_number
  if (entry.record_kind === 'site') return nameIn(sites, entry.record_id)
  if (entry.record_kind === 'vehicle_type') return nameIn(types, entry.record_id)
  const values = { ...(isValues(entry.before) && entry.before), ...(isValues(entry.after) && entry.after) }
  if (entry.record_kind === 'org') return undefined // the only one
  if (values.site_id) return nameIn(sites, values.site_id)
  if (values.vehicle_type_id) return nameIn(types, values.vehicle_type_id)
  const name = values.name ?? values.host
  return typeof name === 'string' && name ? name : undefined
}

/** The screen of a record, if it has one of its own. */
export function recordPath({ record_kind: kind, record_id: id, vehicle_id: vehicle }: AuditEntry): string | undefined {
  switch (kind) {
    case 'user':
      return `/users/${id}`
    case 'vehicle':
      return `/vehicles/${id}`
    case 'template_version':
      return `/templates/versions/${id}`
    // The retention job can have removed these. Then the entry often has no vehicle.
    case 'defect':
      return vehicle && `/defects/${id}`
    case 'inspection':
      return vehicle && `/inspections/${id}`
    default:
      return undefined
  }
}
