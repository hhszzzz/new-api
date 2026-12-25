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

import {
  CollapsibleDetailSection,
  DetailRow,
} from '@/features/usage-logs/components/dialogs/log-detail-layout'
import { cn } from '@/lib/utils'

import type { PromptAuditEvent } from '../types'
import { PromptAuditTechnicalDetails } from './prompt-audit-technical-details'

export function PromptAuditIdentityPanel(props: {
  event: PromptAuditEvent
  stored: boolean
}) {
  const { t } = useTranslation()
  const { event, stored } = props
  const sectionClassName = 'flex min-w-0 flex-col gap-3'
  const rowGridClassName = 'grid gap-2 sm:grid-cols-2 sm:gap-x-6'

  return (
    <>
      {/* Who sent it, framed as one card; the request context below
        stays flat. */}
      <section
        aria-label={t('Caller')}
        className='bg-background min-w-0 overflow-hidden rounded-xl border'
      >
        <h3 className='border-b px-4 py-3 text-sm font-medium'>
          {t('Caller')}
        </h3>
        <div className='grid min-w-0 gap-3 p-4 sm:grid-cols-2 sm:gap-x-6'>
          <DetailRow label={t('Username')} value={event.username || '—'} />
          <DetailRow label={t('User ID')} value={String(event.user_id)} mono />
          <DetailRow
            label={t('Token')}
            value={event.token_name || String(event.token_id || '—')}
          />
          <DetailRow label={t('Group')} value={event.group || '—'} />
        </div>
      </section>

      {/* The request the verdict is about; the caller card above covers
        who sent it, the disclosures below hold the machine fields. */}
      <div className='bg-background min-w-0 overflow-hidden rounded-xl border'>
        <section
          aria-label={t('Context')}
          className={cn(sectionClassName, 'p-4')}
        >
          <h3 className='text-sm font-medium'>{t('Context')}</h3>
          {/* The requested model and the stage the verdict applies to:
            everything else here is either transport metadata or a
            property of the inspection, and lives further down. */}
          <div className={rowGridClassName}>
            {/* The requested model belongs with the rest of the request,
              not beside the audit model it is easily mistaken for. */}
            <DetailRow label={t('Model')} value={event.model || '—'} />
            <DetailRow
              label={stored ? t('Direction') : t('Audit stage')}
              value={
                event.direction === 'output'
                  ? t('Generated output')
                  : t('Request input')
              }
            />
          </div>
        </section>

        <div className='border-t px-3 py-1'>
          <CollapsibleDetailSection label={t('Client')} variant='plain'>
            <DetailRow label={t('IP')} value={event.ip || '—'} mono />
            <DetailRow
              label={t('User Agent')}
              value={event.user_agent || '—'}
              mono
            />
            <DetailRow label={t('Method')} value={event.method || '—'} mono />
            <DetailRow
              label={t('Request path')}
              value={event.request_path || '—'}
              mono
            />
            <DetailRow label={t('Origin')} value={event.origin || '—'} mono />
            <DetailRow label={t('Referer')} value={event.referer || '—'} mono />
          </CollapsibleDetailSection>
        </div>

        <div className='border-t px-3 py-1'>
          <PromptAuditTechnicalDetails event={event} />
        </div>
      </div>
    </>
  )
}
