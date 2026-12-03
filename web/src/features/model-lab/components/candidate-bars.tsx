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
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { FingerprintCandidate } from '../types'

function candidatePrimaryBarClass(verdict?: string): string {
  if (verdict === 'match') return 'bg-emerald-500'
  if (verdict === 'family_match') return 'bg-sky-500'
  if (verdict === 'tier_downgrade') return 'bg-orange-500'
  if (verdict === 'mismatch') return 'bg-destructive'
  return 'bg-primary'
}

export type CandidateBarsProps = {
  candidates: FingerprintCandidate[]
  maxItems?: number
  locale?: string
  verdict?: string
  compact?: boolean
}

export function CandidateBars(props: CandidateBarsProps) {
  const seen = new Set<string>()
  const list: FingerprintCandidate[] = []
  const limit = props.maxItems ?? 6
  for (const cand of props.candidates) {
    if (seen.has(cand.model)) continue
    seen.add(cand.model)
    list.push(cand)
    if (list.length >= limit) break
  }
  if (list.length === 0) return null
  const primaryBarClass = candidatePrimaryBarClass(props.verdict)

  if (props.compact) {
    return (
      <div className='space-y-1.5'>
        {list.map((cand, idx) => {
          const pct =
            cand.probability != null
              ? Math.max(0, Math.min(100, cand.probability * 100))
              : Math.max(0, Math.min(100, cand.score * 100))
          const isTop = idx === 0
          return (
            <div key={cand.model} className='flex items-center gap-2 text-xs'>
              <span
                className={cn(
                  'w-28 shrink-0 truncate sm:w-32',
                  isTop
                    ? 'text-foreground font-medium'
                    : 'text-muted-foreground'
                )}
                title={cand.display_name || cand.model}
              >
                {cand.display_name || cand.model}
              </span>
              <div className='bg-muted h-1.5 flex-1 overflow-hidden rounded-full'>
                <div
                  className={cn(
                    'h-full rounded-full transition-all',
                    isTop ? primaryBarClass : 'bg-muted-foreground/25'
                  )}
                  style={{ width: `${Math.max(2, pct)}%` }}
                />
              </div>
              <span
                className={cn(
                  'w-10 shrink-0 text-right tabular-nums',
                  isTop
                    ? 'text-foreground font-medium'
                    : 'text-muted-foreground'
                )}
              >
                {formatNumber(Math.round(pct * 10) / 10, props.locale)}%
              </span>
            </div>
          )
        })}
      </div>
    )
  }

  return (
    <div className='space-y-2'>
      {list.map((cand, idx) => {
        const pct =
          cand.probability != null
            ? Math.max(0, Math.min(100, cand.probability * 100))
            : Math.max(0, Math.min(100, cand.score * 100))
        const isTop = idx === 0
        return (
          <div key={cand.model} className='space-y-1'>
            <div className='flex items-center justify-between gap-2 text-xs'>
              <span
                className={cn(
                  'truncate',
                  isTop
                    ? 'text-foreground font-medium'
                    : 'text-muted-foreground font-normal'
                )}
              >
                {cand.display_name || cand.model}
                {cand.family_name ? (
                  <span className='text-muted-foreground ml-1 font-normal'>
                    ({cand.family_name})
                  </span>
                ) : null}
              </span>
              <span
                className={cn(
                  'shrink-0 tabular-nums',
                  isTop
                    ? 'text-foreground font-medium'
                    : 'text-muted-foreground'
                )}
              >
                {formatNumber(Math.round(pct * 10) / 10, props.locale)}%
              </span>
            </div>
            <div className='bg-muted h-1.5 w-full overflow-hidden rounded-full'>
              <div
                className={cn(
                  'h-full rounded-full transition-all',
                  isTop ? primaryBarClass : 'bg-muted-foreground/25'
                )}
                style={{ width: `${Math.max(2, pct)}%` }}
              />
            </div>
          </div>
        )
      })}
    </div>
  )
}
