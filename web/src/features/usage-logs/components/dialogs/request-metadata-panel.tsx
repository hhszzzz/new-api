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

import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { cn } from '@/lib/utils'

import type { UsageLog } from '../../data/schema'
import { getReasoningEffortVariant, logTokenName } from '../../lib/format'
import type { LogOtherData } from '../../types'
import { DetailRow } from './log-detail-layout'
import { PerformanceTimingPanel } from './performance-timing-panel'

type Props = {
  log: UsageLog
  other: LogOtherData | null
  diagnostics: LogOtherData['diagnostics']
  isAdminView: boolean
  adminInfo: LogOtherData['admin_info']
  channelChain?: string
  showAdminIp: boolean
  diagnosticIp?: string
  userAgentHeader?: [string, string]
  reasoningEffortVariant: StatusBadgeProps['variant']
  showAutoEffort: boolean
  autoEffortApplied: boolean
  showAutoEffortFrom: boolean
  autoEffortFrom?: string
  autoEffortTo?: string
  autoEffort: LogOtherData['reasoning_effort_auto']
  autoEffortPolicyLabel?: string
  autoEffortSkipLabel?: string
  timing: ReturnType<typeof import('../../lib/format').resolveLogTimingMetrics>
  showTiming: boolean
  transportLabel: string
}

function formatDiagnosticBytes(value: number | undefined): string {
  if (value == null || !Number.isFinite(value) || value < 0) return '-'
  if (value < 1024) return `${value} B`
  if (value < 1024 * 1024) return `${(value / 1024).toFixed(1)} KiB`
  return `${(value / 1024 / 1024).toFixed(1)} MiB`
}

