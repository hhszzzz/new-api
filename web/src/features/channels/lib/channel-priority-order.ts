/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { Channel } from '../types'
import { isChannelAggregateRow } from './channel-utils'

export type PriorityPosition = 'before' | 'after' | 'same'
export type PriorityDrop = {
  id: number
  target_id: number
  position: PriorityPosition
  aggregate_id?: number
  target_aggregate_id?: number
}
export type PriorityChange = {
  id: number
  previous: number | null
  priority: number | null
}
export type PriorityOrder = {
  revision: string
  items: { id: number; priority: number | null }[]
  changes: PriorityChange[]
}
export type PriorityMove = Partial<PriorityDrop> & {
  revision: string
  preview?: boolean
  restore?: PriorityChange[]
}

export function createPriorityDrop(
  channels: Channel[],
  id: number,
  targetId: number,
  position: PriorityPosition
): PriorityDrop {
  const drop: PriorityDrop = { id, target_id: targetId, position }
  const moving = channels.find((channel) => channel.id === id)
  const target = channels.find((channel) => channel.id === targetId)
  if (
    moving &&
    isChannelAggregateRow(moving) &&
    typeof moving.aggregate_id === 'number'
  ) {
    drop.aggregate_id = moving.aggregate_id
  }
  if (
    target &&
    isChannelAggregateRow(target) &&
    typeof target.aggregate_id === 'number'
  ) {
    drop.target_aggregate_id = target.aggregate_id
  }
  return drop
}

/** Positions are canonical (descending priority), independent of the view. */
export function previewPriorityDrop(
  channels: Channel[],
  drop: PriorityDrop,
  desc: boolean
): Channel[] {
  const moving = channels.find((channel) => channel.id === drop.id)
  const target = channels.find((channel) => channel.id === drop.target_id)
  if (!moving || !target) return channels
  const remaining = channels.filter((channel) => channel.id !== moving.id)
  const tier = target.priority ?? 0
  const indices = remaining.flatMap((channel, index) =>
    (channel.priority ?? 0) === tier ? [index] : []
  )
  let index = indices[0]
  if (drop.position === 'same') {
    index =
      indices.find((i) => remaining[i].id < moving.id) ??
      (indices.at(-1) ?? 0) + 1
  } else if ((drop.position === 'after') === desc) {
    index = (indices.at(-1) ?? 0) + 1
  }
  remaining.splice(index, 0, moving)
  return remaining
}

export function applyPriorityPreview(
  channels: Channel[],
  order: PriorityOrder,
  desc: boolean
): Channel[] {
  const priorities = new Map(
    order.items.map((item) => [item.id, item.priority])
  )
  return channels
    .map((channel) => {
      if (isChannelAggregateRow(channel)) {
        const childPriorities = (channel.children ?? []).map(
          (child) => priorities.get(child.id) ?? child.priority ?? 0
        )
        const firstPriority = childPriorities[0] ?? 0
        return {
          ...channel,
          priority: childPriorities.every(
            (priority) => priority === firstPriority
          )
            ? firstPriority
            : null,
        }
      }
      return { ...channel, priority: priorities.get(channel.id) ?? 0 }
    })
    .sort(
      (a, b) =>
        ((a.priority ?? 0) - (b.priority ?? 0)) * (desc ? -1 : 1) || b.id - a.id
    )
}
