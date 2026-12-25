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
import { useQuery } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import type { IconBadgeTone } from '@/components/ui/icon-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getAllChannels, getChannel, getChannelAdmissionStats } from '../../api'
import {
  DEFAULT_ADMISSION_LIVE_REFRESH_SECONDS,
  admissionLiveStatus,
  admissionRpmBlocked,
  effectiveAdmissionControl,
  formatAdmissionBucketWidth,
  hasAdmissionMonitor,
  hasAdmissionQueue,
  hasAdmissionStatsMonitor,
  hasAdmissionStatsQueue,
  parseAdmissionLiveRefreshSeconds,
} from '../../lib/admission'
import type { Channel } from '../../types'
import { useAdmissionQueueAnimation } from './use-admission-queue-animation'

const EMPTY_CHANNELS: Channel[] = []
const DEFAULT_CHANNEL_ID = 0
const LIVE_REFRESH_STORAGE_KEY = 'channels:admission:live-refresh'

function hasAdmissionMonitorScope(channel: Channel): boolean {
  return hasAdmissionMonitor(channel) || (channel.aggregate_id ?? 0) > 0
}

function readLiveRefreshSeconds(): number {
  if (typeof window === 'undefined') {
    return DEFAULT_ADMISSION_LIVE_REFRESH_SECONDS
  }
  try {
    return parseAdmissionLiveRefreshSeconds(
      window.localStorage.getItem(LIVE_REFRESH_STORAGE_KEY)
    )
  } catch {
    return DEFAULT_ADMISSION_LIVE_REFRESH_SECONDS
  }
}

const RANGE_OPTIONS = [
  { hours: 1, label: 'Last hour' },
  { hours: 6, label: 'Last 6 hours' },
  { hours: 12, label: 'Last 12 hours' },
  { hours: 24, label: 'Last 24 hours' },
  { hours: 168, label: 'Last 7 days' },
] as const

export type AdmissionRangeHours = (typeof RANGE_OPTIONS)[number]['hours']

