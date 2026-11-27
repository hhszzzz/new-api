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
  Fingerprint,
  Info,
  Loader2,
  Play,
  RefreshCw,
  Settings2,
  Square,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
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
  getModelLabSelfTestHistory,
  streamModelLabSelfTest,
  triggerModelLabInspect,
} from '../api'
import { FingerprintVerdictBadge } from '../components/result-status-badge'
import { SelfTestHistoryList } from '../components/self-test-history-list'
import { SelfTestTargetBar } from '../components/self-test-target-bar'
import { modelLabSampleStateLabel } from '../lib/display'
import { settleFingerprintSamples } from '../lib/live-progress'
import type {
  BoardResultDTO,
  FingerprintCandidate,
  FingerprintDetails,
  FingerprintSampleRecord,
  ModelLabProgressEvent,
} from '../types'

function asFingerprintDetails(
  details: BoardResultDTO['details']
): FingerprintDetails | null {
  if (!details || typeof details !== 'object') return null
  return details as FingerprintDetails
}

const EMPTY_BOARD_RESULTS: BoardResultDTO[] = []

function CandidateBars(props: {
  candidates: FingerprintCandidate[]
  maxItems?: number
  locale?: string
}) {
  const list = props.candidates.slice(0, props.maxItems ?? 6)
  if (list.length === 0) return null

  return (
    <div className='space-y-2'>
      {list.map((cand) => {
        const pct =
          cand.probability != null
            ? Math.max(0, Math.min(100, cand.probability * 100))
            : Math.max(0, Math.min(100, cand.score * 100))
        return (
          <div key={cand.model} className='space-y-1'>
            <div className='flex items-center justify-between gap-2 text-xs'>
              <span className='truncate font-medium'>
                {cand.display_name || cand.model}
                {cand.family_name ? (
                  <span className='text-muted-foreground ml-1 font-normal'>
                    ({cand.family_name})
                  </span>
                ) : null}
              </span>
              <span className='shrink-0 tabular-nums'>
                {formatNumber(Math.round(pct * 10) / 10, props.locale)}%
              </span>
            </div>
            <div className='bg-muted h-1.5 w-full overflow-hidden rounded-full'>
              <div
                className='bg-primary h-full rounded-full transition-all'
                style={{ width: `${Math.max(2, pct)}%` }}
              />
            </div>
          </div>
        )
      })}
    </div>
  )
}

