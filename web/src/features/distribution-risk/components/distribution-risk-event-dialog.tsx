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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { formatTimestampToDate } from '@/lib/format'

import { getDistributionRiskEvent, reviewDistributionRiskEvent } from '../api'
import { distributionRiskTokenLabel } from '../lib/format'
import type { DistributionRiskEvent, DistributionRiskEvidence, DistributionRiskFalsePositiveAction, DistributionRiskReviewRequest } from '../types'

type Props = {
  eventID: number | null
  canManage: boolean
  onOpenChange: (open: boolean) => void
  onReviewed: () => void
}

export function DistributionRiskEventDialog(props: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [reason, setReason] = useState('')
  const [pendingDecision, setPendingDecision] = useState<
    'confirmed' | 'false_positive' | null
  >(null)
  const [falsePositiveAction, setFalsePositiveAction] = useState<DistributionRiskFalsePositiveAction>('release_only')
  const [exemptDays, setExemptDays] = useState(7)
  const detailQuery = useQuery({
    queryKey: ['distribution-risk', 'event', props.eventID],
    queryFn: () => getDistributionRiskEvent(props.eventID as number),
    enabled: props.eventID !== null,
  })
  const reviewMutation = useMutation({
    mutationFn: (request: DistributionRiskReviewRequest) =>
      reviewDistributionRiskEvent(props.eventID as number, request),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['distribution-risk'] })
      toast.success(t('Distribution risk event reviewed'))
      setPendingDecision(null)
      setReason('')
      props.onOpenChange(false)
      props.onReviewed()
    },
    onError: (error) => toast.error(error.message || t('Review failed')),
  })
  const event = detailQuery.data
  const isOpen = props.eventID !== null
  const canReview = props.canManage && event?.status === 'pending'
  const evidence: DistributionRiskEvidence = {
    ...event?.evidence,
    ips: event?.evidence?.ips ?? [],
    user_agents: event?.evidence?.user_agents ?? [],
    session_hashes: event?.evidence?.session_hashes ?? [],
    truncated: event?.evidence?.truncated,
    sample_limit: event?.evidence?.sample_limit,
    token_ids_truncated: event?.evidence?.token_ids_truncated,
  }
  const hasEvidence = Boolean(
    evidence.ips?.length ||
    evidence.user_agents?.length ||
    evidence.session_hashes?.length ||
    evidence.ip_prefixes?.length ||
    evidence.client_families?.length ||
    evidence.models?.length ||
    evidence.active_hours?.length
  )
  let confirmDescription = t('Release the hold for this event only.')
  let confirmLabel = t('Release hold')
  if (pendingDecision === 'confirmed') {
    confirmDescription = t('All listed contributing tokens will be disabled.')
    confirmLabel = t('Disable contributing tokens')
  } else if (falsePositiveAction === 'exempt_temp') {
    confirmDescription = t('Release the hold and exempt this user for {{days}} days.', { days: exemptDays })
    confirmLabel = t('Release and exempt temporarily')
  } else if (falsePositiveAction === 'exempt_permanent') {
    confirmDescription = t('Release the hold and add this user to the permanent whitelist.')
    confirmLabel = t('Add to permanent whitelist')
  }

  return (
    <>
      <Dialog
        open={isOpen}
        onOpenChange={(open) => {
          if (!open) {
            setReason('')
            setPendingDecision(null)
          }
          props.onOpenChange(open)
        }}
      >
        <DialogContent className='sm:max-w-3xl'>
          <DialogHeader>
            <DialogTitle>{t('Risk event')}</DialogTitle>
            {canReview && (
              <DialogDescription>
                {t(
                  'Review the evidence and record a reason for your decision.'
                )}
              </DialogDescription>
            )}
          </DialogHeader>
          {detailQuery.isLoading && (
            <p className='text-muted-foreground py-6 text-sm'>
              {t('Loading...')}
            </p>
          )}
          {detailQuery.isError && (
            <div
              role='alert'
              className='text-destructive flex flex-wrap items-center justify-between gap-3 py-6 text-sm'
            >
              <span>
                {detailQuery.error.message || t('Failed to load event details')}
              </span>
              <Button
                size='sm'
                variant='outline'
                onClick={() => void detailQuery.refetch()}
              >
                {t('Retry')}
              </Button>
            </div>
          )}
          {!detailQuery.isLoading && !detailQuery.isError && event && (
            <EventDetail
              event={event}
              evidence={evidence}
              hasEvidence={hasEvidence}
              canReview={canReview}
              reason={reason}
              onReasonChange={setReason}
              onDecision={setPendingDecision}
              isReviewing={reviewMutation.isPending}
              falsePositiveAction={falsePositiveAction}
              onFalsePositiveActionChange={setFalsePositiveAction}
              exemptDays={exemptDays}
              onExemptDaysChange={setExemptDays}
            />
          )}
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        open={pendingDecision !== null}
        onOpenChange={(open) => {
          if (!open) setPendingDecision(null)
        }}
        title={
          pendingDecision === 'confirmed'
            ? t('Confirm distribution violation')
            : t('Release this event')
        }
        desc={confirmDescription}
        destructive={pendingDecision === 'confirmed'}
        disabled={
          !reason.trim() ||
          reviewMutation.isPending ||
          (pendingDecision === 'false_positive' && falsePositiveAction === 'exempt_temp' && (!Number.isInteger(exemptDays) || exemptDays < 1 || exemptDays > 3650))
        }
        isLoading={reviewMutation.isPending}
        confirmText={confirmLabel}
        handleConfirm={() => {
          if (pendingDecision) {
            void reviewMutation.mutate({
              decision: pendingDecision,
              reason: reason.trim(),
              ...(pendingDecision === 'false_positive' ? {
                false_positive_action: falsePositiveAction,
                ...(falsePositiveAction === 'exempt_temp' ? { exempt_days: exemptDays } : {}),
              } : {}),
            })
          }
        }}
      />
    </>
  )
}

