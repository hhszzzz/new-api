import { AlertTriangle } from 'lucide-react'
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

import { formatLogQuota } from '@/lib/format'
import { translateServerText } from '@/lib/server-error-message'

import type { UsageLog } from '../../data/schema'
import type { LogOtherData } from '../../types'
import { PluginAuthorLink } from '../plugin-author-link'
import { RequestPluginAdminSteps } from '../request-plugin-record'
import { DetailRow, DetailSection } from './log-detail-layout'

type Props = {
  log: UsageLog
  other: LogOtherData | null
  isAdminView: boolean
  isRoot: boolean
  isViolation: boolean
  isRefund: boolean
}

function quotaSaturationKindLabel(
  kind: 'overflow' | 'underflow' | 'nan',
  t: (key: string) => string
): string {
  if (kind === 'overflow') return t('Overflow')
  if (kind === 'underflow') return t('Underflow')
  return t('Invalid (NaN)')
}

export function PluginExecutionDiagnosticsPanel(props: Props) {
  const { t } = useTranslation()
  const { log, other, isAdminView, isRoot, isViolation, isRefund } = props
  const adminInfo = other?.admin_info
  return (
    <>
      {/* Quota saturation marker (admin only) */}
      {isAdminView && other?.admin_info?.quota_saturation && (
        <DetailSection
          icon={<AlertTriangle className='size-3.5' aria-hidden='true' />}
          label={t('Quota clamped')}
          variant='danger'
        >
          <p className='mb-1 text-xs wrap-break-word'>
            {t('Quota saturation protection triggered')}
          </p>
          <DetailRow
            label={t('Kind')}
            value={quotaSaturationKindLabel(
              other.admin_info.quota_saturation.kind,
              t
            )}
          />
          <DetailRow
            label={t('Original value')}
            value={String(other.admin_info.quota_saturation.original)}
            mono
          />
          <DetailRow
            label={t('Clamped to')}
            value={String(other.admin_info.quota_saturation.clamped)}
            mono
          />
          <DetailRow
            label={t('Operation')}
            value={other.admin_info.quota_saturation.op}
            mono
          />
        </DetailSection>
      )}

      {/* Reject reason (admin only) */}
      {isAdminView && adminInfo?.reject_reason && (
        <DetailSection
          icon={<AlertTriangle className='size-3.5' aria-hidden='true' />}
          label={t('Reject Reason')}
          variant='danger'
        >
          <p className='text-xs wrap-break-word'>{adminInfo.reject_reason}</p>
        </DetailSection>
      )}

      {/* Violation fee info */}
      {isViolation && other && (
        <DetailSection
          icon={<AlertTriangle className='size-3.5' aria-hidden='true' />}
          label={t('Violation Fee')}
          variant='danger'
        >
          {other.violation_fee_code && (
            <DetailRow
              label={t('Violation Code')}
              value={other.violation_fee_code}
              mono
            />
          )}
          {other.violation_fee_marker && (
            <DetailRow
              label={t('Violation Marker')}
              value={other.violation_fee_marker}
            />
          )}
          <DetailRow
            label={t('Fee Amount')}
            value={formatLogQuota(other.fee_quota ?? log.quota)}
            mono
          />
        </DetailSection>
      )}

      {/* Refund details (type=6) */}
      {isRefund && other && (other.task_id || other.reason) && (
        <DetailSection label={t('Refund Details')}>
          {other.task_id && (
            <DetailRow label={t('Task ID')} value={other.task_id} mono />
          )}
          {other.reason && (
            <DetailRow
              label={t('Reason')}
              value={translateServerText(t, other.reason)}
            />
          )}
        </DetailSection>
      )}

      {isAdminView && adminInfo?.task_plugin ? (
        <DetailSection label={t('Task Plugin')}>
          <DetailRow
            label={t('Plugin key')}
            value={adminInfo.task_plugin.key}
            mono
          />
          <DetailRow label={t('Name')} value={adminInfo.task_plugin.name} />
          {adminInfo.task_plugin.version ? (
            <DetailRow
              label={t('Version')}
              value={adminInfo.task_plugin.version}
              mono
            />
          ) : null}
          {adminInfo.task_plugin.author ? (
            <DetailRow
              label={t('Plugin author')}
              value={
                <PluginAuthorLink
                  author={adminInfo.task_plugin.author}
                  showUrl
                />
              }
            />
          ) : null}
        </DetailSection>
      ) : null}

      {isAdminView && adminInfo?.request_plugins?.length ? (
        <DetailSection label={t('Request processing steps')}>
          <RequestPluginAdminSteps steps={adminInfo.request_plugins} />
        </DetailSection>
      ) : null}

      {isRoot && other?.root_info ? (
        <DetailSection label={t('Root Diagnostics')}>
          {other.root_info.task_plugin ? (
            <>
              <DetailRow
                label={t('API Version')}
                value={String(other.root_info.task_plugin.api_version)}
                mono
              />
              <DetailRow
                label={t('Plugin Generation')}
                value={String(other.root_info.task_plugin.generation)}
                mono
              />
            </>
          ) : null}
          {other.root_info.upstream_task_id ? (
            <DetailRow
              label={t('Upstream Task ID')}
              value={other.root_info.upstream_task_id}
              mono
            />
          ) : null}
          {other.root_info.node_name ? (
            <DetailRow
              label={t('Node Name')}
              value={other.root_info.node_name}
              mono
            />
          ) : null}
        </DetailSection>
      ) : null}
    </>
  )
}
