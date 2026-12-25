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
import { CheckCircle2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Progress } from '@/components/ui/progress'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { cn } from '@/lib/utils'

import { formatAdmissionWaitMs } from '../../lib/admission'
import {
  ChannelAdmissionRpmUserCard,
  type AdmissionRpmUserRow,
} from '../channel-admission-rpm-user-card'
import { MetricCell } from './channel-admission-metric-cell'
import type { ChannelAdmissionMonitorState } from './use-channel-admission-monitor'

export function ChannelAdmissionQueuePanel(props: {
  view: Pick<
    ChannelAdmissionMonitorState,
    | 'live'
    | 'formatCount'
    | 'limit'
    | 'activeCount'
    | 'concurrencyMeterClass'
    | 'concurrencyPercent'
    | 'activeUsers'
    | 'admittedPills'
    | 'activePillRefs'
    | 'waitingLabel'
    | 'waitingCount'
    | 'waitingUsers'
    | 'rpmBlocked'
    | 'rpmLabel'
    | 'rpmConfigured'
    | 'rpmPercent'
    | 'rpmMeterClass'
    | 'rpmUsers'
    | 'userRpmLimits'
    | 'waitingRequests'
    | 'queuedRowRefs'
    | 'rpmRows'
    | 'rpmLimit'
  >
}) {
  const { t } = useTranslation()
  return (
    <div className='grid lg:h-[288px] lg:grid-cols-[256px_minmax(0,1fr)]'>
      <div className='flex min-h-0 flex-col p-4 max-lg:border-b sm:p-5 lg:border-r'>
        <div className='text-muted-foreground text-xs font-medium'>
          {t('Concurrency')}
        </div>
        <div className='mt-1 font-mono text-3xl font-semibold tracking-tight tabular-nums'>
          <span
            key={props.view.live?.active}
            className='admission-count-bump inline-block'
          >
            {props.view.formatCount(props.view.live?.active)}
          </span>
          {props.view.limit > 0 && (
            <span className='text-muted-foreground text-xl font-medium'>
              {' / '}
              {props.view.formatCount(props.view.limit)}
            </span>
          )}
        </div>
        {props.view.limit > 0 && props.view.limit <= 12 && (
          <div
            aria-hidden='true'
            className='mt-2.5 grid w-full gap-1'
            style={{
              gridTemplateColumns: `repeat(${props.view.limit}, minmax(0, 1fr))`,
            }}
          >
            {Array.from({ length: props.view.limit }, (_, index) => (
              <span
                key={index}
                className={cn(
                  'h-2 rounded-full transition-colors',
                  index < props.view.activeCount
                    ? props.view.concurrencyMeterClass
                    : 'bg-foreground/10'
                )}
              />
            ))}
          </div>
        )}
        {props.view.limit > 12 && (
          <Progress
            value={props.view.concurrencyPercent}
            aria-label={t('Concurrency')}
            className='mt-2.5 w-full'
            trackClassName='h-2 bg-foreground/10'
            indicatorClassName={props.view.concurrencyMeterClass}
          />
        )}
        <div className='border-border/60 mt-3 min-h-0 flex-1 border-t pt-3'>
          <div className='hover-scrollbar flex min-h-[26px] flex-wrap content-start items-center gap-1.5 lg:max-h-full lg:overflow-y-auto'>
            {props.view.activeUsers.length > 0 ? (
              <>
                {props.view.activeUsers.flatMap((user) => {
                  const name = user.username || `${t('User')} #${user.user_id}`
                  return Array.from({ length: user.count }, (_, index) => {
                    const pillKey = `${user.user_id}-${index}`
                    const justAdmitted = props.view.admittedPills.has(pillKey)
                    return (
                      <div
                        key={pillKey}
                        data-admission-user={user.user_id}
                        ref={(element) => {
                          if (element) {
                            props.view.activePillRefs.current.set(
                              pillKey,
                              element
                            )
                          } else {
                            props.view.activePillRefs.current.delete(pillKey)
                          }
                        }}
                        className={cn(
                          'bg-background/90 border-border/60 inline-flex items-center rounded-full border px-2.5 py-0.5 text-xs shadow-2xs',
                          justAdmitted && 'admission-row-admitted'
                        )}
                      >
                        <span className='max-w-36 truncate font-medium'>
                          {name}
                        </span>
                      </div>
                    )
                  })
                })}
              </>
            ) : (
              <span className='text-muted-foreground text-xs'>—</span>
            )}
          </div>
        </div>
      </div>

      <div className='flex min-h-0 min-w-0 flex-col gap-3 p-4'>
        <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'>
          <MetricCell
            label={t('Waiting')}
            value={props.view.waitingLabel}
            valueClassName={
              props.view.waitingCount > 0 ? 'text-warning' : undefined
            }
          />
          <MetricCell
            label={t('Waiting users')}
            value={props.view.formatCount(props.view.waitingUsers.length)}
          />
          <MetricCell
            label={t('Oldest wait')}
            value={
              props.view.waitingCount > 0
                ? formatAdmissionWaitMs(props.view.live?.oldest_wait_ms)
                : '—'
            }
          />
          <TooltipProvider delay={150}>
            <Tooltip>
              <TooltipTrigger
                render={
                  <div
                    tabIndex={0}
                    className='bg-muted/40 focus-visible:ring-ring/50 flex flex-col justify-between rounded-xl px-3 py-2 text-left outline-none focus-visible:ring-2'
                  />
                }
              >
                <div className='text-muted-foreground truncate text-[11px] font-medium'>
                  {t('RPM')}
                </div>
                <div
                  className={cn(
                    'mt-1 truncate font-mono text-sm font-semibold tabular-nums',
                    props.view.rpmBlocked && 'text-destructive'
                  )}
                  title={props.view.rpmLabel}
                >
                  {props.view.rpmLabel}
                </div>
                {props.view.rpmConfigured && (
                  <Progress
                    value={props.view.rpmPercent}
                    aria-label={t('RPM')}
                    className='mt-1.5 w-full'
                    trackClassName='h-1 bg-foreground/10'
                    indicatorClassName={props.view.rpmMeterClass}
                  />
                )}
              </TooltipTrigger>
              <TooltipContent side='top' className='max-w-xs'>
                <div className='flex flex-col gap-1 text-xs'>
                  <div className='font-medium'>{t('RPM')}</div>
                  {props.view.rpmUsers.length > 0 ? (
                    props.view.rpmUsers.map((user) => {
                      const userLimit =
                        props.view.userRpmLimits.get(user.user_id) ?? 0
                      const name =
                        user.username || `${t('User')} #${user.user_id}`
                      return (
                        <div
                          key={user.user_id}
                          className='flex items-center justify-between gap-3'
                        >
                          <span className='truncate'>{name}</span>
                          <span className='shrink-0 font-mono tabular-nums'>
                            {props.view.formatCount(user.count)}
                            {userLimit > 0
                              ? ` / ${props.view.formatCount(userLimit)}`
                              : ''}
                          </span>
                        </div>
                      )
                    })
                  ) : (
                    <div className='text-muted-foreground'>
                      {t('No RPM usage this minute')}
                    </div>
                  )}
                </div>
              </TooltipContent>
            </Tooltip>
          </TooltipProvider>
        </div>

        <div
          className={cn(
            'grid min-h-0 flex-1 gap-3',
            props.view.rpmConfigured && 'lg:grid-cols-[minmax(0,1fr)_264px]'
          )}
        >
          <div className='bg-muted/35 flex min-h-0 flex-col rounded-xl p-3'>
            <header className='flex items-center gap-2'>
              <span className='text-muted-foreground text-xs font-medium'>
                {t('Queued requests')}
              </span>
              <span className='text-muted-foreground ml-auto font-mono text-xs tabular-nums'>
                {props.view.waitingRequests.length}
              </span>
            </header>
            <div className='hover-scrollbar mt-2 flex min-h-0 flex-1 flex-col overflow-y-auto pr-0.5'>
              {props.view.waitingRequests.length > 0 ? (
                <ul className='flex flex-wrap gap-1.5'>
                  {props.view.waitingRequests.map((request) => {
                    const displayName =
                      request.username || `${t('User')} #${request.user_id}`
                    const priorityLabel =
                      request.priority !== 0
                        ? `${t('Priority')} ${request.priority}`
                        : ''
                    return (
                      <li
                        key={request.id}
                        ref={(element) => {
                          if (element) {
                            props.view.queuedRowRefs.current.set(
                              request.user_id,
                              element
                            )
                          } else {
                            props.view.queuedRowRefs.current.delete(
                              request.user_id
                            )
                          }
                        }}
                        className='admission-queued-enter bg-background/85 flex w-full items-center gap-2 rounded-full px-3 py-1 shadow-2xs sm:w-64'
                      >
                        <span className='min-w-0 flex-1 truncate text-xs font-medium'>
                          {displayName}
                        </span>
                        {priorityLabel && (
                          <Badge
                            variant='secondary'
                            className='h-4 px-1.5 text-[10px]'
                          >
                            {priorityLabel}
                          </Badge>
                        )}
                        <span className='text-muted-foreground shrink-0 font-mono text-[11px] tabular-nums'>
                          {formatAdmissionWaitMs(request.wait_ms)}
                        </span>
                      </li>
                    )
                  })}
                </ul>
              ) : (
                <div className='text-muted-foreground m-auto flex items-center gap-1.5 text-xs'>
                  <CheckCircle2 className='text-success size-3.5' />
                  <span>{t('No users are waiting')}</span>
                </div>
              )}
            </div>
          </div>
          {props.view.rpmConfigured && (
            <div className='bg-muted/35 flex min-h-0 flex-col rounded-xl p-3'>
              <header className='flex items-center gap-2'>
                <span className='text-muted-foreground text-xs font-medium'>
                  {t('RPM users')}
                </span>
                <span className='text-muted-foreground ml-auto font-mono text-xs tabular-nums'>
                  {props.view.rpmRows.length}
                </span>
              </header>
              <div className='hover-scrollbar mt-2 flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto pr-0.5'>
                {props.view.rpmRows.length > 0 ? (
                  props.view.rpmRows.map((row: AdmissionRpmUserRow) => (
                    <ChannelAdmissionRpmUserCard
                      key={row.user_id}
                      row={row}
                      userLimit={props.view.userRpmLimits.get(row.user_id) ?? 0}
                      rpmLimit={props.view.rpmLimit}
                      formatCount={props.view.formatCount}
                    />
                  ))
                ) : (
                  <div className='text-muted-foreground m-auto text-xs'>
                    {t('No RPM usage this minute')}
                  </div>
                )}
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
