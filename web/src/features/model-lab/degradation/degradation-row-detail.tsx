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
import { Code2, Maximize2, X } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  CodeBlock,
  CodeBlockCopyButton,
} from '@/components/ai-elements/code-block'
import { Response } from '@/components/ai-elements/response'
import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { getModelLabBoardRunDetail } from '../api'
import { SvgSandboxFrame } from '../components/svg-sandbox-frame'
import {
  modelLabCaseDescription,
  modelLabCaseTitle,
  modelLabProbeLabel,
  modelLabResultStatusLabel,
} from '../lib/display'
import {
  extractRuleAnswerComparison,
  formatCompactLatency,
  formatShortDateTime,
  isSvgProbe,
  type DegradationTargetRow,
} from '../lib/timeline'
import type { BoardResultDTO, ModelLabSelfTestCase } from '../types'

function statusChipClasses(status: string): { box: string; dot: string } {
  if (status === 'passed') {
    return {
      box: 'border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400',
      dot: 'bg-emerald-500',
    }
  }
  if (status === 'failed' || status === 'error') {
    return {
      box: 'border-rose-500/30 bg-rose-500/10 text-rose-700 dark:text-rose-400',
      dot: 'bg-rose-500',
    }
  }
  return {
    box: 'border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-400',
    dot: 'bg-amber-500',
  }
}

export type DegradationRowDetailProps = {
  row: DegradationTargetRow
  runId: string
  caseMap: Map<string, ModelLabSelfTestCase>
  onClose: () => void
}

