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
import { DetailRow } from '@/features/usage-logs/components/dialogs/log-detail-layout'

import { promptAuditDetectorLabel } from '../lib'
import { promptAuditScopeLabel } from '../scopes'
import type { PromptAuditEvent } from '../types'
import { PromptAuditScorePanel } from './prompt-audit-score-panel'

export function PromptAuditResultPanel(props: {
  event: PromptAuditEvent
  stored: boolean
}) {
  const { t } = useTranslation()
  const { event, stored } = props
  const modelAudit = !event.inspection_type || event.inspection_type === 'model'
  const sectionClassName = 'flex min-w-0 flex-col gap-3'
  const rowGridClassName = 'grid gap-2 sm:grid-cols-2 sm:gap-x-6'

  return (
    <section aria-label={t('Result')} className={sectionClassName}>
      <h3 className='text-sm font-medium'>{t('Result')}</h3>
      <div className={rowGridClassName}>
        {/* A stored record never reached a verdict: the outcome row
            below already says so, and an empty action or latency
            would read as an audit that never happened. */}
        {!stored && (
          <DetailRow
            label={t('Actual action')}
            value={event.action || '—'}
            mono
          />
        )}
        {!stored &&
          event.would_action &&
          event.would_action !== event.action && (
            <DetailRow
              label={t('Suggested action')}
              value={event.would_action}
              mono
            />
          )}
        {!stored && event.safety && (
          <DetailRow label={t('Safety')} value={event.safety} />
        )}
        {!stored && event.refusal && (
          <DetailRow label={t('Refusal')} value={event.refusal} mono />
        )}
        {!stored && (
          <DetailRow
            label={t('Text source')}
            value={
              event.matched_scope
                ? promptAuditScopeLabel(event.matched_scope, t)
                : (event.inspected_scopes ?? [])
                    .map((scope) => promptAuditScopeLabel(scope, t))
                    .join(' · ') || '—'
            }
          />
        )}
        {/* Which detector ran, named exactly once: a model audit is
            already named by the model row below it, so only the other
            detectors are called out here. */}
        {!stored &&
          (modelAudit ? (
            <DetailRow
              label={t('Audit model')}
              value={event.endpoint_model || '—'}
              mono
            />
          ) : (
            <DetailRow
              label={t('Inspection method')}
              value={promptAuditDetectorLabel(event.inspection_type, t)}
            />
          ))}
        {/* Only an output has a delivery of its own; a request input
            was delivered by the very fact that it was answered. */}
        {event.direction === 'output' && (
          <DetailRow
            label={t('Delivery status')}
            value={event.delivery_status || '—'}
            mono
          />
        )}
        {!stored && (
          <DetailRow
            label={t('Latency')}
            value={`${event.latency_ms} ms`}
            mono
          />
        )}
        {/* Coverage earns a row only when it is not complete: an input
            audit that continues a previous response, or an output
            audit whose stream never finished, judged part of the
            content. Saying "complete" otherwise is a tautology. */}
        {!event.coverage_complete && (
          <DetailRow label={t('Coverage')} value={t('Incomplete')} />
        )}
      </div>
      {event.content_state === 'archived' ||
      event.content_state === 'missing' ? (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Body unavailable locally. Import the corresponding day package to view it.'
          )}
        </p>
      ) : null}
      {event.legacy_content && (
        <p className='text-muted-foreground text-sm'>
          {t(
            'Historical mixed snapshot preserved. Only a reliably identified reply is displayed.'
          )}
        </p>
      )}
      {!stored &&
        (event.categories.length > 0 ||
          event.unknown_categories.length > 0) && (
          <div className='flex flex-wrap gap-1.5'>
            {event.categories.map((category) => (
              <Badge key={category} variant='outline'>
                {t(category)}
              </Badge>
            ))}
            {event.unknown_categories.map((categoryHash) => (
              <Badge key={categoryHash} variant='warning'>
                {t('Unknown')}: {categoryHash}
              </Badge>
            ))}
          </div>
        )}
      {/* Only a TypeSafe node returns probabilities, so a label-based
          verdict shows nothing here rather than an empty section. */}
      {!stored && <PromptAuditScorePanel scores={event.scores} />}
      {!stored && event.review_status && (
        <div className='border-border/60 border-t pt-3 text-xs'>
          <p className='font-medium'>{t('Gray-area review')}</p>
          <p className='text-muted-foreground mt-1'>
            {event.review_status} · {event.review_decision || '—'} ·{' '}
            {event.reviewer_endpoint_id || '—'}
          </p>
          {event.review_reason && <p className='mt-2'>{event.review_reason}</p>}
        </div>
      )}
    </section>
  )
}
