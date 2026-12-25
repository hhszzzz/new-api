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
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

import { modelLabCaseTitle, modelLabResultStatusLabel } from '../../lib/display'
import {
  formatCompactLatency,
  formatShortDateTime,
  type DegradationProbeTrack,
  type DegradationSlotStatus,
} from '../../lib/timeline'
import type { ModelLabSelfTestCase } from '../../types'

function slotBarClass(status: DegradationSlotStatus): string {
  if (status === 'passed') {
    return 'bg-success hover:bg-success/80'
  }
  if (status === 'failed') {
    return 'bg-destructive hover:bg-destructive/80'
  }
  if (status === 'inconclusive') {
    return 'bg-warning hover:bg-warning/80'
  }
  return 'bg-muted/70'
}

export function DegradationTrackStrip(props: {
  track: DegradationProbeTrack
  rowLabel: string
  caseMap: Map<string, ModelLabSelfTestCase>
  locale?: string
  selectedRunId: string | null
  onSelectRun: (runId: string) => void
}) {
  const { t } = useTranslation()
  const singleCase = props.track.singleCaseKey
    ? props.caseMap.get(props.track.singleCaseKey)
    : undefined

  let title: string
  let subtitle: string
  if (props.track.kind === 'svg') {
    title = t('SVG Artwork')
    subtitle = 'ARTWORK'
  } else if (singleCase) {
    title = modelLabCaseTitle(singleCase.title, t)
    subtitle = singleCase.expected_answer
      ? `${singleCase.category.toUpperCase()} · =${singleCase.expected_answer}`
      : singleCase.category.toUpperCase()
  } else {
    title = t('Logic Reasoning')
    subtitle = t('{{count}} probes', { count: props.track.probeKeys.length })
  }

  return (
    <div className='flex flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-3'>
      <div className='flex items-baseline justify-between gap-2 sm:block sm:w-28 sm:shrink-0'>
        <div className='min-w-0'>
          <div className='truncate text-xs font-medium' title={title}>
            {title}
          </div>
          <div className='text-muted-foreground truncate font-mono text-[10px] tracking-tight'>
            {subtitle}
          </div>
        </div>
        <div className='shrink-0 font-mono text-xs tabular-nums sm:hidden'>
          <span className='text-foreground font-semibold'>
            {props.track.passedWindows}
          </span>
          <span className='text-muted-foreground'>
            /{props.track.totalWindows}
          </span>
        </div>
      </div>

      <div className='grid min-w-0 flex-1 grid-cols-[repeat(48,minmax(0,1fr))] gap-[1.5px] sm:gap-[2px]'>
        {props.track.slots.map((slot) => {
          if (slot.status === 'empty' || !slot.runId) {
            return (
              <span
                key={slot.index}
                className='bg-muted/60 h-6 rounded-[2px]'
                aria-hidden='true'
              />
            )
          }
          const runId = slot.runId
          const isSelected = props.selectedRunId === runId
          const timeText = formatShortDateTime(slot.startedAt, props.locale)
          const statusText = modelLabResultStatusLabel(slot.status, t)
          const latencyText = formatCompactLatency(slot.latencyMs, props.locale)
          const tooltip = `${timeText} · ${statusText} (${latencyText})`
          return (
            <button
              key={slot.index}
              type='button'
              title={tooltip}
              aria-label={`${props.rowLabel} ${title} ${timeText} ${statusText}`}
              aria-pressed={isSelected}
              onClick={() => props.onSelectRun(runId)}
              className={cn(
                'focus-visible:ring-ring h-6 cursor-pointer rounded-[2px] transition-all focus-visible:ring-2 focus-visible:outline-none',
                slotBarClass(slot.status),
                isSelected &&
                  'ring-primary ring-offset-card scale-y-110 ring-2 ring-offset-1'
              )}
            />
          )
        })}
      </div>

      <div className='hidden w-11 shrink-0 text-right font-mono text-xs tabular-nums sm:block'>
        <span className='text-foreground font-semibold'>
          {props.track.passedWindows}
        </span>
        <span className='text-muted-foreground'>
          /{props.track.totalWindows}
        </span>
      </div>
    </div>
  )
}
