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
import type { UseQueryResult } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { CollapsibleDetailSection } from '@/features/usage-logs/components/dialogs/log-detail-layout'

import { downloadPromptAuditBody } from '../lib'
import type { PromptAuditEvent } from '../types'
import { PromptAuditPayloadView } from './prompt-audit-payload-view'

export function PromptAuditStageViewer(props: {
  eventID: number
  event: PromptAuditEvent
  canViewFullPrompt: boolean
  stored: boolean
  userStage: 'user' | 'context' | 'output'
  contentQuery: UseQueryResult<PromptAuditEvent, Error>
  contextQuery: UseQueryResult<PromptAuditEvent, Error>
  bodyQuery: UseQueryResult<PromptAuditEvent, Error>
  requestQuery: UseQueryResult<PromptAuditEvent, Error>
  contextOpen: boolean
  bodyOpen: boolean
  requestOpen: boolean
  setContextOpen: (open: boolean) => void
  setBodyOpen: (open: boolean) => void
  setRequestOpen: (open: boolean) => void
  bodyDescription: string
  prompt: string
  onRefresh: () => void
}) {
  const { t } = useTranslation()
  const {
    eventID,
    event,
    canViewFullPrompt,
    stored,
    userStage,
    contentQuery,
    contextQuery,
    bodyQuery,
    requestQuery,
    contextOpen,
    bodyOpen,
    requestOpen,
    setContextOpen,
    setBodyOpen,
    setRequestOpen,
    bodyDescription,
    prompt,
    onRefresh,
  } = props

  if (!canViewFullPrompt) {
    return (
      <section aria-label={t('Prompt')} className='flex min-w-0 flex-col gap-3'>
        <div className='flex items-center justify-between gap-3'>
          <h3 className='text-sm font-medium'>{t('Prompt')}</h3>
          {prompt && (
            <CopyButton
              value={prompt}
              variant='ghost'
              size='sm'
              tooltip={t('Copy')}
            />
          )}
        </div>
        <p className='text-muted-foreground text-xs'>{t('Redacted preview')}</p>
        <pre
          tabIndex={0}
          className='focus-visible:ring-ring/50 bg-muted/30 max-h-80 overflow-y-auto overscroll-contain rounded-md border p-3 font-mono text-sm leading-relaxed [overflow-wrap:anywhere] break-words whitespace-pre-wrap outline-none focus-visible:ring-2 focus-visible:ring-inset'
        >
          {prompt || t('No prompt text retained')}
        </pre>
        {event.full_prompt_truncated && (
          <p className='text-muted-foreground text-xs'>
            {t(
              'Only the beginning of the request was stored; the rest was dropped by the retention limit.'
            )}
          </p>
        )}
        <p className='text-muted-foreground text-xs'>
          {t('Your permission only allows the redacted preview.')}
        </p>
      </section>
    )
  }

  return (
    <>
      <section
        aria-label={stored ? t('Content snapshot') : t('Inspected content')}
        className='bg-background min-w-0 overflow-hidden rounded-xl border'
      >
        <h3 className='px-4 pt-4 pb-1 text-sm font-medium'>
          {stored ? t('Content snapshot') : t('Inspected content')}
        </h3>
        <div className='min-w-0' aria-busy={contentQuery.isFetching}>
          {contentQuery.isPending && (
            <LoadingState
              size='sm'
              className='min-h-20'
              message={t('Loading audit details...')}
            />
          )}
          {contentQuery.isError && (
            <ErrorState
              className='min-h-24'
              description={contentQuery.error.message}
              onRetry={() => void contentQuery.refetch()}
            />
          )}
          {contentQuery.data && (
            <PromptAuditPayloadView
              key={`${eventID}-${userStage}`}
              payload={contentQuery.data.scan_payload}
              truncated={event.scan_payload_truncated}
              stored={stored}
              pending={Boolean(
                (contentQuery.data.status === 'stored' ||
                  contentQuery.data.status === 'done') &&
                contentQuery.data.content_state === 'missing' &&
                contentQuery.data.raw_request_body_available
              )}
              onRefresh={onRefresh}
              background={Boolean(
                event.request_kind &&
                event.request_kind !== 'prompt' &&
                event.request_kind !== 'step'
              )}
              preferOutput={event.direction === 'output'}
            />
          )}
        </div>
        {event.direction !== 'output' && (
          <div className='border-t px-3 py-1'>
            <CollapsibleDetailSection
              label={t('Conversation context')}
              variant='plain'
              open={contextOpen}
              onOpenChange={setContextOpen}
            >
              {contextQuery.isPending && (
                <LoadingState
                  size='sm'
                  className='min-h-20'
                  message={t('Loading audit details...')}
                />
              )}
              {contextQuery.isError && (
                <ErrorState
                  className='min-h-24'
                  description={contextQuery.error.message}
                  onRetry={() => void contextQuery.refetch()}
                />
              )}
              {contextQuery.data && (
                <PromptAuditPayloadView
                  key={`${eventID}-context`}
                  payload={contextQuery.data.scan_payload}
                  truncated={event.scan_payload_truncated}
                  stored={stored}
                />
              )}
            </CollapsibleDetailSection>
          </div>
        )}
        <div className='border-t px-3 py-1'>
          <CollapsibleDetailSection
            label={
              event.direction === 'output' ? t('Model reply') : t('Full prompt')
            }
            variant='plain'
            open={bodyOpen}
            onOpenChange={setBodyOpen}
            action={
              prompt ? (
                <CopyButton
                  value={prompt}
                  variant='ghost'
                  size='sm'
                  tooltip={`${t('Copy')} · ${event.direction === 'output' ? t('Model reply') : t('Full prompt')}`}
                />
              ) : null
            }
          >
            {bodyQuery.isPending && (
              <LoadingState
                size='sm'
                className='min-h-20'
                message={t('Loading audit details...')}
              />
            )}
            {bodyQuery.isError && (
              <ErrorState
                className='min-h-24'
                description={bodyQuery.error.message}
                onRetry={() => void bodyQuery.refetch()}
              />
            )}
            {bodyQuery.data && (
              <>
                <pre
                  tabIndex={0}
                  className='focus-visible:ring-ring/50 bg-muted/30 max-h-80 overflow-y-auto overscroll-contain rounded-md p-3 font-mono text-sm leading-relaxed [overflow-wrap:anywhere] break-words whitespace-pre-wrap outline-none focus-visible:ring-2 focus-visible:ring-inset'
                >
                  {prompt || t('No prompt text retained')}
                </pre>
                {event.full_prompt_truncated && (
                  <p className='text-muted-foreground mt-2 text-xs'>
                    {t(
                      'Only the beginning of the request was stored; the rest was dropped by the retention limit.'
                    )}
                  </p>
                )}
                <p className='text-muted-foreground mt-2 text-xs'>
                  {bodyDescription}
                </p>
                {prompt && (
                  <Button
                    variant='ghost'
                    size='sm'
                    onClick={() => downloadPromptAuditBody(bodyQuery.data)}
                  >
                    {t('Export body')}
                  </Button>
                )}
              </>
            )}
          </CollapsibleDetailSection>
        </div>
      </section>
      {event.raw_request_body_available && (
        <section
          aria-label={t('Original request body')}
          className='bg-background min-w-0 overflow-hidden rounded-xl border'
        >
          <div className='border-b px-3 py-1'>
            <CollapsibleDetailSection
              label={t('Original request body')}
              variant='plain'
              open={requestOpen}
              onOpenChange={setRequestOpen}
              action={
                requestQuery.data?.raw_request_body ? (
                  <CopyButton
                    value={requestQuery.data.raw_request_body}
                    variant='ghost'
                    size='sm'
                    tooltip={`${t('Copy')} · ${t('Original request body')}`}
                  />
                ) : null
              }
            >
              {requestQuery.isPending && requestOpen && (
                <LoadingState
                  size='sm'
                  className='min-h-20'
                  message={t('Loading audit details...')}
                />
              )}
              {requestQuery.isError && (
                <ErrorState
                  className='min-h-24'
                  description={requestQuery.error.message}
                  onRetry={() => void requestQuery.refetch()}
                />
              )}
              {requestQuery.data?.raw_request_body && (
                <pre
                  tabIndex={0}
                  className='focus-visible:ring-ring/50 bg-muted/30 max-h-80 overflow-auto overscroll-contain rounded-md p-3 font-mono text-xs leading-relaxed [overflow-wrap:anywhere] break-words whitespace-pre-wrap outline-none focus-visible:ring-2 focus-visible:ring-inset'
                >
                  {requestQuery.data.raw_request_body}
                </pre>
              )}
            </CollapsibleDetailSection>
          </div>
        </section>
      )}
    </>
  )
}
