// SPDX-License-Identifier: Apache-2.0
import en from './en.json'

type Leaf<T, Path extends string = ''> = {
  [K in keyof T & string]: T[K] extends string ? `${Path}${K}` : Leaf<T[K], `${Path}${K}.`>
}[keyof T & string]

type Key = Leaf<typeof en>
type CountedKey = Extract<Key, `${string}_other`> extends `${infer Base}_other` ? Base : never

function find(key: string): string {
  let node: unknown = en
  for (const part of key.split('.')) node = (node as Record<string, unknown>)[part]
  return node as string
}

/** Looks up a text, and puts `values` in place of its `{{names}}`. */
export function text(key: Key, values: Record<string, string> = {}): string {
  return find(key).replace(/\{\{(\w+)\}\}/g, (placeholder, name: string) => values[name] ?? placeholder)
}

/** Looks up the `_one` or `_other` form of a text. */
export function countedText(key: CountedKey, count: number, values: Record<string, string> = {}): string {
  return text(`${key}_${count === 1 ? 'one' : 'other'}` as Key, { ...values, count: String(count) })
}