function EventDetail(props: {
  event: DistributionRiskEvent
  evidence: DistributionRiskEvidence
  hasEvidence: boolean
  canReview: boolean
  reason: string
  onReasonChange: (reason: string) => void
  onDecision: (decision: 'confirmed' | 'false_positive') => void
  isReviewing: boolean
  falsePositiveAction: DistributionRiskFalsePositiveAction
  onFalsePositiveActionChange: (action: DistributionRiskFalsePositiveAction) => void
  exemptDays: number
  onExemptDaysChange: (days: number) => void
}) {
  const { t } = useTranslation()
  const event = props.event

  return (
    <div className='max-h-[70dvh] space-y-5 overflow-y-auto pr-1'>
      <div className='grid grid-cols-2 gap-x-4 gap-y-2 text-sm sm:grid-cols-4'>
        <Fact label={t('Username')} value={event.username || '—'} />
        <Fact
          label={t('User ID')}
          value={String(event.user_id)}
          copyValue={String(event.user_id)}
          copyLabel={t('Copy {{field}}', { field: t('User ID') })}
        />
        <Fact
          label={t('Risk')}
          value={`${event.score} (${t(event.level === 'high' ? 'High' : 'Medium')})`}
        />
        <Fact
          label={t('Observed at')}
          value={formatTimestampToDate(event.created_at)}
        />
        <Fact
          label={t('Token')}
          value={
            event.tokens
              .map((token) => distributionRiskTokenLabel(token, true))
              .join(', ') || '-'
          }
          copyValue={event.tokens
            .map((token) => distributionRiskTokenLabel(token, true))
            .join(', ')}
          copyLabel={t('Copy {{field}}', { field: t('Token') })}
        />
        <Fact label={t('Status')} value={statusLabel(event.status, t)} />
        {event.reviewed_at > 0 && (
          <Fact
            label={t('Reviewed at')}
            value={formatTimestampToDate(event.reviewed_at)}
          />
        )}
        {event.reviewer_id > 0 && (
          <Fact
            label={t('Reviewer ID')}
            value={String(event.reviewer_id)}
            copyValue={String(event.reviewer_id)}
            copyLabel={t('Copy {{field}}', { field: t('Reviewer ID') })}
          />
        )}
      </div>

      <section className='space-y-2'>
        <h3 className='text-sm font-semibold'>{t('Signal scores')}</h3>
        <div className='flex flex-wrap gap-2'>
          {Object.entries(event.category_scores ?? {}).map(
            ([category, score]) => (
              <Badge
                key={category}
                variant={score >= 30 ? 'warning' : 'outline'}
              >
                {t(categoryLabel(category))} {score}
              </Badge>
            )
          )}
        </div>
      </section>

      <section className='space-y-2'>
        <h3 className='text-sm font-semibold'>{t('Matched rules')}</h3>
        {event.rule_hits?.length ? (
          <ul className='divide-y rounded-md border'>
            {event.rule_hits.map((hit) => (
              <li key={hit.rule} className='space-y-1 px-3 py-2 text-sm'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <span className='font-medium'>{hit.label || hit.rule}</span>
                  <Badge variant='outline'>{t(categoryLabel(hit.category))}</Badge>
                </div>
                <p className='text-muted-foreground'>{t('Measured {{value}} against threshold {{threshold}} · +{{score}} points', { value: hit.value, threshold: hit.threshold, score: hit.score })}</p>
                {hit.detail && <p className='text-muted-foreground'>{hit.detail}</p>}
              </li>
            ))}
          </ul>
        ) : <p className='text-muted-foreground text-sm'>{t('Rule details are unavailable for this historical event.')}</p>}
      </section>

      <section className='space-y-3'>
        <h3 className='text-sm font-semibold'>{t('Client evidence')}</h3>
        {props.evidence.truncated && (
          <p className='text-muted-foreground text-sm' role='note'>
            {t(
              'This event shows a sample of up to {{count}} values per evidence type.',
              {
                count: props.evidence.sample_limit ?? 100,
              }
            )}
          </p>
        )}
        {props.evidence.token_ids_truncated && (
          <p className='text-muted-foreground text-sm' role='note'>
            {t(
              'Additional contributing tokens were omitted after the storage limit was reached.'
            )}
          </p>
        )}
        {props.hasEvidence ? (
          <div className='grid gap-4 sm:grid-cols-2'>
            <EvidenceList
              title={t('IP addresses')}
              values={props.evidence.ips ?? []}
            />
            <EvidenceList
              title={t('User agents')}
              values={props.evidence.user_agents ?? []}
            />
            <EvidenceList title={t('Normalized IP prefixes')} values={props.evidence.ip_prefixes ?? []} />
            <EvidenceList title={t('Client families')} values={props.evidence.client_families ?? []} />
            <EvidenceList title={t('Models')} values={props.evidence.models ?? []} />
            <EvidenceList title={t('24-hour active hours')} values={(props.evidence.active_hours ?? []).map(String)} />
            <EvidenceList
              title={t('Hashed session IDs')}
              values={props.evidence.session_hashes ?? []}
            />
          </div>
        ) : (
          <p className='text-muted-foreground text-sm'>
            {t('Detailed evidence has expired after 30 days.')}
          </p>
        )}
      </section>

      {event.review_reason && (
        <Fact label={t('Review reason')} value={event.review_reason} />
      )}

      {props.canReview && (
        <section className='space-y-3 border-t pt-4'>
          <Field className='gap-1.5'>
            <FieldLabel htmlFor='distribution-risk-review-reason'>
              {t('Review reason')}
            </FieldLabel>
            <Textarea
              id='distribution-risk-review-reason'
              maxLength={512}
              value={props.reason}
              onChange={(change) => props.onReasonChange(change.target.value)}
              placeholder={t('Record why you made this decision')}
            />
          </Field>
          <div className='flex flex-wrap justify-end gap-2'>
            <Button
              variant='outline'
              disabled={!props.reason.trim() || props.isReviewing}
              onClick={() => props.onDecision('false_positive')}
            >
              {t('False positive')}
            </Button>
            <Button
              variant='destructive'
              disabled={!props.reason.trim() || props.isReviewing}
              onClick={() => props.onDecision('confirmed')}
            >
              {t('Confirm violation')}
            </Button>
          </div>
          <div className='space-y-2 rounded-md border p-3'>
            <h4 className='text-sm font-medium'>{t('False-positive follow-up')}</h4>
            <div className='grid gap-2 sm:grid-cols-3' role='group' aria-label={t('False-positive follow-up')}>
              {([
                ['release_only', 'Release this event only'],
                ['exempt_temp', 'Temporary whitelist'],
                ['exempt_permanent', 'Permanent whitelist'],
              ] as const).map(([action, label]) => (
                <Button key={action} type='button' size='sm' variant={props.falsePositiveAction === action ? 'default' : 'outline'} aria-pressed={props.falsePositiveAction === action} onClick={() => props.onFalsePositiveActionChange(action)}>{t(label)}</Button>
              ))}
            </div>
            {props.falsePositiveAction === 'exempt_temp' && (
              <Field className='max-w-48 gap-1.5'>
                <FieldLabel htmlFor='distribution-risk-exempt-days'>{t('Exemption duration (days)')}</FieldLabel>
                <Input id='distribution-risk-exempt-days' type='number' min='1' max='3650' value={props.exemptDays} onChange={(change) => props.onExemptDaysChange(Number(change.target.value))} />
              </Field>
            )}
          </div>
        </section>
      )}
    </div>
  )
}

