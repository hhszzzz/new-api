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
import { X } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getModelLabBoardRunDetail } from '../api'
import { CandidateBars } from '../components/candidate-bars'
import { FingerprintVerdictBadge } from '../components/result-status-badge'
import { modelLabSampleStateLabel } from '../lib/display'
import {
  formatCompactLatency,
  formatShortDateTime,
  type FingerprintTargetRow,
} from '../lib/timeline'
import type { BoardResultDTO, FingerprintDetails } from '../types'

function asFingerprintDetails(
  details: BoardResultDTO['details']
): FingerprintDetails | null {
  if (!details || typeof details !== 'object') return null
  return details as FingerprintDetails
}

export type FingerprintRowDetailProps = {
  row: FingerprintTargetRow
  runId: string
  onClose: () => void
}

export function FingerprintRowDetail(props: FingerprintRowDetailProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isLatestRun = props.runId === props.row.latestResult.run_id

  const runDetailQuery = useQuery({
    queryKey: ['model-lab', 'board-run-detail', 'fingerprint', props.runId],
    queryFn: () => getModelLabBoardRunDetail(props.runId, 'fingerprint'),
    enabled: !isLatestRun && Boolean(props.runId),
    staleTime: 60_000,
  })

  const activeResult = useMemo(() => {
    if (isLatestRun) return props.row.latestResult
    const matched = (runDetailQuery.data?.results ?? []).find(
      (res) => (res.target_public_id || res.model_name) === props.row.targetKey
    )
    return matched ?? props.row.latestResult
  }, [
    isLatestRun,
    props.row.latestResult,
    props.row.targetKey,
    runDetailQuery.data?.results,
  ])

  const details = asFingerprintDetails(activeResult.details)
  const jsonReport = useMemo(
    () => JSON.stringify(activeResult, null, 2),
    [activeResult]
  )

  if (!isLatestRun && runDetailQuery.isLoading) {
    return (
      <div className='mx-5 mb-5 grid gap-4 rounded-xl border p-4 lg:grid-cols-2'>
        <Skeleton className='h-48 w-full rounded-lg' />
        <Skeleton className='h-48 w-full rounded-lg' />
      </div>
    )
  }

  if (!isLatestRun && runDetailQuery.isError) {
    return (
      <div className='px-5 pb-5'>
        <ErrorState
          className='min-h-40 rounded-xl border'
          title={t('Failed to load test details')}
          onRetry={() => void runDetailQuery.refetch()}
          action={
            <Button
              type='button'
              size='sm'
              variant='ghost'
              onClick={props.onClose}
            >
              {t('Close')}
            </Button>
          }
        />
      </div>
    )
  }

  return (
    <div className='px-5 pb-5'>
      <div className='bg-muted/20 grid divide-y overflow-hidden rounded-xl border lg:grid-cols-2 lg:divide-x lg:divide-y-0'>
        {/* Left pane: Identity summary & sampling details */}
        <div className='flex flex-col gap-3.5 p-4'>
          <div className='flex flex-wrap items-center justify-between gap-2'>
            <div className='flex items-center gap-2'>
              <span className='text-sm font-semibold'>
                {t('Identity & Sampling')}
              </span>
              <span className='bg-background text-muted-foreground rounded-md border px-2 py-0.5 font-mono text-[11px] tabular-nums'>
                {formatShortDateTime(activeResult.created_at, locale)}
              </span>
            </div>
            <div className='flex items-center gap-1.5'>
              <FingerprintVerdictBadge verdict={activeResult.verdict} />
              <CopyButton
                value={jsonReport}
                size='sm'
                variant='ghost'
                tooltip={t('Copy JSON report')}
              />
            </div>
          </div>

          {activeResult.summary ? (
            <p className='text-muted-foreground text-xs leading-relaxed'>
              {activeResult.summary}
            </p>
          ) : null}

          <div className='grid grid-cols-2 gap-2.5 sm:grid-cols-4'>
            <div className='bg-card rounded-lg border px-2.5 py-2'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Claimed Model')}
              </div>
              <div
                className='mt-0.5 truncate font-mono text-xs font-medium'
                title={activeResult.model_name}
              >
                {activeResult.model_name}
              </div>
            </div>
            <div className='bg-card rounded-lg border px-2.5 py-2'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Predicted Identity')}
              </div>
              <div
                className='mt-0.5 truncate text-xs font-semibold'
                title={
                  details?.prediction_name || activeResult.detected_model || '—'
                }
              >
                {details?.prediction_name || activeResult.detected_model || '—'}
              </div>
            </div>
            <div className='bg-card rounded-lg border px-2.5 py-2'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Confidence')}
              </div>
              <div className='mt-0.5 font-mono text-xs font-semibold tabular-nums'>
                {activeResult.confidence != null
                  ? `${formatNumber(
                      Math.round(activeResult.confidence * 1000) / 10,
                      locale
                    )}%`
                  : '—'}
              </div>
            </div>
            <div className='bg-card rounded-lg border px-2.5 py-2'>
              <div className='text-muted-foreground text-[11px]'>
                {t('Latency')}
              </div>
              <div className='mt-0.5 font-mono text-xs font-semibold tabular-nums'>
                {formatCompactLatency(activeResult.latency_ms, locale)}
              </div>
            </div>
          </div>

          {details?.samples && details.samples.length > 0 ? (
            <div className='space-y-2'>
              <div className='text-muted-foreground text-xs font-medium'>
                {t('Sampling Details')}
              </div>
              <div className='grid gap-2 sm:grid-cols-3'>
                {details.samples.map((s) => (
                  <div
                    key={s.index}
                    className='bg-card rounded-lg border p-2.5 text-xs'
                  >
                    <div className='flex items-center justify-between gap-1'>
                      <span className='font-medium'>
                        {t('Sample #{{num}}', { num: s.index })}
                      </span>
                      <Badge
                        variant='outline'
                        className='h-4 px-1.5 text-[10px]'
                      >
                        {modelLabSampleStateLabel(s.state, t)}
                      </Badge>
                    </div>
                    <div className='text-muted-foreground mt-1.5 space-y-0.5 text-[11px] tabular-nums'>
                      <div>
                        {t('Parsed numbers')}: {s.parsed_count}/
                        {s.expected_count}
                      </div>
                      <div>
                        {t('Latency')}:{' '}
                        {formatCompactLatency(s.latency_ms, locale)}
                      </div>
                      {s.upstream_model ? (
                        <div className='truncate font-mono'>
                          {s.upstream_model}
                        </div>
                      ) : null}
                      {s.error_message ? (
                        <div className='text-destructive truncate'>
                          {s.error_message}
                        </div>
                      ) : null}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ) : null}
        </div>

        {/* Right pane: Candidate distribution & tokenizer auxiliary probe */}
        <div className='flex flex-col gap-3.5 p-4'>
          <div className='flex items-center justify-between gap-2'>
            <span className='text-sm font-semibold'>
              {t('Candidate Probability Distribution')}
            </span>
            <Button
              type='button'
              size='icon'
              variant='ghost'
              className='size-7'
              aria-label={t('Close')}
              onClick={props.onClose}
            >
              <X className='size-4' />
            </Button>
          </div>

          {details?.candidates && details.candidates.length > 0 ? (
            <div className='bg-card rounded-lg border p-3.5'>
              <CandidateBars
                candidates={details.candidates}
                maxItems={8}
                locale={locale}
                verdict={activeResult.verdict}
              />
            </div>
          ) : (
            <div className='text-muted-foreground rounded-lg border border-dashed p-4 text-xs'>
              {t('No candidate probability breakdown available.')}
            </div>
          )}

          {details?.tokenizer_probe ? (
            <div className='bg-card space-y-2 rounded-lg border p-3.5'>
              <div className='flex items-center justify-between gap-2'>
                <span className='text-xs font-medium'>
                  {t('Tokenizer Auxiliary Probe')}
                </span>
                {details.tokenizer_probe.top_family ? (
                  <Badge variant='secondary' className='font-mono text-[11px]'>
                    {details.tokenizer_probe.top_family}
                  </Badge>
                ) : null}
              </div>
              {details.tokenizer_probe.note ? (
                <p className='text-muted-foreground text-xs'>
                  {details.tokenizer_probe.note}
                </p>
              ) : null}
              {details.tokenizer_probe.candidates &&
              details.tokenizer_probe.candidates.length > 0 ? (
                <div className='grid gap-1.5 sm:grid-cols-3'>
                  {details.tokenizer_probe.candidates
                    .slice(0, 6)
                    .map((item) => (
                      <div
                        key={item.family}
                        className='flex items-center justify-between rounded-md border px-2 py-1 text-[11px]'
                      >
                        <span className='truncate font-mono font-medium'>
                          {item.family}
                        </span>
                        <span className='text-muted-foreground shrink-0 tabular-nums'>
                          {formatNumber(
                            Math.round(item.score * 1000) / 10,
                            locale
                          )}
                          %
                        </span>
                      </div>
                    ))}
                </div>
              ) : null}
            </div>
          ) : null}
        </div>
      </div>
    </div>
  )
}
