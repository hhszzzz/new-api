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
import { ExternalLink, RefreshCw, Trash2 } from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button, buttonVariants } from '@/components/ui/button'
import { Sheet, SheetContent, SheetFooter } from '@/components/ui/sheet'
import { Textarea } from '@/components/ui/textarea'
import { cn } from '@/lib/utils'

import { getPromptAudit, retryPromptAudit, reviewPromptAudit } from '../api'
import { promptAuditOutcome, promptAuditBodyText } from '../lib'
import type { PromptAuditEvent } from '../types'
import { PromptAuditDetailHeader } from './prompt-audit-detail-header'
import { PromptAuditIdentityPanel } from './prompt-audit-identity-panel'
import { PromptAuditResultPanel } from './prompt-audit-result-panel'
import { PromptAuditStageViewer } from './prompt-audit-stage-viewer'

type PromptAuditDetailSheetProps = {
  eventID: number | null
  canViewFullPrompt: boolean
  canManage: boolean
  canDelete: boolean
  onOpenChange: (open: boolean) => void
  onDelete: (event: PromptAuditEvent) => void
}

const sectionClassName = 'flex min-w-0 flex-col gap-3'

export function PromptAuditDetailSheet({
  eventID,
  canViewFullPrompt,
  canManage,
  canDelete,
  onOpenChange,
  onDelete,
}: PromptAuditDetailSheetProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [reviewReason, setReviewReason] = useState('')
  const [expandedStages, setExpandedStages] = useState<{
    eventID: number | null
    context: boolean
    body: boolean
    request: boolean
  }>({ eventID: null, context: false, body: false, request: false })
  const contextOpen =
    expandedStages.eventID === eventID && expandedStages.context
  const setContextOpen = (open: boolean) => {
    setExpandedStages((current) => {
      if (current.eventID !== eventID) {
        return {
          eventID,
          context: open,
          body: event?.direction === 'output',
          request: false,
        }
      }
      return { ...current, context: open }
    })
  }
  const setBodyOpen = (open: boolean) => {
    setExpandedStages((current) => {
      if (current.eventID !== eventID) {
        return { eventID, context: false, body: open, request: false }
      }
      return { ...current, body: open }
    })
  }
  const requestOpen =
    expandedStages.eventID === eventID && expandedStages.request
  const setRequestOpen = (open: boolean) => {
    setExpandedStages((current) => {
      if (current.eventID !== eventID) {
        return {
          eventID,
          context: false,
          body: event?.direction === 'output',
          request: open,
        }
      }
      return { ...current, request: open }
    })
  }
  const detailQuery = useQuery({
    queryKey: ['prompt-audit', 'event', eventID],
    enabled: eventID !== null,
    gcTime: 0,
    queryFn: async () => {
      const result = await getPromptAudit(eventID ?? 0, 'metadata')
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load audit details'))
      }
      return result.data
    },
  })
  const metadataEvent = detailQuery.data
  const refetchDetail = detailQuery.refetch
  let userStage: 'user' | 'context' | 'output' = 'user'
  if (metadataEvent?.direction === 'output') {
    userStage = 'output'
  } else if (
    metadataEvent?.request_kind &&
    metadataEvent.request_kind !== 'prompt' &&
    metadataEvent.request_kind !== 'step'
  ) {
    userStage = 'context'
  }
  const contentQuery = useQuery({
    queryKey: ['prompt-audit', 'event', eventID, userStage],
    enabled:
      eventID !== null &&
      !!metadataEvent &&
      canViewFullPrompt &&
      metadataEvent.content_state !== 'cold_archived',
    gcTime: 0,
    refetchInterval: (query) => {
      const content = query.state.data
      const contentPending =
        (content?.status === 'stored' || content?.status === 'done') &&
        content.content_state === 'missing' &&
        content.raw_request_body_available
      return contentPending && query.state.dataUpdateCount < 30 ? 2000 : false
    },
    queryFn: async () => {
      const result = await getPromptAudit(eventID ?? 0, userStage)
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load audit details'))
      }
      return result.data
    },
  })
  useEffect(() => {
    if (
      metadataEvent?.content_state === 'missing' &&
      contentQuery.data?.content_state &&
      contentQuery.data.content_state !== 'missing'
    ) {
      void refetchDetail()
    }
  }, [
    contentQuery.data?.content_state,
    metadataEvent?.content_state,
    refetchDetail,
  ])
  // Content reads resolve staging and cold packs, while metadata-only reads
  // cannot. Keep the resolved state and preview authoritative in the sheet.
  const event = canViewFullPrompt
    ? (contentQuery.data ?? metadataEvent)
    : metadataEvent
  const coldArchived = event?.content_state === 'cold_archived'
  const bodyOpen =
    expandedStages.eventID === eventID
      ? expandedStages.body
      : event?.direction === 'output'
  const contextQuery = useQuery({
    queryKey: ['prompt-audit', 'event', eventID, 'context'],
    enabled:
      eventID !== null &&
      !!event &&
      canViewFullPrompt &&
      contextOpen &&
      event.direction !== 'output' &&
      event.content_state !== 'cold_archived',
    gcTime: 0,
    queryFn: async () => {
      const result = await getPromptAudit(eventID ?? 0, 'context')
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load audit details'))
      }
      return result.data
    },
  })
  const bodyQuery = useQuery({
    queryKey: ['prompt-audit', 'event', eventID, 'body'],
    enabled:
      eventID !== null &&
      !!event &&
      canViewFullPrompt &&
      bodyOpen &&
      event.content_state !== 'cold_archived',
    gcTime: 0,
    queryFn: async () => {
      const result = await getPromptAudit(eventID ?? 0, 'body')
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load audit details'))
      }
      return result.data
    },
  })
  const requestQuery = useQuery({
    queryKey: ['prompt-audit', 'event', eventID, 'request'],
    enabled:
      eventID !== null &&
      !!event?.raw_request_body_available &&
      canViewFullPrompt &&
      requestOpen &&
      event.content_state !== 'cold_archived',
    gcTime: 0,
    queryFn: async () => {
      const result = await getPromptAudit(eventID ?? 0, 'request')
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load audit details'))
      }
      return result.data
    },
  })
  const retryMutation = useMutation({
    mutationFn: async (id: number) => {
      const result = await retryPromptAudit(id)
      if (!result.success) {
        throw new Error(result.message || t('Failed to retry audit task'))
      }
    },
    onSuccess: async () => {
      toast.success(t('Audit task queued for retry'))
      await queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
    },
    onError: (error) => toast.error(error.message),
  })
  const reviewMutation = useMutation({
    mutationFn: (status: 'false_positive' | 'confirmed_violation') =>
      reviewPromptAudit(eventID ?? 0, status, reviewReason),
    onSuccess: async () => {
      toast.success(t('Audit review saved'))
      await queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
    },
    onError: (error) => toast.error(error.message),
  })

  const outcome = promptAuditOutcome({
    status: event?.status ?? '',
    decision: event?.decision ?? '',
  })
  const stored = event?.status === 'stored'
  let bodyDescription = t(
    'This is the whole request as sent, while Inspected content lists only the parts the audit submitted.'
  )
  if (stored) {
    bodyDescription = t(
      'This is the retained full text, shown without source separation.'
    )
  }
  if (event?.direction === 'output') {
    bodyDescription = t(
      'The output body contains the complete model reply. The original request body is available below.'
    )
  }
  const prompt = canViewFullPrompt
    ? promptAuditBodyText(bodyQuery.data)
    : (event?.redacted_preview ?? '')
  // An input the audit rejected never reached upstream, and the audit
  // deliberately writes neither a consume log nor an error log for it, so both
  // related-log links would lead to an empty page. Generated output is judged
  // after upstream already produced and billed it, so its logs exist whatever
  // the verdict.
  const hasRelatedLogs =
    event?.direction === 'output' ||
    (event?.action !== 'block' && event?.action !== 'unavailable')

  return (
    <Sheet
      open={eventID !== null}
      onOpenChange={(open) => {
        if (!open) onOpenChange(false)
      }}
    >
      <SheetContent className='w-full gap-0 sm:max-w-2xl xl:max-w-3xl'>
        <PromptAuditDetailHeader event={event} outcome={outcome} />

        <div className='bg-muted/20 min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain'>
          {detailQuery.isLoading && (
            <LoadingState message={t('Loading audit details...')} />
          )}
          {detailQuery.isError && (
            <ErrorState
              description={detailQuery.error.message}
              onRetry={() => void detailQuery.refetch()}
            />
          )}
          {event && (
            <div className='flex min-w-0 flex-col gap-5 p-4 sm:p-6'>
              {/* What the audit concluded and why; the rest is evidence. */}
              <PromptAuditResultPanel event={event} stored={stored} />

              {coldArchived ? (
                <section
                  aria-label={t('Cold storage')}
                  className='border-border/60 bg-muted/20 rounded-xl border p-4'
                >
                  <h3 className='text-sm font-medium'>{t('Cold storage')}</h3>
                  <p className='text-muted-foreground mt-2 text-sm'>
                    {t(
                      'This content is in cold storage. Decrypt the corresponding training pack from Baidu Netdisk to view it.'
                    )}
                  </p>
                  {event.corpus_pack && (
                    <p className='mt-2 font-mono text-xs [overflow-wrap:anywhere]'>
                      {t('Training pack')}: {event.corpus_pack}
                    </p>
                  )}
                </section>
              ) : (
                <PromptAuditStageViewer
                  eventID={eventID ?? 0}
                  event={event}
                  canViewFullPrompt={canViewFullPrompt}
                  stored={stored}
                  userStage={userStage}
                  contentQuery={contentQuery}
                  contextQuery={contextQuery}
                  bodyQuery={bodyQuery}
                  requestQuery={requestQuery}
                  contextOpen={contextOpen}
                  bodyOpen={bodyOpen}
                  requestOpen={requestOpen}
                  setContextOpen={setContextOpen}
                  setBodyOpen={setBodyOpen}
                  setRequestOpen={setRequestOpen}
                  bodyDescription={bodyDescription}
                  prompt={prompt}
                  onRefresh={() => {
                    void detailQuery.refetch()
                    void contentQuery.refetch()
                  }}
                />
              )}

              <PromptAuditIdentityPanel event={event} stored={stored} />

              {canManage &&
                (event.status === 'done' || event.status === 'failed') && (
                  <section
                    aria-label={t('Administrator review')}
                    className={sectionClassName}
                  >
                    <h3 className='text-sm font-medium'>
                      {t('Administrator review')}
                    </h3>
                    <Textarea
                      value={reviewReason}
                      maxLength={512}
                      placeholder={t('Optional review reason')}
                      onChange={(change) =>
                        setReviewReason(change.target.value)
                      }
                    />
                    <div className='flex flex-wrap gap-2'>
                      <Button
                        size='sm'
                        variant='outline'
                        disabled={reviewMutation.isPending}
                        onClick={() => reviewMutation.mutate('false_positive')}
                      >
                        {t('Mark false positive')}
                      </Button>
                      <Button
                        size='sm'
                        variant='destructive'
                        disabled={reviewMutation.isPending}
                        onClick={() =>
                          reviewMutation.mutate('confirmed_violation')
                        }
                      >
                        {t('Confirm violation')}
                      </Button>
                    </div>
                    {event.human_review && (
                      <p className='text-muted-foreground text-xs'>
                        {t('Current review')}: {event.human_review}
                        {event.human_review_reason
                          ? ` · ${event.human_review_reason}`
                          : ''}
                      </p>
                    )}
                  </section>
                )}

              {event.request_id && hasRelatedLogs && (
                <div className='flex flex-wrap gap-2'>
                  <a
                    href={`/usage-logs/common?requestId=${encodeURIComponent(event.request_id)}`}
                    className={cn(
                      buttonVariants({ variant: 'outline', size: 'sm' })
                    )}
                  >
                    {t('Related usage logs')}
                    <ExternalLink />
                  </a>
                  <a
                    href={`/usage-logs/common?type=5&requestId=${encodeURIComponent(event.request_id)}`}
                    className={cn(
                      buttonVariants({ variant: 'outline', size: 'sm' })
                    )}
                  >
                    {t('Related error logs')}
                    <ExternalLink />
                  </a>
                </div>
              )}
            </div>
          )}
        </div>

        {event && (canManage || canDelete) && (
          <SheetFooter className='flex-row justify-end border-t'>
            {canManage && event.status === 'failed' && (
              <Button
                variant='outline'
                disabled={
                  retryMutation.isPending ||
                  event.content_state === 'cold_archived' ||
                  event.content_state === 'missing' ||
                  event.scan_payload_truncated ||
                  (!event.scan_payload &&
                    (event.full_prompt_truncated ||
                      !event.full_prompt_available))
                }
                onClick={() => retryMutation.mutate(event.id)}
              >
                <RefreshCw />
                {retryMutation.isPending ? t('Retrying...') : t('Retry audit')}
              </Button>
            )}
            {canDelete &&
              (event.status === 'done' || event.status === 'failed') && (
                <Button variant='destructive' onClick={() => onDelete(event)}>
                  <Trash2 />
                  {t('Delete')}
                </Button>
              )}
          </SheetFooter>
        )}
      </SheetContent>
    </Sheet>
  )
}
