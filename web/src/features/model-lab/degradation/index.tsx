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
import { Link } from '@tanstack/react-router'
import {
  Activity,
  AlertCircle,
  CheckCircle2,
  FlaskConical,
  Loader2,
  Play,
  RefreshCw,
  Settings2,
  Square,
  Sparkles,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getModelLabBoard,
  getModelLabCases,
  getModelLabSelfTestHistory,
  streamModelLabSelfTest,
  triggerModelLabInspect,
} from '../api'
import { ResultStatusBadge } from '../components/result-status-badge'
import { SelfTestHistoryList } from '../components/self-test-history-list'
import { SelfTestTargetBar } from '../components/self-test-target-bar'
import { SvgSandboxFrame } from '../components/svg-sandbox-frame'
import { modelLabCategoryLabel } from '../lib/display'
import {
  settleLiveCaseProgress,
  type LiveCaseProgress,
} from '../lib/live-progress'
import type {
  BoardResultDTO,
  ModelLabSelfTestCase,
  ModelLabProgressEvent,
} from '../types'

const EMPTY_BOARD_RESULTS: BoardResultDTO[] = []

function DegradationResultDetailDialog(props: {
  result: BoardResultDTO | null
  caseMap: Map<string, ModelLabSelfTestCase>
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const res = props.result
  const caseItem = res ? props.caseMap.get(res.probe_key) : undefined
  const reportText = useMemo(
    () => (res ? JSON.stringify(res, null, 2) : ''),
    [res]
  )

  return (
    <Dialog
      open={res !== null}
      onOpenChange={(open) => !open && props.onClose()}
    >
      <DialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-3xl'>
        {res ? (
          <>
            <DialogHeader>
              <div className='flex flex-wrap items-center justify-between gap-2 pr-6'>
                <DialogTitle>
                  {res.display_name || res.model_name} ·{' '}
                  {caseItem?.title ?? res.probe_key}
                </DialogTitle>
                <div className='flex items-center gap-2'>
                  <ResultStatusBadge status={res.status} />
                  <CopyButton
                    value={reportText}
                    size='sm'
                    variant='outline'
                    tooltip={t('Copy JSON report')}
                  >
                    <span className='ml-1 text-xs'>{t('Copy JSON')}</span>
                  </CopyButton>
                </div>
              </div>
              <DialogDescription>
                {res.summary || t('Evaluation details')}
              </DialogDescription>
            </DialogHeader>

            <div className='space-y-4'>
              <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Score')}
                  </div>
                  <div className='mt-0.5 text-lg font-semibold'>
                    {res.score != null ? formatNumber(res.score, locale) : '-'}
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Latency')}
                  </div>
                  <div className='mt-0.5 text-lg font-semibold'>
                    {formatNumber(res.latency_ms, locale)} ms
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Prompt Tokens')}
                  </div>
                  <div className='mt-0.5 text-lg font-semibold'>
                    {formatNumber(res.prompt_tokens, locale)}
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Completion Tokens')}
                  </div>
                  <div className='mt-0.5 text-lg font-semibold'>
                    {formatNumber(res.completion_tokens, locale)}
                  </div>
                </div>
              </div>

              {res.artifact_type === 'svg' && res.artifact_content ? (
                <div className='space-y-2'>
                  <div className='text-sm font-medium'>
                    {t('Sandboxed SVG Preview')}
                  </div>
                  <SvgSandboxFrame
                    svg={res.artifact_content}
                    title={`${res.model_name} - ${res.probe_key}`}
                    heightClassName='h-80'
                  />
                </div>
              ) : null}

              {res.artifact_content ? (
                <div className='space-y-2'>
                  <div className='flex items-center justify-between'>
                    <span className='text-sm font-medium'>
                      {res.artifact_type === 'svg'
                        ? t('Sanitized SVG Source')
                        : t('Model Output')}
                    </span>
                    <CopyButton
                      value={res.artifact_content}
                      size='sm'
                      variant='ghost'
                      tooltip={t('Copy output')}
                    />
                  </div>
                  <pre className='bg-muted/50 max-h-64 overflow-auto rounded-lg border p-3 text-xs break-words whitespace-pre-wrap'>
                    {res.artifact_content}
                  </pre>
                </div>
              ) : null}

              {res.details && Object.keys(res.details).length > 0 ? (
                <div className='space-y-2'>
                  <div className='text-sm font-medium'>
                    {t('Evaluation Breakdown')}
                  </div>
                  <pre className='bg-muted/50 max-h-56 overflow-auto rounded-lg border p-3 text-xs'>
                    {JSON.stringify(res.details, null, 2)}
                  </pre>
                </div>
              ) : null}
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}

export function DegradationTestPage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const boardQuery = useQuery({
    queryKey: ['model-lab', 'board', 'degradation'],
    queryFn: () => getModelLabBoard('degradation'),
  })

  const casesQuery = useQuery({
    queryKey: ['model-lab', 'cases'],
    queryFn: getModelLabCases,
    enabled: boardQuery.data?.capabilities.self_test === true,
  })

  const boardData = boardQuery.data
  const canBoard = boardData?.capabilities.board ?? true
  const canSelfTest = boardData?.capabilities.self_test ?? false
  const canManage = boardData?.capabilities.manage ?? false

  const [activeTab, setActiveTab] = useState<'board' | 'self_test'>('board')

  let effectiveTab = activeTab
  if (!canBoard && canSelfTest) {
    effectiveTab = 'self_test'
  } else if (!canSelfTest && canBoard) {
    effectiveTab = 'board'
  }

  const historyQuery = useQuery({
    queryKey: ['model-lab', 'history', 'degradation'],
    queryFn: () => getModelLabSelfTestHistory('degradation', 20),
    enabled: canSelfTest && effectiveTab === 'self_test',
  })

  const inspectMutation = useMutation({
    mutationFn: () => triggerModelLabInspect('degradation'),
    onSuccess: (data) => {
      toast.success(
        t('Inspection task queued ({{taskId}})', { taskId: data.task_id })
      )
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'board', 'degradation'],
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to trigger inspection'))
    },
  })

  // Self-test state
  const [group, setGroup] = useState('')
  const [model, setModel] = useState('')
  const [reasoningEffort, setReasoningEffort] = useState('')
  const [selectedCaseKeysState, setSelectedCaseKeys] = useState<
    string[] | null
  >(null)
  const [isRunning, setIsRunning] = useState(false)
  const [liveProgress, setLiveProgress] = useState<
    Record<string, LiveCaseProgress>
  >({})
  const [selectedResult, setSelectedResult] = useState<BoardResultDTO | null>(
    null
  )
  const abortRef = useRef<AbortController | null>(null)

  useEffect(
    () => () => {
      abortRef.current?.abort()
      abortRef.current = null
    },
    []
  )

  const allCases = useMemo(() => {
    const fromCases = casesQuery.data ?? []
    if (fromCases.length > 0) return fromCases
    return boardData?.cases ?? []
  }, [casesQuery.data, boardData?.cases])

  const selfTestCases = useMemo(
    () => allCases.filter((item) => item.enabled && item.allow_self_test),
    [allCases]
  )
  const maxSelectedCaseCount = boardData?.limits.max_self_test_cases ?? 10
  const selfTestCaseKeys = useMemo(
    () => new Set(selfTestCases.map((item) => item.case_key)),
    [selfTestCases]
  )
  const selectedCaseKeys =
    selectedCaseKeysState === null
      ? selfTestCases
          .slice(0, maxSelectedCaseCount)
          .map((item) => item.case_key)
      : selectedCaseKeysState
          .filter((key) => selfTestCaseKeys.has(key))
          .slice(0, maxSelectedCaseCount)

  const caseMap = useMemo(() => {
    const map = new Map<string, ModelLabSelfTestCase>()
    for (const item of allCases) {
      map.set(item.case_key, item)
    }
    return map
  }, [allCases])

  const toggleCaseKey = useCallback(
    (caseKey: string, checked: boolean) => {
      setSelectedCaseKeys((prev) => {
        const current = (prev ?? selfTestCases.map((item) => item.case_key))
          .filter((key) => selfTestCaseKeys.has(key))
          .slice(0, maxSelectedCaseCount)
        if (checked) {
          if (current.length >= maxSelectedCaseCount) return current
          return current.includes(caseKey) ? current : [...current, caseKey]
        }
        return current.filter((k) => k !== caseKey)
      })
    },
    [maxSelectedCaseCount, selfTestCaseKeys, selfTestCases]
  )

  const handleStopSelfTest = useCallback(() => {
    abortRef.current?.abort()
  }, [])

  const handleRunSelfTest = useCallback(async () => {
    if (!model.trim()) {
      toast.error(t('Please select or enter a model'))
      return
    }
    if (selectedCaseKeys.length === 0) {
      toast.error(t('Please select at least one test case'))
      return
    }

    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller
    setIsRunning(true)

    const initial: Record<string, LiveCaseProgress> = {}
    for (const key of selectedCaseKeys) {
      initial[key] = { caseKey: key, status: 'pending' }
    }
    setLiveProgress(initial)

    const onEvent = (event: ModelLabProgressEvent) => {
      const key = event.key
      if (event.type === 'probe_started' && key) {
        setLiveProgress((prev) => ({
          ...prev,
          [key]: {
            ...(prev[key] ?? { caseKey: key }),
            status: 'running',
          },
        }))
      } else if (event.type === 'probe_done' && key) {
        const result = event.data as BoardResultDTO | undefined
        setLiveProgress((prev) => ({
          ...prev,
          [key]: {
            caseKey: key,
            status: result?.status === 'error' ? 'error' : 'done',
            result,
            error: result?.error_message || undefined,
          },
        }))
      } else if (event.type === 'error') {
        toast.error(t(event.message || 'Self-test encountered an error'))
      }
    }

    try {
      await streamModelLabSelfTest({
        suite: 'degradation',
        body: {
          group,
          model: model.trim(),
          reasoning_effort: reasoningEffort,
          case_keys: selectedCaseKeys,
        },
        signal: controller.signal,
        onEvent,
      })
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'history', 'degradation'],
      })
    } catch (err) {
      if ((err as Error)?.name !== 'AbortError') {
        handleServerError(err, t('Failed to run degradation self-test'))
      }
    } finally {
      if (abortRef.current === controller) {
        setLiveProgress((prev) =>
          settleLiveCaseProgress(
            prev,
            controller.signal.aborted ? 'canceled' : 'error'
          )
        )
        void queryClient.invalidateQueries({
          queryKey: ['model-lab', 'history', 'degradation'],
        })
        setIsRunning(false)
        abortRef.current = null
      }
    }
  }, [group, model, queryClient, reasoningEffort, selectedCaseKeys, t])

  // Board derived metrics & matrix
  const boardResults = boardData?.results ?? EMPTY_BOARD_RESULTS
  const boardMatrix = useMemo(() => {
    const targetOrder: string[] = []
    const targetMeta = new Map<
      string,
      { displayName: string; modelName: string; reasoningEffort?: string }
    >()
    const probeOrder: string[] = []
    const cellMap = new Map<string, BoardResultDTO>()

    for (const res of boardResults) {
      const targetKey = res.target_public_id || res.model_name
      if (!targetMeta.has(targetKey)) {
        targetOrder.push(targetKey)
        targetMeta.set(targetKey, {
          displayName: res.display_name || res.model_name,
          modelName: res.model_name,
          reasoningEffort: res.reasoning_effort,
        })
      }
      if (!probeOrder.includes(res.probe_key)) {
        probeOrder.push(res.probe_key)
      }
      cellMap.set(`${targetKey}::${res.probe_key}`, res)
    }

    return { targetOrder, targetMeta, probeOrder, cellMap }
  }, [boardResults])

  const svgGalleryResults = useMemo(
    () =>
      boardResults.filter(
        (res) => res.artifact_type === 'svg' && Boolean(res.artifact_content)
      ),
    [boardResults]
  )

  const boardStats = useMemo(() => {
    let scoredCount = 0
    let scoreSum = 0
    let passedCount = 0
    for (const res of boardResults) {
      if (res.status === 'passed') passedCount++
      if (res.score != null) {
        scoredCount++
        scoreSum += res.score
      }
    }
    const avgScore = scoredCount > 0 ? scoreSum / scoredCount : null
    const passRate =
      boardResults.length > 0 ? (passedCount / boardResults.length) * 100 : null
    return {
      modelCount: boardMatrix.targetOrder.length,
      avgScore,
      passRate,
      lastRunAt: boardData?.run?.finished_at || boardData?.run?.started_at || 0,
    }
  }, [boardData?.run, boardMatrix.targetOrder.length, boardResults])

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span>{t('Degradation Test')}</span>
          <div className='flex items-center gap-2'>
            {canManage ? (
              <>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={inspectMutation.isPending}
                  onClick={() => inspectMutation.mutate()}
                >
                  {inspectMutation.isPending ? (
                    <Loader2 className='mr-1.5 size-4 animate-spin' />
                  ) : (
                    <RefreshCw className='mr-1.5 size-4' />
                  )}
                  {t('Run Inspection Now')}
                </Button>
                <Button
                  size='sm'
                  variant='outline'
                  render={
                    <Link
                      to='/system-settings/operations/$section'
                      params={{ section: 'model-lab' }}
                    />
                  }
                >
                  <Settings2 className='mr-1.5 size-4' />
                  {t('Manage Model Lab')}
                </Button>
              </>
            ) : null}
          </div>
        </div>
      </SectionPageLayout.Title>

      <SectionPageLayout.Content>
        {boardQuery.isLoading ? <LoadingState /> : null}
        {boardQuery.isError ? (
          <ErrorState
            description={
              boardQuery.error instanceof Error
                ? boardQuery.error.message
                : undefined
            }
            onRetry={() => void boardQuery.refetch()}
          />
        ) : null}
        {!boardQuery.isLoading && !boardQuery.isError ? (
          <Tabs
            value={effectiveTab}
            onValueChange={(val) =>
              setActiveTab(val === 'self_test' ? 'self_test' : 'board')
            }
            className='space-y-4'
          >
            <TabsList>
              {canBoard ? (
                <TabsTrigger value='board'>
                  <Activity className='mr-1.5 size-4' />
                  {t('Site Inspection Board')}
                </TabsTrigger>
              ) : null}
              {canSelfTest ? (
                <TabsTrigger value='self_test'>
                  <FlaskConical className='mr-1.5 size-4' />
                  {t('Online Self-Test')}
                </TabsTrigger>
              ) : null}
            </TabsList>

            {canBoard ? (
              <TabsContent value='board' className='space-y-4'>
                <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
                  <Card>
                    <CardHeader className='pb-2'>
                      <CardDescription>{t('Inspected Models')}</CardDescription>
                      <CardTitle className='text-2xl'>
                        {formatNumber(boardStats.modelCount, locale)}
                      </CardTitle>
                    </CardHeader>
                  </Card>
                  <Card>
                    <CardHeader className='pb-2'>
                      <CardDescription>{t('Average Score')}</CardDescription>
                      <CardTitle className='text-2xl'>
                        {boardStats.avgScore != null
                          ? formatNumber(
                              Math.round(boardStats.avgScore * 10) / 10,
                              locale
                            )
                          : '-'}
                      </CardTitle>
                    </CardHeader>
                  </Card>
                  <Card>
                    <CardHeader className='pb-2'>
                      <CardDescription>{t('Pass Rate')}</CardDescription>
                      <CardTitle className='text-2xl'>
                        {boardStats.passRate != null
                          ? `${formatNumber(
                              Math.round(boardStats.passRate * 10) / 10,
                              locale
                            )}%`
                          : '-'}
                      </CardTitle>
                    </CardHeader>
                  </Card>
                  <Card>
                    <CardHeader className='pb-2'>
                      <CardDescription>{t('Last Inspection')}</CardDescription>
                      <CardTitle className='text-sm font-medium'>
                        {boardStats.lastRunAt
                          ? new Date(
                              boardStats.lastRunAt * 1000
                            ).toLocaleString(locale)
                          : t('Never inspected')}
                      </CardTitle>
                    </CardHeader>
                  </Card>
                </div>

                {boardResults.length === 0 ? (
                  <EmptyState
                    bordered
                    icon={Sparkles}
                    title={t('No inspection data yet')}
                    description={t(
                      'Configure inspection targets in Model Lab settings and trigger an inspection to populate the board.'
                    )}
                  />
                ) : (
                  <>
                    <Card>
                      <CardHeader>
                        <CardTitle>{t('Degradation Score Matrix')}</CardTitle>
                        <CardDescription>
                          {t(
                            'Click any cell to inspect the full output, SVG render, and grading breakdown.'
                          )}
                        </CardDescription>
                      </CardHeader>
                      <CardContent className='overflow-x-auto'>
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>{t('Model')}</TableHead>
                              {boardMatrix.probeOrder.map((probeKey) => (
                                <TableHead key={probeKey}>
                                  {caseMap.get(probeKey)?.title ?? probeKey}
                                </TableHead>
                              ))}
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {boardMatrix.targetOrder.map((targetKey) => {
                              const meta = boardMatrix.targetMeta.get(targetKey)
                              return (
                                <TableRow key={targetKey}>
                                  <TableCell className='font-medium'>
                                    <div>{meta?.displayName ?? targetKey}</div>
                                    <div className='text-muted-foreground text-xs'>
                                      {meta?.modelName}
                                      {meta?.reasoningEffort
                                        ? ` · ${meta.reasoningEffort}`
                                        : ''}
                                    </div>
                                  </TableCell>
                                  {boardMatrix.probeOrder.map((probeKey) => {
                                    const cell = boardMatrix.cellMap.get(
                                      `${targetKey}::${probeKey}`
                                    )
                                    if (!cell) {
                                      return (
                                        <TableCell
                                          key={probeKey}
                                          className='text-muted-foreground'
                                        >
                                          -
                                        </TableCell>
                                      )
                                    }
                                    return (
                                      <TableCell key={probeKey}>
                                        <button
                                          type='button'
                                          onClick={() =>
                                            setSelectedResult(cell)
                                          }
                                          className='hover:bg-accent/50 flex flex-col items-start gap-1 rounded-md p-1.5 text-left transition-colors'
                                        >
                                          <div className='flex items-center gap-1.5'>
                                            <ResultStatusBadge
                                              status={cell.status}
                                            />
                                            {cell.score != null ? (
                                              <span className='text-xs font-semibold'>
                                                {formatNumber(
                                                  cell.score,
                                                  locale
                                                )}
                                              </span>
                                            ) : null}
                                          </div>
                                          <span className='text-muted-foreground text-[11px]'>
                                            {formatNumber(
                                              cell.latency_ms,
                                              locale
                                            )}{' '}
                                            ms
                                          </span>
                                        </button>
                                      </TableCell>
                                    )
                                  })}
                                </TableRow>
                              )
                            })}
                          </TableBody>
                        </Table>
                      </CardContent>
                    </Card>

                    {svgGalleryResults.length > 0 ? (
                      <Card>
                        <CardHeader>
                          <CardTitle>{t('Pelican SVG Gallery')}</CardTitle>
                          <CardDescription>
                            {t(
                              'Rendered inside an isolated sandboxed iframe with strict CSP and server-side XML sanitization.'
                            )}
                          </CardDescription>
                        </CardHeader>
                        <CardContent>
                          <div className='grid gap-4 md:grid-cols-2 xl:grid-cols-3'>
                            {svgGalleryResults.map((item) => (
                              <div
                                key={
                                  item.id ||
                                  `${item.target_public_id}-${item.probe_key}`
                                }
                                className='flex flex-col gap-2 rounded-xl border p-3'
                              >
                                <div className='flex items-center justify-between gap-2'>
                                  <div className='min-w-0'>
                                    <div className='truncate text-sm font-medium'>
                                      {item.display_name || item.model_name}
                                    </div>
                                    <div className='text-muted-foreground truncate text-xs'>
                                      {caseMap.get(item.probe_key)?.title ??
                                        item.probe_key}
                                    </div>
                                  </div>
                                  <div className='flex shrink-0 items-center gap-1.5'>
                                    <ResultStatusBadge status={item.status} />
                                    {item.score != null ? (
                                      <Badge variant='secondary'>
                                        {formatNumber(item.score, locale)}
                                      </Badge>
                                    ) : null}
                                  </div>
                                </div>
                                <SvgSandboxFrame
                                  svg={item.artifact_content ?? ''}
                                  title={`${item.model_name} - ${item.probe_key}`}
                                  heightClassName='h-56'
                                />
                                <div className='flex items-center justify-between gap-2'>
                                  <span className='text-muted-foreground truncate text-xs'>
                                    {item.summary}
                                  </span>
                                  <Button
                                    size='sm'
                                    variant='ghost'
                                    onClick={() => setSelectedResult(item)}
                                  >
                                    {t('Details')}
                                  </Button>
                                </div>
                              </div>
                            ))}
                          </div>
                        </CardContent>
                      </Card>
                    ) : null}
                  </>
                )}
              </TabsContent>
            ) : null}

            {canSelfTest ? (
              <TabsContent value='self_test' className='space-y-4'>
                <Card>
                  <CardHeader>
                    <CardTitle>{t('Run Degradation Self-Test')}</CardTitle>
                    <CardDescription>
                      {t(
                        'Self-tests call models through your own account and consume your normal quota according to site billing rules.'
                      )}
                    </CardDescription>
                  </CardHeader>
                  <CardContent className='space-y-5'>
                    <SelfTestTargetBar
                      group={group}
                      onGroupChange={setGroup}
                      model={model}
                      onModelChange={setModel}
                      reasoningEffort={reasoningEffort}
                      onReasoningEffortChange={setReasoningEffort}
                      disabled={isRunning}
                    />

                    <div className='space-y-2.5'>
                      <div className='flex flex-wrap items-center justify-between gap-2'>
                        <span className='text-sm font-medium'>
                          {t('Test Cases')} ({selectedCaseKeys.length}/
                          {selfTestCases.length})
                        </span>
                        <span className='text-muted-foreground text-xs'>
                          {t('Maximum {{count}} test cases per run', {
                            count: maxSelectedCaseCount,
                          })}
                        </span>
                        <div className='flex items-center gap-2'>
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            disabled={isRunning}
                            onClick={() =>
                              setSelectedCaseKeys(
                                selfTestCases
                                  .slice(0, maxSelectedCaseCount)
                                  .map((c) => c.case_key)
                              )
                            }
                          >
                            {t('Select All')}
                          </Button>
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            disabled={isRunning}
                            onClick={() => setSelectedCaseKeys([])}
                          >
                            {t('Clear')}
                          </Button>
                        </div>
                      </div>

                      <div className='grid gap-2.5 md:grid-cols-2'>
                        {selfTestCases.map((item) => {
                          const checked = selectedCaseKeys.includes(
                            item.case_key
                          )
                          return (
                            <label
                              key={item.case_key}
                              className='hover:bg-accent/40 flex cursor-pointer items-start gap-3 rounded-lg border p-3 transition-colors'
                            >
                              <Checkbox
                                checked={checked}
                                disabled={
                                  isRunning ||
                                  (!checked &&
                                    selectedCaseKeys.length >=
                                      maxSelectedCaseCount)
                                }
                                onCheckedChange={(val) =>
                                  toggleCaseKey(item.case_key, Boolean(val))
                                }
                              />
                              <div className='min-w-0 space-y-1'>
                                <div className='flex flex-wrap items-center gap-1.5'>
                                  <span className='text-sm font-medium'>
                                    {item.title}
                                  </span>
                                  <Badge
                                    variant='outline'
                                    className='text-[10px]'
                                  >
                                    {modelLabCategoryLabel(item.category, t)}
                                  </Badge>
                                </div>
                                {item.description ? (
                                  <p className='text-muted-foreground text-xs'>
                                    {item.description}
                                  </p>
                                ) : null}
                              </div>
                            </label>
                          )
                        })}
                      </div>
                    </div>

                    <div className='flex flex-wrap items-center gap-3'>
                      <Button
                        type='button'
                        disabled={
                          isRunning ||
                          !model.trim() ||
                          selectedCaseKeys.length === 0
                        }
                        onClick={() => void handleRunSelfTest()}
                      >
                        {isRunning ? (
                          <Loader2 className='mr-1.5 size-4 animate-spin' />
                        ) : (
                          <Play className='mr-1.5 size-4' />
                        )}
                        {isRunning
                          ? t('Running Self-Test...')
                          : t('Start Degradation Test')}
                      </Button>
                      {isRunning ? (
                        <Button
                          type='button'
                          variant='destructive'
                          onClick={handleStopSelfTest}
                        >
                          <Square className='mr-1.5 size-4' />
                          {t('Stop')}
                        </Button>
                      ) : null}
                    </div>
                  </CardContent>
                </Card>

                {Object.keys(liveProgress).length > 0 ? (
                  <div className='grid gap-4 md:grid-cols-2'>
                    {Object.values(liveProgress).map((item) => {
                      const caseMeta = caseMap.get(item.caseKey)
                      const res = item.result
                      return (
                        <Card key={item.caseKey}>
                          <CardHeader className='pb-3'>
                            <div className='flex items-center justify-between gap-2'>
                              <CardTitle className='text-base'>
                                {caseMeta?.title ?? item.caseKey}
                              </CardTitle>
                              {item.status === 'running' ? (
                                <Badge variant='secondary'>
                                  <Loader2 className='mr-1 size-3 animate-spin' />
                                  {t('Running')}
                                </Badge>
                              ) : null}
                              {item.status === 'pending' ? (
                                <Badge variant='outline'>{t('Queued')}</Badge>
                              ) : null}
                              {item.status === 'canceled' ? (
                                <Badge variant='outline'>{t('Canceled')}</Badge>
                              ) : null}
                              {res ? (
                                <ResultStatusBadge status={res.status} />
                              ) : null}
                              {!res && item.status === 'error' ? (
                                <Badge variant='destructive'>
                                  <AlertCircle className='mr-1 size-3' />
                                  {t('Error')}
                                </Badge>
                              ) : null}
                            </div>
                            {res?.summary ? (
                              <CardDescription>{res.summary}</CardDescription>
                            ) : null}
                            {!res?.summary && item.error ? (
                              <CardDescription className='text-destructive'>
                                {item.error}
                              </CardDescription>
                            ) : null}
                          </CardHeader>
                          {res ? (
                            <CardContent className='space-y-3'>
                              {res.artifact_type === 'svg' &&
                              res.artifact_content ? (
                                <SvgSandboxFrame
                                  svg={res.artifact_content}
                                  title={caseMeta?.title ?? item.caseKey}
                                  heightClassName='h-56'
                                />
                              ) : null}
                              {res.artifact_type !== 'svg' &&
                              res.artifact_content ? (
                                <pre className='bg-muted/50 max-h-40 overflow-auto rounded-lg border p-2.5 text-xs break-words whitespace-pre-wrap'>
                                  {res.artifact_content}
                                </pre>
                              ) : null}
                              <div className='flex items-center justify-between text-xs'>
                                <div className='text-muted-foreground flex items-center gap-3'>
                                  {res.score != null ? (
                                    <span className='text-foreground flex items-center gap-1 font-medium'>
                                      <CheckCircle2 className='size-3.5 text-emerald-500' />
                                      {t('Score')}:{' '}
                                      {formatNumber(res.score, locale)}
                                    </span>
                                  ) : null}
                                  <span>
                                    {formatNumber(res.latency_ms, locale)} ms
                                  </span>
                                </div>
                                <Button
                                  size='sm'
                                  variant='ghost'
                                  onClick={() => setSelectedResult(res)}
                                >
                                  {t('Details')}
                                </Button>
                              </div>
                            </CardContent>
                          ) : null}
                        </Card>
                      )
                    })}
                  </div>
                ) : null}

                <div className='space-y-3'>
                  <h3 className='text-base font-semibold'>
                    {t('My Self-Test History')}
                  </h3>
                  {historyQuery.isError ? (
                    <ErrorState
                      description={
                        historyQuery.error instanceof Error
                          ? historyQuery.error.message
                          : undefined
                      }
                      onRetry={() => void historyQuery.refetch()}
                    />
                  ) : null}
                  {!historyQuery.isError && historyQuery.isLoading ? (
                    <LoadingState />
                  ) : null}
                  {!historyQuery.isError && !historyQuery.isLoading ? (
                    <SelfTestHistoryList
                      suite='degradation'
                      items={historyQuery.data ?? []}
                      onSelectResult={setSelectedResult}
                    />
                  ) : null}
                </div>
              </TabsContent>
            ) : null}
          </Tabs>
        ) : null}

        <DegradationResultDetailDialog
          result={selectedResult}
          caseMap={caseMap}
          onClose={() => setSelectedResult(null)}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
