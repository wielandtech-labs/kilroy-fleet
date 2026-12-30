// SPDX-License-Identifier: AGPL-3.0-or-later

// The lists that several screens share. Each is read whole, because the server has no search
// and the screens show names where the records hold IDs.
import { useQuery } from '@tanstack/react-query'
import {
  getTemplateVersion, listPeople, listSites, listTagRepairTasks, listTags, listTemplateDrafts, listTemplateVersions, listUsers, listVehicles, listVehicleTypes, listVehicleZones,
  type NextCursor, type Site,
} from './api/client.gen.ts'
import { call } from './api/errors.ts'
import type { Option } from './components/Form.tsx'
import { t } from './text/index.ts'

export const limit = 200 // the most that the server allows

export async function readAll<T>(load: (cursor?: string) => Promise<{ items: T[]; next_cursor: NextCursor }>): Promise<T[]> {
  const all: T[] = []
  let cursor: string | undefined
  do {
    const page = await load(cursor)
    all.push(...page.items)
    cursor = page.next_cursor ?? undefined
  } while (cursor)
  return all
}

const { compare } = new Intl.Collator('en', { numeric: true }) // T-9 comes before T-10

async function sorted<T>(rows: Promise<T[]>, name: (row: T) => string): Promise<T[]> {
  return (await rows).sort((a, b) => compare(name(a), name(b)))
}

export const sitesKey = ['sites']
export const vehicleTypesKey = ['vehicle-types']
export const vehiclesKey = ['vehicles']
export const usersKey = ['users']
const peopleKey = [...usersKey, 'names']
/** Every list that a change to a tag makes out of date. */
export const tagsKey = ['tags']
/** The lists of template drafts and versions. */
export const templatesKey = ['templates']

export function useSites() {
  return useQuery({
    queryKey: sitesKey,
    queryFn: () => sorted(readAll((cursor) => call(listSites({ limit, cursor }))), (site) => site.name),
  })
}

/** The options of a select. Retired sites come last and say so, because an active one can have the same name. */
export function siteOptions(sites: Site[] = []): Option[] {
  const isRetired = (site: Site) => site.status === 'retired'
  return [...sites.filter((site) => !isRetired(site)), ...sites.filter(isRetired)]
    .map((site) => ({ value: site.id, label: isRetired(site) ? t('sites.name_retired', { name: site.name }) : site.name }))
}

export function useVehicleTypes() {
  return useQuery({
    queryKey: vehicleTypesKey,
    queryFn: () => sorted(readAll((cursor) => call(listVehicleTypes({ limit, cursor }))), (type) => type.name),
  })
}

export function useVehicles() {
  return useQuery({
    queryKey: vehiclesKey,
    queryFn: () => sorted(readAll((cursor) => call(listVehicles({ limit, cursor }))), (vehicle) => vehicle.unit_number),
  })
}

export function useUsers() {
  return useQuery({
    queryKey: usersKey,
    queryFn: () => sorted(readAll((cursor) => call(listUsers({ limit, cursor }))), (user) => user.name),
  })
}

/** The names of all users, for screens that only admins could otherwise show. Mechanics, managers and admins can read them. */
export function usePeople(enabled = true) {
  return useQuery({
    enabled,
    queryKey: peopleKey,
    queryFn: () => sorted(readAll((cursor) => call(listPeople({ limit, cursor }))), (person) => person.name),
  })
}

export function useVehicleZones() {
  return useQuery({ queryKey: [...tagsKey, 'zones'], queryFn: () => readAll((cursor) => call(listVehicleZones({ limit, cursor }))) })
}

/** The tags that drivers could not scan and nobody has dealt with yet, the first reported first. */
export function useTagRepairTasks() {
  return useQuery({
    queryKey: [...tagsKey, 'repairs'],
    queryFn: async () => (await readAll((cursor) => call(listTagRepairTasks({ limit, cursor }))))
      .sort((a, b) => Date.parse(a.first_reported_at) - Date.parse(b.first_reported_at)),
  })
}

/** The tags that are in no zone and can still be used. */
export function useSpareTags() {
  return useQuery({
    queryKey: [...tagsKey, 'spare'],
    queryFn: () => readAll((cursor) => call(listTags({ limit, cursor, status: 'unassigned' }))),
  })
}

/** Every published version of every template, without its zones. */
export function useTemplateVersions() {
  return useQuery({ queryKey: [...templatesKey, 'versions'], queryFn: () => readAll((cursor) => call(listTemplateVersions({ limit, cursor }))) })
}

/** One published version with its zones. */
export function useTemplateVersion(id?: string) {
  return useQuery({
    queryKey: ['template-version', id], queryFn: () => call(getTemplateVersion(id!)), enabled: !!id,
    staleTime: Infinity, // a version never changes
  })
}

/** The drafts of every template, without their zones. Only admins can read them. */
export function useTemplateDrafts(enabled: boolean) {
  return useQuery({ queryKey: [...templatesKey, 'drafts'], queryFn: () => readAll((cursor) => call(listTemplateDrafts({ limit, cursor }))), enabled })
}

/** Whether any of the texts contains what was searched for, ignoring case. */
export function contains(search: string, ...texts: (string | null)[]): boolean {
  const wanted = search.toLowerCase()
  return texts.some((text) => text?.toLowerCase().includes(wanted))
}
