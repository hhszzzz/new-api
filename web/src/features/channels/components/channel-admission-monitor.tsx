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
import { Link } from '@tanstack/react-router'
import { ArrowLeft, Gauge, RefreshCw } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { Combobox } from '@/components/ui/combobox'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { cn } from '@/lib/utils'

import { ChannelAdmissionHistory } from './admission/channel-admission-history'
import { ChannelAdmissionLivePanel } from './admission/channel-admission-live-panel'
import { ChannelAdmissionScopeSummary } from './admission/channel-admission-scope-summary'
import {
  useChannelAdmissionMonitor,
  RANGE_OPTIONS,
  type AdmissionRangeHours,
} from './admission/use-channel-admission-monitor'
import { ChannelAdmissionSettingsPanel } from './channel-admission-settings-panel'

export function ChannelAdmissionMonitor(props: {
  initialChannelId?: number
  initialRangeHours?: AdmissionRangeHours
}) {
  const { t } = useTranslation()
  const view = useChannelAdmissionMonitor(props)
  let content: ReactNode
  if (view.channelsQuery.isLoading) {
    content = <LoadingState />
  } else if (view.channelsQuery.isError) {
    content = (
      <p role='alert' className='text-destructive text-sm'>
        {t('Failed to load channels')}
      </p>
    )
  } else if (view.statsQuery.isError && !view.stats) {
    content = (
      <p role='alert' className='text-destructive text-sm'>
        {t('Failed to load channel admission statistics')}
      </p>
    )
  } else if (!view.selectedChannel) {
    content = (
      <EmptyState
        icon={Gauge}
        title={t('No channels found')}
        description={t(
          'Create a channel before monitoring its admission queue.'
        )}
      />
    )
  } else if (view.statsQuery.isLoading) {
    content = <LoadingState />
  } else {
    content = (
      <>
        {!view.monitorEnabled && (
          <EmptyState
            icon={Gauge}
            bordered
            className='min-h-[160px] rounded-2xl'
            title={t('Admission queue is inactive')}
            description={t(
              'This channel has no concurrency limit, so requests are never queued. Configure a concurrency limit to start using the queue.'
            )}
            action={
              <Button
                variant='outline'
                render={
                  <Link to='/channels' search={{ edit: view.channelId }} />
                }
              >
                {t('Edit channel settings')}
              </Button>
            }
          />
        )}

        <ChannelAdmissionLivePanel view={view} />

        <ChannelAdmissionHistory view={view} />

        <ChannelAdmissionSettingsPanel
          channel={{
            ...view.selectedChannel,
            rpm_limit: view.live?.rpm_limit ?? view.selectedChannel.rpm_limit,
            concurrency_limit:
              view.live?.concurrency_limit ??
              view.selectedChannel.concurrency_limit,
            user_rate_limits:
              view.live?.user_rate_limits ??
              view.selectedChannel.user_rate_limits,
          }}
        />
      </>
    )
  }

  return (
    <main className='h-full overflow-y-auto'>
      <div
        className={cn(
          'mx-auto flex w-full max-w-7xl flex-col gap-4 p-4 md:p-6',
          !view.hasQueue && 'pb-0 md:pb-0'
        )}
      >
        <header className='flex flex-wrap items-end justify-between gap-3'>
          <div className='flex items-start gap-3'>
            <Button
              variant='outline'
              size='icon'
              aria-label={t('Back to channels')}
              title={t('Back to channels')}
              render={<Link to='/channels' />}
            >
              <ArrowLeft className='size-4' />
            </Button>
            <div className='flex flex-col gap-1'>
              <h1 className='text-xl font-semibold tracking-tight'>
                {t('Channel Admission')}
              </h1>
              <ChannelAdmissionScopeSummary view={view} />
            </div>
          </div>
          <div className='flex flex-wrap items-end gap-2'>
            <div className='flex w-full flex-col gap-1 sm:w-60'>
              <Label htmlFor='admission-monitor-channel'>{t('Channel')}</Label>
              <Combobox
                id='admission-monitor-channel'
                options={view.channelOptions}
                value={view.channelId ? String(view.channelId) : ''}
                onValueChange={view.handleChannelChange}
                placeholder={t('Select channel')}
                searchPlaceholder={t('Search channels')}
                emptyText={t('No channels found')}
                className='h-8 w-full'
              />
            </div>
            <div className='flex w-full flex-col gap-1 sm:w-48'>
              <Label htmlFor='admission-monitor-range'>{t('Time range')}</Label>
              <Select
                value={String(view.rangeHours)}
                onValueChange={view.handleRangeChange}
                items={RANGE_OPTIONS.map((option) => ({
                  value: String(option.hours),
                  label: t(option.label),
                }))}
              >
                <SelectTrigger id='admission-monitor-range' className='w-full'>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent alignItemWithTrigger={false}>
                  <SelectGroup>
                    {RANGE_OPTIONS.map((option) => (
                      <SelectItem
                        key={option.hours}
                        value={String(option.hours)}
                      >
                        {t(option.label)}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </div>
            <Button
              type='button'
              variant='outline'
              size='icon'
              aria-label={t('Refresh')}
              title={t('Refresh')}
              disabled={view.manualRefreshing}
              onClick={() => {
                void view.refreshNow()
              }}
            >
              <RefreshCw
                className={cn(
                  'size-4',
                  view.manualRefreshing && 'animate-spin'
                )}
              />
            </Button>
          </div>
        </header>

        {content}
      </div>
    </main>
  )
}