function FingerprintDetailDialog(props: {
  result: BoardResultDTO | null
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const res = props.result
  const details = res ? asFingerprintDetails(res.details) : null
  const jsonReport = useMemo(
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
                <DialogTitle>{res.display_name || res.model_name}</DialogTitle>
                <div className='flex items-center gap-2'>
                  <FingerprintVerdictBadge verdict={res.verdict} />
                  <CopyButton
                    value={jsonReport}
                    size='sm'
                    variant='outline'
                    tooltip={t('Copy JSON report')}
                  >
                    <span className='ml-1 text-xs'>{t('Copy JSON')}</span>
                  </CopyButton>
                </div>
              </div>
              <DialogDescription>
                {res.summary || t('Fingerprint analysis report')}
              </DialogDescription>
            </DialogHeader>

            <div className='space-y-4'>
              <div className='grid grid-cols-2 gap-3 sm:grid-cols-4'>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Claimed Model')}
                  </div>
                  <div className='mt-0.5 truncate text-sm font-semibold'>
                    {res.model_name}
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Predicted Identity')}
                  </div>
                  <div className='mt-0.5 truncate text-sm font-semibold'>
                    {details?.prediction_name || res.detected_model || '-'}
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Confidence')}
                  </div>
                  <div className='mt-0.5 text-sm font-semibold'>
                    {res.confidence != null
                      ? `${formatNumber(
                          Math.round(res.confidence * 1000) / 10,
                          locale
                        )}%`
                      : '-'}
                  </div>
                </div>
                <div className='rounded-lg border p-2.5'>
                  <div className='text-muted-foreground text-xs'>
                    {t('Latency')}
                  </div>
                  <div className='mt-0.5 text-sm font-semibold'>
                    {formatNumber(res.latency_ms, locale)} ms
                  </div>
                </div>
              </div>

              {details?.candidates && details.candidates.length > 0 ? (
                <div className='space-y-2 rounded-lg border p-3'>
                  <div className='text-sm font-medium'>
                    {t('Candidate Probability Distribution')}
                  </div>
                  <CandidateBars
                    candidates={details.candidates}
                    maxItems={8}
                    locale={locale}
                  />
                </div>
              ) : null}

              {details?.tokenizer_probe ? (
                <div className='space-y-2 rounded-lg border p-3'>
                  <div className='flex items-center justify-between'>
                    <span className='text-sm font-medium'>
                      {t('Tokenizer Auxiliary Probe')}
                    </span>
                    {details.tokenizer_probe.top_family ? (
                      <Badge variant='secondary'>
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
                    <div className='grid gap-2 sm:grid-cols-3'>
                      {details.tokenizer_probe.candidates
                        .slice(0, 6)
                        .map((item) => (
                          <div
                            key={item.family}
                            className='flex items-center justify-between rounded-md border px-2.5 py-1.5 text-xs'
                          >
                            <span className='font-medium'>{item.family}</span>
                            <span className='text-muted-foreground tabular-nums'>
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

              {details?.samples && details.samples.length > 0 ? (
                <div className='space-y-2'>
                  <div className='text-sm font-medium'>
                    {t('Sampling Details')}
                  </div>
                  <div className='grid gap-2 sm:grid-cols-3'>
                    {details.samples.map((s) => (
                      <div
                        key={s.index}
                        className='rounded-lg border p-2.5 text-xs'
                      >
                        <div className='flex items-center justify-between'>
                          <span className='font-medium'>
                            {t('Sample #{{num}}', { num: s.index })}
                          </span>
                          <Badge variant='outline'>
                            {modelLabSampleStateLabel(s.state, t)}
                          </Badge>
                        </div>
                        <div className='text-muted-foreground mt-1.5 space-y-0.5'>
                          <div>
                            {t('Parsed numbers')}: {s.parsed_count}/
                            {s.expected_count}
                          </div>
                          <div>
                            {t('Latency')}: {formatNumber(s.latency_ms, locale)}{' '}
                            ms
                          </div>
                          {s.upstream_model ? (
                            <div className='truncate'>
                              {t('Upstream model')}: {s.upstream_model}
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
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}

export function FingerprintTestPage() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const boardQuery = useQuery({
    queryKey: ['model-lab', 'board', 'fingerprint'],
    queryFn: () => getModelLabBoard('fingerprint'),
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
    queryKey: ['model-lab', 'history', 'fingerprint'],
    queryFn: () => getModelLabSelfTestHistory('fingerprint', 20),
    enabled: canSelfTest && effectiveTab === 'self_test',
  })

  const inspectMutation = useMutation({
    mutationFn: () => triggerModelLabInspect('fingerprint'),
    onSuccess: (data) => {
      toast.success(
        t('Inspection task queued ({{taskId}})', { taskId: data.task_id })
      )
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'board', 'fingerprint'],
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
  const [samplesOverride, setSamplesOverride] = useState<number | null>(null)
  const [strictOverride, setStrictOverride] = useState<boolean | null>(null)
  const [includeTokenizerProbeOverride, setIncludeTokenizerProbeOverride] =
    useState<boolean | null>(null)
  const samples = samplesOverride ?? boardData?.limits?.lmfp_samples ?? 3
  const strict = strictOverride ?? Boolean(boardData?.limits?.lmfp_strict)
  const includeTokenizerProbe =
    includeTokenizerProbeOverride ??
    Boolean(boardData?.limits?.tokenizer_probe_default)
  const [isRunning, setIsRunning] = useState(false)
  const [liveSamples, setLiveSamples] = useState<
    Record<number, FingerprintSampleRecord>
  >({})
  const [liveResult, setLiveResult] = useState<BoardResultDTO | null>(null)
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

  const handleStopSelfTest = useCallback(() => {
    abortRef.current?.abort()
  }, [])

  const handleRunSelfTest = useCallback(async () => {
    if (!model.trim()) {
      toast.error(t('Please select or enter a model'))
      return
    }
    abortRef.current?.abort()
    const controller = new AbortController()
    abortRef.current = controller
    setIsRunning(true)
    setLiveResult(null)

    const initialSamples: Record<number, FingerprintSampleRecord> = {}
    for (let idx = 1; idx <= samples; idx++) {
      initialSamples[idx] = {
        index: idx,
        challenge_id: '',
        expected_count: 0,
        parsed_count: 0,
        state: 'queued',
        latency_ms: 0,
        first_byte_ms: 0,
        prompt_tokens: 0,
        completion_tokens: 0,
        quota_used: 0,
      }
    }
    setLiveSamples(initialSamples)

    const onEvent = (event: ModelLabProgressEvent) => {
      if (event.type === 'sample_update' && event.data) {
        const rec = event.data as FingerprintSampleRecord
        if (rec && typeof rec.index === 'number') {
          setLiveSamples((prev) => ({
            ...prev,
            [rec.index]: rec,
          }))
        }
      } else if (event.type === 'probe_done' && event.data) {
        setLiveResult(event.data as BoardResultDTO)
      } else if (event.type === 'error') {
        toast.error(t(event.message || 'Fingerprint test encountered an error'))
      }
    }

    try {
      await streamModelLabSelfTest({
        suite: 'fingerprint',
        body: {
          group,
          model: model.trim(),
          reasoning_effort: reasoningEffort,
          samples,
          strict,
          tokenizer_probe_enabled: includeTokenizerProbe,
        },
        signal: controller.signal,
        onEvent,
      })
    } catch (err) {
      if ((err as Error)?.name !== 'AbortError') {
        handleServerError(err, t('Failed to run fingerprint self-test'))
      }
    } finally {
      if (abortRef.current === controller) {
        setLiveSamples((prev) =>
          settleFingerprintSamples(
            prev,
            controller.signal.aborted ? 'canceled' : 'failed'
          )
        )
        void queryClient.invalidateQueries({
          queryKey: ['model-lab', 'history', 'fingerprint'],
        })
        setIsRunning(false)
        abortRef.current = null
      }
    }
  }, [
    group,
    includeTokenizerProbe,
    model,
    queryClient,
    reasoningEffort,
    samples,
    strict,
    t,
  ])

  const boardResults = boardData?.results ?? EMPTY_BOARD_RESULTS
  const boardStats = useMemo(() => {
    let matched = 0
    let mismatched = 0
    for (const res of boardResults) {
      if (res.verdict === 'match' || res.verdict === 'family_match') matched++
      if (res.verdict === 'mismatch') mismatched++
    }
    return {
      total: boardResults.length,
      matched,
      mismatched,
      bankBuiltAt: boardData?.bank_built_at || boardData?.run?.bank_built_at,
    }
  }, [boardData?.bank_built_at, boardData?.run?.bank_built_at, boardResults])

  const liveDetails = liveResult
    ? asFingerprintDetails(liveResult.details)
    : null
  const liveReportJSON = useMemo(
    () => (liveResult ? JSON.stringify(liveResult, null, 2) : ''),
    [liveResult]
  )

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <span>{t('Fingerprint Detection')}</span>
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
        <div className='space-y-4'>
          <Alert>
            <Info className='size-4' aria-hidden='true' />
            <AlertTitle>{t('Closed-set probabilistic reference')}</AlertTitle>
            <AlertDescription>
              {t(
                'Fingerprint detection compares first-instinct integer distributions against the lm-detector reference bank (plus optional tokenizer signals). New releases, quantized checkpoints, or reasoning modes not yet in the bank may yield inconclusive or family-level verdicts.'
              )}
            </AlertDescription>
          </Alert>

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
                    <Fingerprint className='mr-1.5 size-4' />
                    {t('Online Self-Test')}
                  </TabsTrigger>
                ) : null}
              </TabsList>

              {canBoard ? (
                <TabsContent value='board' className='space-y-4'>
                  <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
                    <Card>
                      <CardHeader className='pb-2'>
                        <CardDescription>
                          {t('Inspected Models')}
                        </CardDescription>
                        <CardTitle className='text-2xl'>
                          {formatNumber(boardStats.total, locale)}
                        </CardTitle>
                      </CardHeader>
                    </Card>
                    <Card>
                      <CardHeader className='pb-2'>
                        <CardDescription>
                          {t('Matched / Same Family')}
                        </CardDescription>
                        <CardTitle className='text-2xl'>
                          {formatNumber(boardStats.matched, locale)}
                        </CardTitle>
                      </CardHeader>
                    </Card>
                    <Card>
                      <CardHeader className='pb-2'>
                        <CardDescription>
                          {t('Suspected Mismatch')}
                        </CardDescription>
                        <CardTitle className='text-2xl'>
                          {formatNumber(boardStats.mismatched, locale)}
                        </CardTitle>
                      </CardHeader>
                    </Card>
                    <Card>
                      <CardHeader className='pb-2'>
                        <CardDescription>
                          {t('Reference Bank Version')}
                        </CardDescription>
                        <CardTitle className='text-sm font-medium'>
                          {boardStats.bankBuiltAt || t('Not loaded')}
                        </CardTitle>
                      </CardHeader>
                    </Card>
                  </div>

                  {boardResults.length === 0 ? (
                    <EmptyState
                      bordered
                      icon={Fingerprint}
                      title={t('No fingerprint inspection data yet')}
                      description={t(
                        'Configure inspection targets with the fingerprint suite enabled and run an inspection.'
                      )}
                    />
                  ) : (
                    <Card>
                      <CardHeader>
                        <CardTitle>
                          {t('Model Identity Verification')}
                        </CardTitle>
                        <CardDescription>
                          {t(
                            'Compare claimed model IDs against the most probable fingerprint identity in the reference bank.'
                          )}
                        </CardDescription>
                      </CardHeader>
                      <CardContent className='overflow-x-auto'>
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>{t('Claimed Model')}</TableHead>
                              <TableHead>{t('Predicted Identity')}</TableHead>
                              <TableHead>{t('Verdict')}</TableHead>
                              <TableHead>{t('Confidence')}</TableHead>
                              <TableHead>{t('Top Candidates')}</TableHead>
                              <TableHead>{t('Tokenizer')}</TableHead>
                              <TableHead className='text-right'>
                                {t('Actions')}
                              </TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {boardResults.map((res) => {
                              const details = asFingerprintDetails(res.details)
                              const topCands = (
                                details?.candidates ?? []
                              ).slice(0, 3)
                              return (
                                <TableRow
                                  key={
                                    res.id || `${res.run_id}-${res.model_name}`
                                  }
                                >
                                  <TableCell className='font-medium'>
                                    <div>
                                      {res.display_name || res.model_name}
                                    </div>
                                    <div className='text-muted-foreground text-xs'>
                                      {res.model_name}
                                    </div>
                                  </TableCell>
                                  <TableCell>
                                    {details?.prediction_name ||
                                      res.detected_model ||
                                      '-'}
                                  </TableCell>
                                  <TableCell>
                                    <FingerprintVerdictBadge
                                      verdict={res.verdict}
                                    />
                                  </TableCell>
                                  <TableCell className='tabular-nums'>
                                    {res.confidence != null
                                      ? `${formatNumber(
                                          Math.round(res.confidence * 1000) /
                                            10,
                                          locale
                                        )}%`
                                      : '-'}
                                  </TableCell>
                                  <TableCell className='min-w-52'>
                                    {topCands.length > 0 ? (
                                      <CandidateBars
                                        candidates={topCands}
                                        maxItems={3}
                                        locale={locale}
                                      />
                                    ) : (
                                      <span className='text-muted-foreground text-xs'>
                                        -
                                      </span>
                                    )}
                                  </TableCell>
                                  <TableCell>
                                    {details?.tokenizer_probe?.top_family ? (
                                      <Badge variant='outline'>
                                        {details.tokenizer_probe.top_family}
                                      </Badge>
                                    ) : (
                                      <span className='text-muted-foreground text-xs'>
                                        -
                                      </span>
                                    )}
                                  </TableCell>
                                  <TableCell className='text-right'>
                                    <Button
                                      size='sm'
                                      variant='ghost'
                                      onClick={() => setSelectedResult(res)}
                                    >
                                      {t('Details')}
                                    </Button>
                                  </TableCell>
                                </TableRow>
                              )
                            })}
                          </TableBody>
                        </Table>
                      </CardContent>
                    </Card>
                  )}
                </TabsContent>
              ) : null}

              {canSelfTest ? (
                <TabsContent value='self_test' className='space-y-4'>
                  <Card>
                    <CardHeader>
                      <CardTitle>{t('Run Fingerprint Self-Test')}</CardTitle>
                      <CardDescription>
                        {t(
                          'Samples are executed via your own account and billed according to normal site pricing.'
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

                      <div className='grid gap-4 md:grid-cols-3'>
                        <div className='space-y-1.5'>
                          <Label htmlFor='fp-samples-select'>
                            {t('Samples')}
                          </Label>
                          <Select
                            value={String(samples)}
                            onValueChange={(val) => {
                              const nextSamples = Number(val) || 3
                              setSamplesOverride(nextSamples)
                              if (nextSamples < 3) setStrictOverride(false)
                            }}
                            disabled={isRunning}
                          >
                            <SelectTrigger id='fp-samples-select'>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {[1, 2, 3].map((n) => (
                                <SelectItem key={n} value={String(n)}>
                                  {t('{{count}} samples', { count: n })}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </div>

                        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                          <div className='space-y-0.5'>
                            <Label htmlFor='fp-strict-switch'>
                              {t('Strict Mode')}
                            </Label>
                            <p className='text-muted-foreground text-xs'>
                              {t('Require higher confidence before deciding')}
                            </p>
                          </div>
                          <Switch
                            id='fp-strict-switch'
                            checked={strict}
                            disabled={isRunning || samples < 3}
                            onCheckedChange={setStrictOverride}
                          />
                        </div>

                        <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                          <div className='space-y-0.5'>
                            <Label htmlFor='fp-tokenizer-switch'>
                              {t('Tokenizer Auxiliary Probe')}
                            </Label>
                            <p className='text-muted-foreground text-xs'>
                              {t(
                                'Sends 7 minimal prompts (max_tokens=1) to fingerprint tokenizer family'
                              )}
                            </p>
                          </div>
                          <Switch
                            id='fp-tokenizer-switch'
                            checked={includeTokenizerProbe}
                            disabled={isRunning}
                            onCheckedChange={setIncludeTokenizerProbeOverride}
                          />
                        </div>
                      </div>

                      <div className='flex flex-wrap items-center gap-3'>
                        <Button
                          type='button'
                          disabled={isRunning || !model.trim()}
                          onClick={() => void handleRunSelfTest()}
                        >
                          {isRunning ? (
                            <Loader2 className='mr-1.5 size-4 animate-spin' />
                          ) : (
                            <Play className='mr-1.5 size-4' />
                          )}
                          {isRunning
                            ? t('Detecting Fingerprint...')
                            : t('Start Fingerprint Detection')}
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

                  {Object.keys(liveSamples).length > 0 ? (
                    <div className='grid gap-3 sm:grid-cols-2 lg:grid-cols-3'>
                      {Object.values(liveSamples)
                        .sort((a, b) => a.index - b.index)
                        .map((s) => (
                          <Card key={s.index}>
                            <CardContent className='space-y-2 p-4'>
                              <div className='flex items-center justify-between'>
                                <span className='text-sm font-medium'>
                                  {t('Sample #{{num}}', { num: s.index })}
                                </span>
                                <Badge variant='outline'>
                                  {s.state === 'waiting' ? (
                                    <Loader2 className='mr-1 size-3 animate-spin' />
                                  ) : null}
                                  {modelLabSampleStateLabel(s.state, t)}
                                </Badge>
                              </div>
                              <div className='text-muted-foreground space-y-1 text-xs'>
                                <div>
                                  {t('Parsed numbers')}: {s.parsed_count}/
                                  {s.expected_count || '-'}
                                </div>
                                <div>
                                  {t('Latency')}:{' '}
                                  {formatNumber(s.latency_ms, locale)} ms
                                </div>
                                {s.error_message ? (
                                  <div className='text-destructive'>
                                    {s.error_message}
                                  </div>
                                ) : null}
                              </div>
                            </CardContent>
                          </Card>
                        ))}
                    </div>
                  ) : null}

                  {liveResult ? (
                    <Card>
                      <CardHeader>
                        <div className='flex flex-wrap items-center justify-between gap-2'>
                          <div className='flex items-center gap-2'>
                            <CardTitle>{t('Detection Result')}</CardTitle>
                            <FingerprintVerdictBadge
                              verdict={liveResult.verdict}
                            />
                          </div>
                          <CopyButton
                            value={liveReportJSON}
                            size='sm'
                            variant='outline'
                            tooltip={t('Copy JSON report')}
                          >
                            <span className='ml-1 text-xs'>
                              {t('Copy JSON')}
                            </span>
                          </CopyButton>
                        </div>
                        <CardDescription>{liveResult.summary}</CardDescription>
                      </CardHeader>
                      <CardContent className='space-y-4'>
                        {liveDetails?.candidates &&
                        liveDetails.candidates.length > 0 ? (
                          <CandidateBars
                            candidates={liveDetails.candidates}
                            maxItems={8}
                            locale={locale}
                          />
                        ) : null}
                        {liveDetails?.tokenizer_probe ? (
                          <div className='rounded-lg border p-3 text-xs'>
                            <div className='flex items-center justify-between'>
                              <span className='font-medium'>
                                {t('Tokenizer Auxiliary Probe')}
                              </span>
                              <Badge variant='secondary'>
                                {liveDetails.tokenizer_probe.top_family || '-'}
                              </Badge>
                            </div>
                            {liveDetails.tokenizer_probe.note ? (
                              <p className='text-muted-foreground mt-1'>
                                {liveDetails.tokenizer_probe.note}
                              </p>
                            ) : null}
                          </div>
                        ) : null}
                      </CardContent>
                    </Card>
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
                        suite='fingerprint'
                        items={historyQuery.data ?? []}
                        onSelectResult={setSelectedResult}
                      />
                    ) : null}
                  </div>
                </TabsContent>
              ) : null}
            </Tabs>
          ) : null}
        </div>

        <FingerprintDetailDialog
          result={selectedResult}
          onClose={() => setSelectedResult(null)}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
