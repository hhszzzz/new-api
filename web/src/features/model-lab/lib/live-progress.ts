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
import type { BoardResultDTO, FingerprintSampleRecord } from '../types'

export type LiveCaseProgress = {
  caseKey: string
  status: 'pending' | 'running' | 'done' | 'error' | 'canceled'
  result?: BoardResultDTO
  error?: string
}

/** Resolve live rows that never received a result when their stream ends. */
export function settleLiveCaseProgress(
  progress: Record<string, LiveCaseProgress>,
  status: 'error' | 'canceled'
): Record<string, LiveCaseProgress> {
  return Object.fromEntries(
    Object.entries(progress).map(([key, item]) => [
      key,
      item.status === 'pending' || item.status === 'running'
        ? { ...item, status }
        : item,
    ])
  )
}

/** Resolve queued fingerprint samples that never received a terminal event. */
export function settleFingerprintSamples(
  samples: Record<number, FingerprintSampleRecord>,
  state: 'failed' | 'canceled'
): Record<number, FingerprintSampleRecord> {
  return Object.fromEntries(
    Object.entries(samples).map(([index, sample]) => [
      index,
      sample.state === 'queued' || sample.state === 'waiting'
        ? { ...sample, state }
        : sample,
    ])
  )
}
