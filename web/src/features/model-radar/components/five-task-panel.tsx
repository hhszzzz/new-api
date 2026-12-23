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
import { Tick02Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useMemo, useState, type CSSProperties } from 'react'
import { useTranslation } from 'react-i18next'

import { Switch } from '@/components/ui/switch'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'

import { useRadarFormatters } from '../hooks/use-radar-formatters'
import {
  getIqTone,
  IQ_TEXT_CLASSES,
  MODEL_COLORS,
  resolveRadarModel,
  resolveRadarRowAutoEffort,
  type ModelRadarIconRegistry,
  type RadarAutoEffortRowState,
} from '../lib/model-radar'
import type {
  ModelRadarFiveTask,
  ModelRadarFiveTaskCell,
  ModelRadarSettings,
} from '../types'
import { FiveTaskCellDetails } from './five-task-cell-details'
import { ModelBadge } from './model-badge'

const EFFORT_ORDER = [
  'persistent',
  'ultra',
  'max',
  'xhigh',
  'high',
  'medium',
  'low',
] as const

function formatRadarModelName(model: string): string {
  return model
    .replace(/^gpt-/i, 'GPT-')
    .replaceAll(/-([a-z0-9])/g, (_, char: string) => ` ${char.toUpperCase()}`)
}

function createFiveTaskRows(board: ModelRadarFiveTask) {
  const cellsByModel = new Map<string, ModelRadarFiveTaskCell[]>()
  for (const cell of board.cells) {
    const current = cellsByModel.get(cell.model)
    if (current) current.push(cell)
    else cellsByModel.set(cell.model, [cell])
  }
  for (const cells of cellsByModel.values()) {
    cells.sort(
      (left, right) =>
        EFFORT_ORDER.indexOf(left.effort as (typeof EFFORT_ORDER)[number]) -
        EFFORT_ORDER.indexOf(right.effort as (typeof EFFORT_ORDER)[number])
    )
  }
  const models = board.model_order.filter((model) => cellsByModel.has(model))
  return models.map((model, index) => ({
    model,
    cells: cellsByModel.get(model) ?? [],
    color: MODEL_COLORS[index % MODEL_COLORS.length],
    displayName: board.model_names[model] ?? formatRadarModelName(model),
  }))
}