export function RequestMetadataPanel(props: Props) {
  const { t } = useTranslation()
  const {
    log,
    other,
    diagnostics,
    isAdminView,
    adminInfo,
    channelChain,
    showAdminIp,
    diagnosticIp,
    userAgentHeader,
    reasoningEffortVariant,
    showAutoEffort,
    autoEffortApplied,
    showAutoEffortFrom,
    autoEffortFrom,
    autoEffortTo,
    autoEffort,
    autoEffortPolicyLabel,
    autoEffortSkipLabel,
    timing,
    showTiming,
    transportLabel,
  } = props
  return (
    <div className='min-w-0 space-y-1'>
      {log.request_id && (
        <DetailRow label={t('Request ID')} value={log.request_id} mono />
      )}
      {log.upstream_request_id && (
        <DetailRow
          label={t('Upstream Request ID')}
          value={log.upstream_request_id}
          mono
        />
      )}

      {isAdminView &&
        diagnostics &&
        (diagnostics.request_size != null ||
          diagnostics.response_size != null ||
          diagnostics.upstream_request_size != null) && (
          <DetailRow
            label={t('Payload Size')}
            value={
              <span className='flex flex-wrap gap-x-3 gap-y-0.5'>
                {diagnostics.request_size != null && (
                  <span>
                    {t('Request')}:{' '}
                    {formatDiagnosticBytes(diagnostics.request_size)}
                  </span>
                )}
                {diagnostics.upstream_request_size != null && (
                  <span>
                    {t('Upstream Request')}:{' '}
                    {formatDiagnosticBytes(diagnostics.upstream_request_size)}
                  </span>
                )}
                {diagnostics.response_size != null && (
                  <span>
                    {t('Response')}:{' '}
                    {formatDiagnosticBytes(diagnostics.response_size)}
                  </span>
                )}
              </span>
            }
            mono
          />
        )}

      {isAdminView && log.channel > 0 && (
        <DetailRow
          label={t('Surface Channel')}
          value={
            <span>
              {adminInfo?.surface_channel_name ||
                log.channel_name ||
                `#${log.channel}`}
              {adminInfo?.aggregate_name &&
                adminInfo.aggregate_name !== adminInfo.surface_channel_name && (
                  <span className='text-muted-foreground'>
                    {' '}
                    ({t('Aggregate')}: {adminInfo.aggregate_name})
                  </span>
                )}
            </span>
          }
          mono
        />
      )}

      {isAdminView && (adminInfo?.actual_channel_name || log.channel > 0) && (
        <DetailRow
          label={t('Actual Channel')}
          value={`${adminInfo?.actual_channel_name || log.channel_name || '-'} #${adminInfo?.actual_channel_id || log.channel}`}
          mono
        />
      )}

      {channelChain && isAdminView && (
        <DetailRow label={t('Retry Chain')} value={channelChain} mono />
      )}

      {log.token_name && (
        <DetailRow label={t('Token')} value={logTokenName(log, t)} mono />
      )}

      {(log.group || other?.group) && (
        <DetailRow
          label={t('Group')}
          value={log.group || other?.group || ''}
          mono
        />
      )}

      {showAdminIp && (
        <DetailRow
          label={t('IP Address')}
          value={diagnosticIp}
          mono
          highlight
        />
      )}

      {isAdminView && userAgentHeader && (
        <DetailRow label='user-agent' value={userAgentHeader[1]} mono />
      )}

      <PerformanceTimingPanel
        log={log}
        other={other}
        timing={timing}
        showTiming={showTiming}
        transportLabel={transportLabel}
      />

      {other?.reasoning_effort && (
        <DetailRow
          label={t('Reasoning Effort')}
          value={
            <StatusBadge
              label={other.reasoning_effort}
              variant={reasoningEffortVariant}
              size='sm'
              type='text'
              copyable={false}
              className='font-mono !text-xs leading-normal'
            />
          }
        />
      )}

      {other?.reasoning_mode && (
        <DetailRow
          label={t('Reasoning Mode')}
          value={
            <StatusBadge
              label={other.reasoning_mode}
              variant={
                other.reasoning_mode === 'persistent'
                  ? 'purple'
                  : getReasoningEffortVariant(other.reasoning_mode)
              }
              size='sm'
              type='text'
              copyable={false}
              className='font-mono !text-xs leading-normal'
            />
          }
        />
      )}

      {showAutoEffort && (
        <DetailRow
          label={t('Automatic reasoning effort')}
          value={
            autoEffortApplied ? (
              <span className='flex flex-wrap items-center gap-1.5'>
                {showAutoEffortFrom && autoEffortFrom ? (
                  <span className='flex items-center'>
                    <StatusBadge
                      label={autoEffortFrom}
                      variant={getReasoningEffortVariant(autoEffortFrom)}
                      size='sm'
                      type='text'
                      copyable={false}
                      className='font-mono !text-xs leading-normal'
                    />
                    <span className='text-muted-foreground mx-1'>→</span>
                  </span>
                ) : null}
                <StatusBadge
                  label={autoEffortTo || t('Auto')}
                  variant={
                    autoEffortTo
                      ? getReasoningEffortVariant(autoEffortTo)
                      : 'info'
                  }
                  size='sm'
                  type='text'
                  copyable={false}
                  className={cn(
                    '!text-xs leading-normal',
                    autoEffortTo && 'font-mono'
                  )}
                />
                {autoEffortPolicyLabel ? (
                  <span className='text-muted-foreground'>
                    {t(autoEffortPolicyLabel)}
                    {typeof autoEffort?.iq === 'number'
                      ? ` · IQ ${autoEffort.iq}`
                      : ''}
                  </span>
                ) : null}
              </span>
            ) : (
              <span className='flex flex-wrap items-center gap-1.5'>
                <StatusBadge
                  label={t('Not applied')}
                  variant='warning'
                  size='sm'
                  type='text'
                  copyable={false}
                  className='!text-xs leading-normal'
                />
                {autoEffortSkipLabel ? (
                  <span className='text-muted-foreground'>
                    {t(autoEffortSkipLabel)}
                  </span>
                ) : null}
              </span>
            )
          }
        />
      )}

      {other?.is_system_prompt_overwritten && (
        <DetailRow
          label={t('System Prompt')}
          value={
            <StatusBadge
              label={t('Overwritten')}
              variant='neutral'
              size='sm'
              type='text'
              copyable={false}
              className='font-mono !text-xs leading-normal'
            />
          }
        />
      )}
    </div>
  )
}