export function DegradationRowDetail(props: DegradationRowDetailProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const isLatestRun = props.runId === props.row.latestRunId

  const runDetailQuery = useQuery({
    queryKey: ['model-lab', 'board-run-detail', 'degradation', props.runId],
    queryFn: () => getModelLabBoardRunDetail(props.runId, 'degradation'),
    enabled: !isLatestRun && Boolean(props.runId),
    staleTime: 60_000,
  })

  const windowResults = useMemo(() => {
    const source: BoardResultDTO[] = isLatestRun
      ? props.row.latestResults
      : (runDetailQuery.data?.results ?? []).filter(
          (res) =>
            (res.target_public_id || res.model_name) === props.row.targetKey
        )
    return source
  }, [
    isLatestRun,
    props.row.latestResults,
    props.row.targetKey,
    runDetailQuery.data?.results,
  ])

  const logicResults = useMemo(
    () =>
      windowResults.filter(
        (res) => !isSvgProbe(res.probe_key, props.caseMap, res)
      ),
    [props.caseMap, windowResults]
  )

  const svgResults = useMemo(
    () =>
      windowResults.filter((res) =>
        isSvgProbe(res.probe_key, props.caseMap, res)
      ),
    [props.caseMap, windowResults]
  )

  const [selectedLogicKey, setSelectedLogicKey] = useState<string>('')
  const [selectedSvgKey, setSelectedSvgKey] = useState<string>('')
  const [showRawLogic, setShowRawLogic] = useState(false)
  const [showRawSvg, setShowRawSvg] = useState(false)
  const [lightboxOpen, setLightboxOpen] = useState(false)

  const activeLogic =
    logicResults.find((r) => r.probe_key === selectedLogicKey) ??
    logicResults[0] ??
    null
  const activeSvg =
    svgResults.find((r) => r.probe_key === selectedSvgKey) ??
    svgResults[0] ??
    null

  const activeLogicCase = activeLogic
    ? props.caseMap.get(activeLogic.probe_key)
    : undefined
  const activeSvgCase = activeSvg
    ? props.caseMap.get(activeSvg.probe_key)
    : undefined

  const logicAnswer = activeLogic
    ? extractRuleAnswerComparison(activeLogic, activeLogicCase)
    : { expected: null, extracted: null }

  const logicReportJson = activeLogic
    ? JSON.stringify(activeLogic, null, 2)
    : ''

  if (!isLatestRun && runDetailQuery.isLoading) {
    return (
      <div className='mx-5 mb-5 grid gap-4 rounded-xl border p-4 lg:grid-cols-2'>
        <Skeleton className='h-56 w-full rounded-lg' />
        <Skeleton className='h-56 w-full rounded-lg' />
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

  if (!activeLogic && !activeSvg) {
    return (
      <div className='px-5 pb-5'>
        <div className='bg-muted/20 flex items-center justify-between gap-2 rounded-xl border px-4 py-3 text-xs'>
          <span className='text-muted-foreground'>
            {t('No inspection data yet')}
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
      </div>
    )
  }

  const hasBothPanes = Boolean(activeLogic && activeSvg)

  return (
    <div className='px-5 pb-5'>
      <div
        className={cn(
          'bg-muted/20 overflow-hidden rounded-xl border',
          hasBothPanes &&
            'grid divide-y lg:grid-cols-2 lg:divide-x lg:divide-y-0'
        )}
      >
        {activeLogic ? (
          <div className='flex flex-col gap-3.5 p-4'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex min-w-0 items-center gap-2'>
                <span className='text-xs font-semibold text-sky-600 dark:text-sky-400'>
                  A
                </span>
                <span className='truncate text-sm font-semibold'>
                  {activeLogicCase
                    ? modelLabCaseTitle(activeLogicCase.title, t)
                    : modelLabProbeLabel(
                        activeLogic.probe_key,
                        activeLogic.probe_label,
                        t
                      )}
                </span>
              </div>
              <div className='flex items-center gap-2'>
                <span className='bg-background text-muted-foreground rounded-md border px-2 py-0.5 font-mono text-[11px] tabular-nums'>
                  {formatShortDateTime(activeLogic.created_at, locale)}
                </span>
                <span
                  className={cn(
                    'inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px] font-medium',
                    statusChipClasses(activeLogic.status).box
                  )}
                >
                  <span
                    className={cn(
                      'size-1.5 rounded-[2px]',
                      statusChipClasses(activeLogic.status).dot
                    )}
                    aria-hidden='true'
                  />
                  {modelLabResultStatusLabel(activeLogic.status, t)}
                </span>
                {!activeSvg ? (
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
                ) : null}
              </div>
            </div>

            {logicResults.length > 1 ? (
              <div className='flex flex-wrap gap-1.5'>
                {logicResults.map((item) => {
                  const itemCase = props.caseMap.get(item.probe_key)
                  const isActive = item.probe_key === activeLogic.probe_key
                  return (
                    <button
                      key={item.probe_key}
                      type='button'
                      onClick={() => setSelectedLogicKey(item.probe_key)}
                      className={cn(
                        'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs transition-colors',
                        isActive
                          ? 'bg-background border-foreground/25 text-foreground font-medium shadow-2xs'
                          : 'text-muted-foreground hover:text-foreground border-transparent'
                      )}
                    >
                      <span
                        className={cn(
                          'size-1.5 rounded-full',
                          statusChipClasses(item.status).dot
                        )}
                        aria-hidden='true'
                      />
                      <span>
                        {itemCase
                          ? modelLabCaseTitle(itemCase.title, t)
                          : modelLabProbeLabel(
                              item.probe_key,
                              item.probe_label,
                              t
                            )}
                      </span>
                    </button>
                  )
                })}
              </div>
            ) : null}

            <div className='bg-card text-foreground/90 max-h-52 overflow-y-auto rounded-lg border p-3.5 text-[13px] leading-relaxed whitespace-pre-wrap'>
              {activeLogicCase?.prompt ||
                modelLabCaseDescription(activeLogicCase?.description, t) ||
                activeLogic.summary}
            </div>

            <div className='grid grid-cols-2 gap-3'>
              <div className='bg-card rounded-lg border px-3.5 py-2.5'>
                <div className='text-muted-foreground text-xs'>
                  {t('Expected Answer')}
                </div>
                <div className='mt-1 font-mono text-xl font-semibold tracking-tight text-emerald-600 tabular-nums dark:text-emerald-400'>
                  {logicAnswer.expected ?? '—'}
                </div>
              </div>
              <div className='bg-card rounded-lg border px-3.5 py-2.5'>
                <div className='text-muted-foreground text-xs'>
                  {t('Model Final Answer')}
                </div>
                <div
                  className={cn(
                    'mt-1 truncate font-mono text-xl font-semibold tracking-tight tabular-nums',
                    activeLogic.status === 'passed'
                      ? 'text-emerald-600 dark:text-emerald-400'
                      : 'text-rose-600 dark:text-rose-400'
                  )}
                  title={logicAnswer.extracted ?? activeLogic.summary}
                >
                  {logicAnswer.extracted ??
                    (activeLogic.score != null
                      ? formatNumber(activeLogic.score, locale)
                      : '—')}
                </div>
              </div>
            </div>

            {activeLogic.summary ? (
              <div className='text-muted-foreground text-xs'>
                {activeLogic.summary}
              </div>
            ) : null}

            <div className='text-muted-foreground flex flex-wrap items-center justify-between gap-2 pt-1 text-xs'>
              <div className='flex flex-wrap items-center gap-2'>
                <span className='bg-background rounded border px-2 py-0.5 font-mono text-[11px] tabular-nums'>
                  {t('Latency')}{' '}
                  {formatCompactLatency(activeLogic.latency_ms, locale)}
                </span>
                <span className='bg-background rounded border px-2 py-0.5 font-mono text-[11px] tabular-nums'>
                  {t('Input tokens')}{' '}
                  {formatNumber(activeLogic.prompt_tokens, locale)}
                </span>
                <span className='bg-background rounded border px-2 py-0.5 font-mono text-[11px] tabular-nums'>
                  {t('Output tokens')}{' '}
                  {formatNumber(activeLogic.completion_tokens, locale)}
                </span>
              </div>
              <div className='flex items-center gap-1.5'>
                {activeLogic.artifact_content ? (
                  <Button
                    type='button'
                    size='sm'
                    variant='ghost'
                    className='h-7 px-2 text-xs'
                    onClick={() => setShowRawLogic((prev) => !prev)}
                  >
                    <Code2 className='mr-1 size-3.5' />
                    {showRawLogic ? t('Hide Raw Output') : t('View Raw Output')}
                  </Button>
                ) : null}
                <CopyButton
                  value={logicReportJson}
                  size='sm'
                  variant='ghost'
                  tooltip={t('Copy JSON report')}
                />
              </div>
            </div>

            {showRawLogic && activeLogic.artifact_content ? (
              <div className='bg-card max-h-60 overflow-auto rounded-lg border p-3 text-xs'>
                {activeLogic.artifact_type === 'markdown' ? (
                  <Response>{activeLogic.artifact_content}</Response>
                ) : (
                  <pre className='break-words whitespace-pre-wrap'>
                    {activeLogic.artifact_content}
                  </pre>
                )}
              </div>
            ) : null}
          </div>
        ) : null}

        {activeSvg ? (
          <div className='flex flex-col gap-3.5 p-4'>
            <div className='flex flex-wrap items-center justify-between gap-2'>
              <div className='flex min-w-0 items-center gap-2'>
                <span className='text-xs font-semibold text-sky-600 dark:text-sky-400'>
                  B
                </span>
                <span className='truncate text-sm font-semibold'>
                  {t('SVG Artwork')}
                </span>
              </div>
              <div className='flex items-center gap-2'>
                <span
                  className={cn(
                    'inline-flex items-center gap-1.5 rounded-md border px-2 py-0.5 text-[11px] font-medium',
                    statusChipClasses(activeSvg.status).box
                  )}
                >
                  <span
                    className={cn(
                      'size-1.5 rounded-[2px]',
                      statusChipClasses(activeSvg.status).dot
                    )}
                    aria-hidden='true'
                  />
                  {activeSvg.status === 'passed'
                    ? t('Generated')
                    : modelLabResultStatusLabel(activeSvg.status, t)}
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
            </div>

            {svgResults.length > 1 ? (
              <div className='flex flex-wrap gap-1.5'>
                {svgResults.map((item) => {
                  const itemCase = props.caseMap.get(item.probe_key)
                  const isActive = item.probe_key === activeSvg.probe_key
                  return (
                    <button
                      key={item.probe_key}
                      type='button'
                      onClick={() => setSelectedSvgKey(item.probe_key)}
                      className={cn(
                        'rounded-md border px-2.5 py-1 text-xs transition-colors',
                        isActive
                          ? 'bg-background border-foreground/25 text-foreground font-medium'
                          : 'text-muted-foreground hover:text-foreground border-transparent'
                      )}
                    >
                      {itemCase
                        ? modelLabCaseTitle(itemCase.title, t)
                        : modelLabProbeLabel(
                            item.probe_key,
                            item.probe_label,
                            t
                          )}
                    </button>
                  )
                })}
              </div>
            ) : null}

            <div className='relative'>
              <SvgSandboxFrame
                svg={activeSvg.artifact_content ?? ''}
                title={`${props.row.displayName} - ${activeSvg.probe_key}`}
                heightClassName='aspect-[16/10] max-h-80 w-full'
                compact
              />
              {activeSvg.artifact_content ? (
                <Button
                  type='button'
                  size='icon'
                  variant='secondary'
                  className='bg-background/90 hover:bg-background absolute top-2.5 right-2.5 size-7 border shadow-xs backdrop-blur-xs'
                  aria-label={t('Fullscreen preview')}
                  onClick={() => setLightboxOpen(true)}
                >
                  <Maximize2 className='size-3.5' />
                </Button>
              ) : null}
            </div>

            <div className='flex flex-wrap items-center justify-between gap-2 text-xs'>
              <div className='min-w-0'>
                <div className='text-foreground truncate font-medium'>
                  {activeSvgCase
                    ? modelLabCaseTitle(activeSvgCase.title, t)
                    : modelLabProbeLabel(
                        activeSvg.probe_key,
                        activeSvg.probe_label,
                        t
                      )}
                </div>
                <div className='text-muted-foreground mt-0.5 tabular-nums'>
                  {formatShortDateTime(activeSvg.created_at, locale)} ·{' '}
                  {props.row.groupLabel}
                  {props.row.groupLabel !== props.row.modelName
                    ? ` (${props.row.modelName})`
                    : ''}
                </div>
              </div>
              <div className='flex items-center gap-2'>
                <span className='text-muted-foreground font-mono tabular-nums'>
                  {formatCompactLatency(activeSvg.latency_ms, locale)}
                </span>
                {activeSvg.artifact_content ? (
                  <Button
                    type='button'
                    size='sm'
                    variant='ghost'
                    className='h-7 px-2 text-xs'
                    onClick={() => setShowRawSvg((prev) => !prev)}
                  >
                    <Code2 className='mr-1 size-3.5' />
                    {showRawSvg ? t('Hide SVG Source') : t('View SVG Source')}
                  </Button>
                ) : null}
              </div>
            </div>

            {showRawSvg && activeSvg.artifact_content ? (
              <CodeBlock
                code={activeSvg.artifact_content}
                language='xml'
                collapsedLines={10}
                maxExpandedLines={22}
              >
                <CodeBlockCopyButton />
              </CodeBlock>
            ) : null}
          </div>
        ) : null}
      </div>

      {activeSvg?.artifact_content ? (
        <Dialog open={lightboxOpen} onOpenChange={setLightboxOpen}>
          <DialogContent className='max-h-[90vh] overflow-y-auto sm:max-w-4xl'>
            <DialogHeader>
              <DialogTitle>
                {props.row.groupLabel} ·{' '}
                {activeSvgCase
                  ? modelLabCaseTitle(activeSvgCase.title, t)
                  : modelLabProbeLabel(
                      activeSvg.probe_key,
                      activeSvg.probe_label,
                      t
                    )}
              </DialogTitle>
              <DialogDescription>
                {formatShortDateTime(activeSvg.created_at, locale)} ·{' '}
                {formatCompactLatency(activeSvg.latency_ms, locale)}
                {activeSvg.score != null
                  ? ` · ${t('Score')} ${formatNumber(activeSvg.score, locale)}`
                  : ''}
              </DialogDescription>
            </DialogHeader>
            <SvgSandboxFrame
              svg={activeSvg.artifact_content}
              title={`${props.row.displayName} fullscreen`}
              heightClassName='h-[65vh]'
              compact
            />
          </DialogContent>
        </Dialog>
      ) : null}
    </div>
  )
}