export function FiveTaskPanel(props: {
  board: ModelRadarFiveTask
  settings?: ModelRadarSettings
  iconRegistry?: ModelRadarIconRegistry
  autoEffort?: RadarAutoEffortRowState
}) {
  const { t } = useTranslation()
  const format = useRadarFormatters()
  const [selected, setSelected] = useState<{
    cell: ModelRadarFiveTaskCell
    displayName: string
  } | null>(null)
  const rows = useMemo(() => createFiveTaskRows(props.board), [props.board])

  return (
    <section aria-label={t('Five-task score')} className='mt-5'>
      <div
        className='bg-background text-muted-foreground sticky top-16 z-10 mt-3 mb-1 hidden grid-cols-[repeat(var(--five-task-effort-count),minmax(0,1fr))] gap-1.5 py-1 text-center text-xs font-medium md:grid lg:pl-[16rem]'
        style={
          { '--five-task-effort-count': EFFORT_ORDER.length } as CSSProperties
        }
        aria-hidden='true'
      >
        {EFFORT_ORDER.map((effort) => (
          <span key={effort} className='capitalize'>
            {effort}
          </span>
        ))}
      </div>

      <div className='space-y-2 pt-1'>
        {rows.map((row) => {
          const resolved = resolveRadarModel(
            row.model,
            props.settings,
            props.iconRegistry
          )
          const displayName =
            resolved.displayName === row.model
              ? row.displayName
              : resolved.displayName
          const auto = resolveRadarRowAutoEffort(
            row,
            props.settings,
            props.autoEffort
          )
          const activeEffort =
            auto?.enabled && auto.available ? auto.targetEffort : null
          return (
            <section
              key={row.model}
              aria-label={displayName}
              className='min-w-0 lg:grid lg:grid-cols-[15rem_minmax(0,1fr)] lg:items-center lg:gap-4'
            >
              <header className='mb-1.5 flex items-center gap-2 lg:mb-0'>
                <span className='shrink-0'>
                  <ModelBadge
                    color={row.color}
                    model={row.model}
                    settings={props.settings}
                    iconRegistry={props.iconRegistry}
                  />
                </span>
                <h3 className='min-w-0 flex-1 truncate text-sm font-semibold'>
                  {displayName}
                </h3>
                {auto?.available ? (
                  <TooltipProvider>
                    <Tooltip>
                      <TooltipTrigger
                        render={
                          <Switch
                            className='ml-auto'
                            checked={auto.enabled}
                            disabled={auto.isSaving}
                            onCheckedChange={auto.onToggle}
                            aria-label={t(
                              'Automatically choose the reasoning tier for {{model}}',
                              { model: displayName }
                            )}
                          />
                        }
                      />
                      <TooltipContent side='top'>
                        {t(
                          auto.enabled
                            ? 'Disable automatic reasoning tier'
                            : 'Enable automatic reasoning tier'
                        )}
                      </TooltipContent>
                    </Tooltip>
                  </TooltipProvider>
                ) : null}
              </header>
              <div
                className='grid grid-cols-2 gap-1.5 md:grid-cols-[repeat(var(--five-task-effort-count),minmax(0,1fr))]'
                style={
                  {
                    '--five-task-effort-count': EFFORT_ORDER.length,
                  } as CSSProperties
                }
              >
                {EFFORT_ORDER.map((effort) => {
                  const cell = row.cells.find(
                    (item) => item.effort.toLowerCase() === effort
                  )
                  if (!cell) {
                    return (
                      <div
                        key={effort}
                        aria-hidden='true'
                        className='hidden md:block'
                      />
                    )
                  }
                  const autoSelected =
                    activeEffort !== null &&
                    cell.effort.toLowerCase() === activeEffort
                  const scoreClass =
                    cell.score === null
                      ? 'text-muted-foreground'
                      : IQ_TEXT_CLASSES[getIqTone((cell.score / 150) * 100)]
                  return (
                    <button
                      key={effort}
                      type='button'
                      aria-haspopup='dialog'
                      aria-label={t('View details for {{model}} {{effort}}', {
                        model: cell.model,
                        effort: cell.effort,
                      })}
                      onClick={() => setSelected({ cell, displayName })}
                      className={`bg-card focus-visible:ring-ring hover:bg-muted/40 relative flex min-h-11 min-w-0 flex-col justify-center gap-0.5 rounded-md border px-1.5 py-1 text-center transition-colors focus-visible:ring-2 focus-visible:outline-none ${autoSelected ? 'border-primary/60 bg-primary/5' : ''}`}
                    >
                      {autoSelected ? (
                        <>
                          <span className='sr-only'>{t('Current')}</span>
                          <span
                            aria-hidden='true'
                            className='bg-primary text-primary-foreground absolute top-1 right-1 flex size-3.5 items-center justify-center rounded-full'
                          >
                            <HugeiconsIcon
                              icon={Tick02Icon}
                              strokeWidth={3}
                              className='size-2.5'
                            />
                          </span>
                        </>
                      ) : null}
                      <span className='text-muted-foreground block text-[10px] leading-none font-medium capitalize md:hidden'>
                        {cell.effort}
                      </span>
                      <span
                        className={`block text-base leading-5 font-semibold tabular-nums ${scoreClass}`}
                      >
                        {cell.score === null ? '—' : format.decimal(cell.score)}
                      </span>
                      <span className='text-muted-foreground mx-auto flex w-full max-w-32 flex-nowrap items-center justify-between gap-x-1 text-[10px] leading-[14px] whitespace-nowrap tabular-nums'>
                        <span className='min-w-0 truncate'>
                          {format.usdCompact(cell.cost_usd) ?? '—'}
                        </span>
                        <span className='shrink-0'>
                          {cell.duration_minutes == null
                            ? '—'
                            : `${format.runtime(cell.duration_minutes)} ${t('min')}`}
                        </span>
                      </span>
                    </button>
                  )
                })}
              </div>
            </section>
          )
        })}
      </div>
      <FiveTaskCellDetails
        board={props.board}
        cell={selected?.cell ?? null}
        displayName={selected?.displayName ?? ''}
        open={selected !== null}
        onOpenChange={(open) => {
          if (!open) setSelected(null)
        }}
      />
    </section>
  )
}
