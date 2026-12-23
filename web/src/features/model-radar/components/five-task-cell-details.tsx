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

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Popover,
  PopoverContent,
  PopoverTitle,
  PopoverTrigger,
} from '@/components/ui/popover'
import { cn } from '@/lib/utils'

import { useRadarFormatters } from '../hooks/use-radar-formatters'
import { getIqTone, IQ_TEXT_CLASSES } from '../lib/model-radar'
import type { ModelRadarFiveTask, ModelRadarFiveTaskCell } from '../types'

const TASKS = [
  { key: 'nailong', label: 'Nailong' },
  { key: 'combined', label: 'Qin Shi Huang' },
  { key: 'pompeii', label: 'Pompeii' },
  { key: 'pelican', label: 'Pelican' },
  { key: 'candy', label: 'Candy' },
] as const

const NAILONG_RUBRIC_LABELS = {
  likeness: 'Character likeness',
  riding: 'Riding',
  bicycle: 'Bicycle',
  animation: 'Animation',
  presentation: 'Presentation',
} as const

export function FiveTaskCellDetails(props: {
  board: ModelRadarFiveTask
  cell: ModelRadarFiveTaskCell | null
  displayName: string
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { t } = useTranslation()
  const format = useRadarFormatters()
  const cell = props.cell
  if (!cell) return null
  const scoreTone =
    cell.score === null
      ? 'text-muted-foreground'
      : IQ_TEXT_CLASSES[getIqTone((cell.score / 150) * 100)]

  return (
    <Dialog open={props.open} onOpenChange={props.onOpenChange}>
      <DialogContent className='max-h-[min(88vh,760px)] overflow-y-auto sm:max-w-2xl'>
        <DialogHeader className='pr-10'>
          <DialogTitle className='break-words'>
            {props.displayName}{' '}
            <span className='text-muted-foreground ml-1 text-sm font-normal capitalize'>
              {cell.effort}
            </span>
            <Badge variant='secondary' className='ml-2 align-middle'>
              {t('Complete')}
            </Badge>
          </DialogTitle>
          <DialogDescription>
            {t(
              'Score, task breakdown, cost and runtime for this configuration.'
            )}
          </DialogDescription>
        </DialogHeader>
        <DialogClose
          render={
            <Button
              type='button'
              variant='ghost'
              size='icon-sm'
              className='absolute top-2 right-2'
              aria-label={t('Close')}
            />
          }
        >
          <span aria-hidden='true'>×</span>
        </DialogClose>

        <div className='grid grid-cols-3 gap-2'>
          <Metric
            label={t('Five-task total')}
            value={format.decimal(cell.score) ?? '—'}
            className={scoreTone}
          />
          <Metric
            label={t('Cost (USD)')}
            value={format.usdPrecise(cell.cost_usd) ?? '—'}
          />
          <Metric
            label={t('Runtime (min)')}
            value={format.decimal(cell.duration_minutes) ?? '—'}
          />
        </div>

        <section aria-label={t('Task scores')}>
          <h3 className='mb-2 text-xs font-semibold'>{t('Task scores')}</h3>
          <dl className='overflow-hidden rounded-lg border'>
            {TASKS.map((task) => (
              <div
                key={task.key}
                className='border-border/70 flex items-center justify-between gap-4 border-b px-3 py-2 last:border-b-0'
              >
                <dt className='min-w-0 text-xs font-medium'>{t(task.label)}</dt>
                <dd className='shrink-0 text-right text-sm font-medium tabular-nums'>
                  {task.key === 'nailong' ? (
                    <NailongScorePopover
                      scores={cell.nailong_rubric.scores}
                      fallback={
                        format.decimal(cell.task_scores[task.key]) ?? '—'
                      }
                    />
                  ) : (
                    (format.decimal(cell.task_scores[task.key]) ?? '—')
                  )}
                </dd>
              </div>
            ))}
          </dl>
        </section>

        <p className='text-muted-foreground text-[11px]'>
          {t('Round {{round}} · verified {{time}}', {
            round: props.board.round_id,
            time: format.dateTime(props.board.verified_at),
          })}
        </p>
      </DialogContent>
    </Dialog>
  )
}

function NailongScorePopover(props: {
  scores: Record<string, number>
  fallback: string
}) {
  const { t } = useTranslation()
  const format = useRadarFormatters()
  return (
    <Popover>
      <PopoverTrigger
        render={
          <Button
            type='button'
            variant='ghost'
            className='h-auto px-1 py-0 font-medium tabular-nums'
            aria-label={t('View Nailong score details')}
          />
        }
      >
        {props.fallback}
      </PopoverTrigger>
      <PopoverContent align='end' className='w-64 max-w-[calc(100vw-2rem)]'>
        <PopoverTitle>{t('Nailong score details')}</PopoverTitle>
        <dl className='grid grid-cols-[1fr_auto] gap-x-4 gap-y-2 text-xs tabular-nums'>
          {Object.entries(NAILONG_RUBRIC_LABELS).map(([key, label]) => (
            <div key={key} className='contents'>
              <dt className='text-muted-foreground'>{t(label)}</dt>
              <dd>{format.decimal(props.scores[key] ?? null) ?? '—'}</dd>
            </div>
          ))}
        </dl>
      </PopoverContent>
    </Popover>
  )
}

function Metric(props: { label: string; value: string; className?: string }) {
  return (
    <div className='bg-muted/30 min-w-0 rounded-lg border px-3 py-2.5'>
      <p className='text-muted-foreground text-[11px]'>{props.label}</p>
      <p
        className={cn(
          'mt-0.5 truncate text-lg leading-tight font-semibold tabular-nums',
          props.className
        )}
      >
        {props.value}
      </p>
    </div>
  )
}