function Fact(props: {
  label: string
  value: ReactNode
  copyValue?: string
  copyLabel?: string
}) {
  return (
    <div className='min-w-0 space-y-0.5'>
      <p className='text-muted-foreground text-xs'>{props.label}</p>
      <div className='flex min-w-0 items-start gap-1'>
        <p className='min-w-0 flex-1 text-sm font-medium break-words'>
          {props.value}
        </p>
        {props.copyValue && (
          <CopyButton
            value={props.copyValue}
            className='size-5'
            iconClassName='size-3'
            tooltip={props.copyLabel ?? props.label}
            aria-label={props.copyLabel ?? props.label}
          />
        )}
      </div>
    </div>
  )
}

function EvidenceList(props: { title: string; values: string[] }) {
  const { t } = useTranslation()
  const copyLabel = t('Copy {{field}}', { field: props.title })

  return (
    <div className='min-w-0 space-y-1'>
      <div className='flex items-center justify-between gap-2'>
        <h4 className='text-muted-foreground text-xs font-medium'>
          {props.title} ({props.values.length})
        </h4>
        {props.values.length > 0 && (
          <CopyButton
            value={props.values.join('\n')}
            className='size-6 p-1'
            tooltip={copyLabel}
            aria-label={copyLabel}
          />
        )}
      </div>
      <ul className='max-h-36 space-y-1 overflow-y-auto rounded-md border p-2 font-mono text-xs'>
        {props.values.map((value) => (
          <li className='break-all' key={value}>
            {value}
          </li>
        ))}
      </ul>
    </div>
  )
}

function statusLabel(
  status: DistributionRiskEvent['status'],
  t: (key: string) => string
) {
  if (status === 'false_positive') return t('False positive')
  if (status === 'confirmed') return t('Confirmed')
  return t('Pending')
}

function categoryLabel(category: string) {
  switch (category) {
    case 'network':
      return 'Network'
    case 'client':
      return 'Client'
    case 'session':
      return 'Session'
    default:
      return 'Activity'
  }
}