export function useChannelAdmissionMonitor(props: {
  initialChannelId?: number
  initialRangeHours?: AdmissionRangeHours
}) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const rangeHours = props.initialRangeHours ?? 24
  const [liveRefreshSeconds, setLiveRefreshSeconds] = useState(
    readLiveRefreshSeconds
  )
  const handleLiveRefreshChange = (seconds: number) => {
    setLiveRefreshSeconds(seconds)
    try {
      window.localStorage.setItem(LIVE_REFRESH_STORAGE_KEY, String(seconds))
    } catch {
      // Storage may be unavailable in private browsing; the session still works.
    }
  }
  const handleChannelChange = (value: string | null) => {
    const nextChannelId = value ? Number(value) : undefined
    void navigate({
      to: '/channels/admission',
      search: (previous) => ({ ...previous, channel_id: nextChannelId }),
      replace: true,
    })
  }
  const handleRangeChange = (value: string | null) => {
    if (!value) {
      return
    }
    const nextRange = Number(value) as AdmissionRangeHours
    void navigate({
      to: '/channels/admission',
      search: (previous) => ({ ...previous, range: nextRange }),
      replace: true,
    })
  }
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const formatCount = (value: number | undefined) =>
    value === undefined ? '—' : formatCompactNumber(value, locale)
  let refetchInterval = 60_000
  if (rangeHours <= 1) {
    refetchInterval = 30_000
  } else if (rangeHours > 24) {
    refetchInterval = 120_000
  }

  const channelsQuery = useQuery({
    queryKey: ['channel-admission-monitor-channels'],
    queryFn: getAllChannels,
    staleTime: 0,
  })
  const channels = channelsQuery.data ?? EMPTY_CHANNELS
  const sortedChannels = useMemo(() => {
    return [...channels].sort((left, right) => {
      const leftQueued = hasAdmissionMonitorScope(left) ? 0 : 1
      const rightQueued = hasAdmissionMonitorScope(right) ? 0 : 1
      if (leftQueued !== rightQueued) {
        return leftQueued - rightQueued
      }
      return left.name.localeCompare(right.name)
    })
  }, [channels])
  const fallbackChannelId =
    sortedChannels.find(hasAdmissionMonitorScope)?.id ??
    sortedChannels[0]?.id ??
    DEFAULT_CHANNEL_ID
  const channelId = props.initialChannelId ?? fallbackChannelId
  const selectedChannelQuery = useQuery({
    queryKey: ['channel-admission-monitor-channel', channelId],
    queryFn: async () => requireServerSuccess(await getChannel(channelId)).data,
    enabled: channelId > 0,
    staleTime: 60_000,
  })
  const selectedChannel =
    selectedChannelQuery.data ??
    sortedChannels.find((channel) => channel.id === channelId)
  const liveQuery = useQuery({
    queryKey: ['channel-admission-live', channelId],
    queryFn: async () => {
      // Queue state changes second by second, so it is polled separately from
      // the heavier window scan that feeds the charts.
      const now = Math.floor(Date.now() / 1000)
      return requireServerSuccess(
        await getChannelAdmissionStats(channelId, {
          start_timestamp: now,
          end_timestamp: now,
        })
      ).data
    },
    enabled: channelId > 0,
    staleTime: 5_000,
    refetchInterval:
      liveRefreshSeconds > 0 ? liveRefreshSeconds * 1_000 : false,
    meta: { errorToast: false },
  })
  const statsQuery = useQuery({
    queryKey: ['channel-admission-stats', channelId, rangeHours],
    queryFn: async () => {
      const end = Math.floor(Date.now() / 1000)
      const start = end - rangeHours * 60 * 60
      return requireServerSuccess(
        await getChannelAdmissionStats(channelId, {
          start_timestamp: start,
          end_timestamp: end,
        })
      ).data
    },
    enabled: channelId > 0,
    refetchInterval,
    meta: { errorToast: false },
  })
  const stats = statsQuery.data
  const [manualRefreshing, setManualRefreshing] = useState(false)
  const refreshNow = async () => {
    if (manualRefreshing) {
      return
    }
    setManualRefreshing(true)
    try {
      await Promise.all([
        channelsQuery.refetch(),
        selectedChannelQuery.refetch(),
        liveQuery.refetch(),
        statsQuery.refetch(),
      ])
    } finally {
      setManualRefreshing(false)
    }
  }
  const live = liveQuery.data ?? stats
  const {
    activeUsers,
    waitingUsers,
    waitingRequests,
    waitingCount,
    admittedPills,
    activePillRefs,
    queuedRowRefs,
  } = useAdmissionQueueAnimation(live)
  const channelOptions = sortedChannels.map((channel) => ({
    value: String(channel.id),
    label: `${channel.name} · #${channel.id}`,
  }))
  if (
    selectedChannel &&
    !channelOptions.some((option) => option.value === String(channelId))
  ) {
    channelOptions.unshift({
      value: String(selectedChannel.id),
      label: `${selectedChannel.name} · #${selectedChannel.id}`,
    })
  }
  const aggregateScope = live?.rate_limit_scope === 'aggregate'
  const limit = aggregateScope
    ? (live?.aggregate_concurrency_limit ?? 0)
    : (live?.concurrency_limit ?? selectedChannel?.concurrency_limit ?? 0)
  const rpmLimit = aggregateScope
    ? (live?.aggregate_rpm_limit ?? 0)
    : (live?.rpm_limit ?? selectedChannel?.rpm_limit ?? 0)
  const rpm = live?.rpm ?? 0
  const rpmUsers = live?.rpm_users ?? []
  // These live counters are scoped to one pool. Use limits from that same
  // layer so aggregate activity is never compared with a child-only cap.
  const userRateLimits = aggregateScope
    ? (live?.aggregate_user_rate_limits ?? [])
    : (live?.user_rate_limits ?? selectedChannel?.user_rate_limits ?? [])
  const userRpmLimits = new Map(
    userRateLimits.map((entry) => [entry.user_id, entry.rpm_limit ?? 0])
  )
  const rpmConfigured =
    rpmLimit > 0 ||
    [...userRpmLimits.values()].some((userLimit) => userLimit > 0)
  const rpmBlocked = admissionRpmBlocked(rpm, rpmLimit, rpmUsers, userRpmLimits)
  let rpmLabel = '—'
  if (rpmConfigured) {
    rpmLabel = formatCount(rpm)
    if (rpmLimit > 0) {
      rpmLabel = `${formatCount(rpm)} / ${formatCount(rpmLimit)}`
    }
  }
  const rpmRows = (() => {
    const rows = new Map<
      number,
      { user_id: number; username?: string; count: number }
    >()
    for (const user of rpmUsers) {
      rows.set(user.user_id, { ...user })
    }
    for (const [userId, userLimit] of userRpmLimits) {
      if (userLimit > 0 && !rows.has(userId)) {
        const userLimitEntry =
          selectedChannel?.user_rate_limits?.find(
            (entry) => entry.user_id === userId
          ) ?? userRateLimits.find((entry) => entry.user_id === userId)
        rows.set(userId, {
          user_id: userId,
          username: userLimitEntry?.username ?? undefined,
          count: 0,
        })
      }
    }
    return [...rows.values()].sort(
      (left, right) => right.count - left.count || left.user_id - right.user_id
    )
  })()
  let rpmPercent = 0
  if (rpmLimit > 0) {
    rpmPercent = Math.min(100, Math.round((rpm / rpmLimit) * 100))
  } else {
    for (const row of rpmRows) {
      const userLimit = userRpmLimits.get(row.user_id) ?? 0
      if (userLimit > 0) {
        rpmPercent = Math.max(
          rpmPercent,
          Math.min(100, Math.round((row.count / userLimit) * 100))
        )
      }
    }
  }
  let hasQueue = selectedChannel ? hasAdmissionQueue(selectedChannel) : true
  let monitorEnabled = selectedChannel
    ? hasAdmissionMonitor(selectedChannel)
    : true
  if (live) {
    hasQueue = hasAdmissionStatsQueue(live)
    monitorEnabled = hasAdmissionStatsMonitor(live)
  }
  const admissionControl = selectedChannel
    ? effectiveAdmissionControl(selectedChannel)
    : undefined
  const waitingLabel =
    admissionControl && admissionControl.max_waiting_total > 0
      ? `${formatCount(waitingCount)} / ${formatCount(admissionControl.max_waiting_total)}`
      : formatCount(waitingCount)
  const rangeOption = RANGE_OPTIONS.find(
    (option) => option.hours === rangeHours
  )
  const rangeLabel = t(rangeOption?.label ?? 'Last 24 hours')
  const bucketWidth = formatAdmissionBucketWidth(stats?.bucket_seconds ?? 60)
  const activeCount = live?.active ?? 0
  const liveStatus = admissionLiveStatus(activeCount, waitingCount)
  let liveStatusLabel = t('Ready')
  let liveStatusDotClass = 'bg-muted-foreground/50'
  let showLiveStatusBadge = true
  if (hasQueue) {
    if (liveStatus === 'running') {
      liveStatusLabel = t('Running')
      liveStatusDotClass = 'bg-success animate-pulse'
    } else if (liveStatus === 'waiting') {
      liveStatusLabel = t('Waiting')
      liveStatusDotClass = 'bg-warning animate-pulse'
    }
  } else if (rpmBlocked) {
    showLiveStatusBadge = false
  } else if (rpm > 0) {
    liveStatusLabel = t('Running')
    liveStatusDotClass = 'bg-success animate-pulse'
  }
  let rpmMeterClass = 'bg-success'
  if (rpmBlocked || rpmPercent >= 100) {
    rpmMeterClass = 'bg-destructive'
  } else if (rpmPercent >= 80) {
    rpmMeterClass = 'bg-warning'
  }
  let concurrencyMeterClass = 'bg-success'
  if (waitingCount > 0 || (limit > 0 && activeCount >= limit)) {
    concurrencyMeterClass = 'bg-warning'
  }
  const concurrencyPercent =
    limit > 0 ? Math.min(100, Math.round((activeCount / limit) * 100)) : 0
  let liveHeaderTone: IconBadgeTone = 'neutral'
  if (rpmBlocked) {
    liveHeaderTone = 'destructive'
  } else if (hasQueue && (waitingCount > 0 || liveStatus === 'waiting')) {
    liveHeaderTone = 'warning'
  } else if ((hasQueue && activeCount > 0) || (!hasQueue && rpm > 0)) {
    liveHeaderTone = 'success'
  }

  return {
    channelsQuery,
    statsQuery,
    stats,
    selectedChannel,
    formatCount,
    monitorEnabled,
    channelId,
    liveHeaderTone,
    live,
    showLiveStatusBadge,
    liveStatusDotClass,
    liveStatusLabel,
    hasQueue,
    liveStatus,
    waitingCount,
    rpmBlocked,
    liveRefreshSeconds,
    handleLiveRefreshChange,
    rpmConfigured,
    limit,
    activeCount,
    concurrencyMeterClass,
    concurrencyPercent,
    activeUsers,
    admittedPills,
    activePillRefs,
    waitingLabel,
    waitingUsers,
    rpmLabel,
    rpmPercent,
    rpmMeterClass,
    rpmUsers,
    userRpmLimits,
    waitingRequests,
    queuedRowRefs,
    rpmRows,
    rpmLimit,
    rpm,
    rangeLabel,
    bucketWidth,
    channelOptions,
    handleChannelChange,
    rangeHours,
    handleRangeChange,
    manualRefreshing,
    refreshNow,
  }
}
export type ChannelAdmissionMonitorState = ReturnType<
  typeof useChannelAdmissionMonitor
>
export { RANGE_OPTIONS }
