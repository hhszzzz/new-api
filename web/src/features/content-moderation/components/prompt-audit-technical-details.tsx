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

import { CopyButton } from '@/components/copy-button'
import {
  CollapsibleDetailSection,
  DetailRow,
} from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { formatTimestampToDate } from '@/lib/format'

import { getPromptAuditProtocolName } from '../lib'
import type { PromptAuditEvent } from '../types'

export function PromptAuditTechnicalDetails(props: {
  event: PromptAuditEvent
}) {
  const { t } = useTranslation()
  const event = props.event

  return (
    <CollapsibleDetailSection label={t('Technical details')} variant='plain'>
      <DetailRow label={t('Prompt hash')} value={event.prompt_hash} mono />
      {/* The identifiers this record and its logs are looked up by.
          They are kept together here rather than in the header,
          which repeats the record in a second vocabulary without
          telling the reader what either id is. */}
      <DetailRow
        label={t('Record ID')}
        value={
          <span className='inline-flex min-w-0 items-center gap-1'>
            <span className='min-w-0 break-all'>{event.id}</span>
            <CopyButton
              value={String(event.id)}
              size='sm'
              className='size-6'
              tooltip={`${t('Copy')} · ${t('Record ID')}`}
            />
          </span>
        }
        mono
      />
      <DetailRow
        label={t('Request ID')}
        value={
          <span className='inline-flex min-w-0 items-center gap-1'>
            <span className='min-w-0 break-all'>{event.request_id || '—'}</span>
            {event.request_id && (
              <CopyButton
                value={event.request_id}
                size='sm'
                className='size-6'
                tooltip={`${t('Copy')} · ${t('Request ID')}`}
              />
            )}
          </span>
        }
        mono
      />
      {/* Two audit nodes can share a model, so the configured node
          is recorded next to its model rather than replaced by it. */}
      <DetailRow label={t('Endpoint')} value={event.endpoint_id || '—'} mono />
      {/* The wire protocol and the delivery outcome are transport
          facts: they explain a failure, they do not change the
          verdict, so they stay with the rest of the mechanics. */}
      <DetailRow
        label={t('Protocol')}
        value={t(getPromptAuditProtocolName(event.protocol)) || '—'}
        mono
      />
      <DetailRow label={t('Mode')} value={event.execution_mode} mono />
      <DetailRow
        label={t('Config version')}
        value={event.config_version || '—'}
        mono
      />
      <DetailRow
        label={t('Delivery status')}
        value={event.delivery_status || '—'}
        mono
      />
      {event.inspection_type === 'wordlist' && (
        <>
          <DetailRow
            label={t('Sensitive word source')}
            value={
              event.wordlist_id === 'manual'
                ? t('Custom sensitive words')
                : event.wordlist_name || '—'
            }
          />
          <DetailRow
            label={t('Sensitive word source version')}
            value={event.wordlist_version?.slice(0, 12) || '—'}
            mono
          />
        </>
      )}
      <DetailRow
        label={t('Attempts')}
        value={`${event.attempts}/${event.max_attempts}`}
        mono
      />
      <DetailRow
        label={t('Prompt length')}
        value={String(event.prompt_length)}
        mono
      />
      <DetailRow
        label={t('Segments')}
        value={String(event.segment_count)}
        mono
      />
      <DetailRow label={t('Chunks')} value={String(event.chunk_count)} mono />
      <DetailRow
        label={t('Completed at')}
        value={formatTimestampToDate(event.completed_at)}
        mono
      />
      <DetailRow label={t('Error code')} value={event.error_code || '—'} mono />
    </CollapsibleDetailSection>
  )
}
