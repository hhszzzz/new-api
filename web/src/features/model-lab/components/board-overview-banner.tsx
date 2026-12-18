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
import { Clock } from 'lucide-react'
import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

export type BoardOverviewTone = 'healthy' | 'warning' | 'danger' | 'neutral'

export type BoardOverviewMetric = {
  key: string
  label: string
  value: ReactNode
  caption?: string
}

export type BoardOverviewBannerProps = {
  tone: BoardOverviewTone
  title: string
  subtitle: string
  metrics: BoardOverviewMetric[]
}

const TONE_STYLES: Record<
  BoardOverviewTone,
  { rail: string; wash: string; dot: string }
> = {
  healthy: {
    rail: 'bg-emerald-500',
    wash: 'bg-emerald-500/[0.045] dark:bg-emerald-500/[0.07]',
    dot: 'bg-emerald-500 ring-emerald-500/20',
  },
  warning: {
    rail: 'bg-amber-500',
    wash: 'bg-amber-500/[0.05] dark:bg-amber-500/[0.08]',
    dot: 'bg-amber-500 ring-amber-500/20',
  },
  danger: {
    rail: 'bg-rose-500',
    wash: 'bg-rose-500/[0.045] dark:bg-rose-500/[0.07]',
    dot: 'bg-rose-500 ring-rose-500/20',
  },
  neutral: {
    rail: 'bg-muted-foreground/40',
    wash: 'bg-muted/25',
    dot: 'bg-muted-foreground/60 ring-muted-foreground/15',
  },
}

export function BoardOverviewBanner(props: BoardOverviewBannerProps) {
  const tone = TONE_STYLES[props.tone]

  return (
    <section className='bg-card relative overflow-hidden rounded-xl border'>
      <div className='flex flex-col divide-y lg:flex-row lg:divide-x lg:divide-y-0'>
        {/* Left live status anchor */}
        <div
          className={cn(
            'relative flex flex-col justify-center py-4 pr-5 pl-6 lg:w-[310px] lg:shrink-0 xl:w-[340px]',
            tone.wash
          )}
        >
          <span
            className={cn('absolute inset-y-0 left-0 w-1', tone.rail)}
            aria-hidden='true'
          />
          <div className='flex items-center gap-2.5'>
            <span
              className={cn('size-2.5 shrink-0 rounded-full ring-4', tone.dot)}
              aria-hidden='true'
            />
            <span className='text-foreground truncate text-[15px] font-semibold tracking-tight'>
              {props.title}
            </span>
          </div>
          {props.subtitle ? (
            <div className='text-muted-foreground mt-1.5 flex items-center gap-1.5 pl-5 text-xs tabular-nums'>
              <Clock
                className='size-3.5 shrink-0 opacity-75'
                aria-hidden='true'
              />
              <span className='truncate'>{props.subtitle}</span>
            </div>
          ) : null}
        </div>

        {/* Right 4-cell hairline metric band */}
        <div className='grid flex-1 grid-cols-2 divide-x divide-y sm:grid-cols-4 sm:divide-y-0'>
          {props.metrics.map((metric) => (
            <div
              key={metric.key}
              className='flex min-w-0 flex-col justify-center px-4 py-3.5 sm:px-5 sm:py-4'
            >
              <div className='text-muted-foreground truncate text-xs'>
                {metric.label}
              </div>
              <div className='text-foreground mt-1.5 font-mono text-xl leading-none font-semibold tracking-tight tabular-nums'>
                {metric.value}
              </div>
              {metric.caption ? (
                <div className='text-muted-foreground mt-1.5 truncate text-[11px] tabular-nums'>
                  {metric.caption}
                </div>
              ) : null}
            </div>
          ))}
        </div>
      </div>
    </section>
  )
}
