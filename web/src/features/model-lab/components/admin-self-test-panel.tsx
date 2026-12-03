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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertCircle,
  CheckCircle2,
  Fingerprint,
  FlaskConical,
  Loader2,
  Play,
  Square,
  XCircle,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Response } from '@/components/ai-elements/response'
import { CopyButton } from '@/components/copy-button'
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
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { cn } from '@/lib/utils'

import {
  getModelLabCases,
  getModelLabSelfTestHistory,
  streamModelLabSelfTest,
} from '../api'
import {
  modelLabCaseTitle,
  modelLabCategoryLabel,
  modelLabProbeLabel,
  modelLabSampleStateLabel,
} from '../lib/display'
import {
  settleFingerprintSamples,
  settleLiveCaseProgress,
  type LiveCaseProgress,
} from '../lib/live-progress'
import type {
  BoardResultDTO,
  FingerprintDetails,
  FingerprintSampleRecord,
  ModelLabProgressEvent,
  ModelLabSetting,
} from '../types'
import { CandidateBars } from './candidate-bars'
import {
  FingerprintVerdictBadge,
  ResultStatusBadge,
} from './result-status-badge'
import { SelfTestHistoryList } from './self-test-history-list'
import { SelfTestTargetBar } from './self-test-target-bar'
import { SvgSandboxFrame } from './svg-sandbox-frame'

function asFingerprintDetails(
  details: BoardResultDTO['details']
): FingerprintDetails | null {
  if (!details || typeof details !== 'object') return null
  return details as FingerprintDetails
}

function LiveCaseStatusIcon(props: { item: LiveCaseProgress }) {
  if (props.item.status === 'running') {
    return <Loader2 className='text-primary size-3.5 animate-spin' />
  }
  if (props.item.status === 'done' && props.item.result?.status === 'passed') {
    return <CheckCircle2 className='size-3.5 text-emerald-500' />
  }
  if (
    props.item.status === 'error' ||
    props.item.result?.status === 'failed'
  ) {
    return <XCircle className='text-destructive size-3.5' />
  }
  return <AlertCircle className='text-muted-foreground size-3.5' />
}

export type AdminSelfTestPanelProps = {
  settings: ModelLabSetting | null
}

export function AdminSelfTestPanel(props: AdminSelfTestPanelProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()

  const [suite, setSuite] = useState<'degradation' | 'fingerprint'>(
    'degradation'
  )

  // Shared target selection
  const [group, setGroup] = useState('')
  const [model, setModel] = useState('')
  const [reasoningEffort, setReasoningEffort] = useState('')

  // Degradation state
  const casesQuery = useQuery({
    queryKey: ['model-lab', 'cases'],
    queryFn: getModelLabCases,
    retry: false,
  })
  const degHistoryQuery = useQuery({
    queryKey: ['model-lab', 'history', 'degradation'],
    queryFn: () => getModelLabSelfTestHistory('degradation', 15),
    enabled: suite === 'degradation',
    retry: false,
  })
  const fpHistoryQuery = useQuery({
    queryKey: ['model-lab', 'history', 'fingerprint'],
    queryFn: () => getModelLabSelfTestHistory('fingerprint', 15),
    enabled: suite === 'fingerprint',
    retry: false,
  })

  const selfTestCases = useMemo(
    () =>
      (casesQuery.data ?? []).filter(
        (item) => item.enabled && item.allow_self_test
      ),
    [casesQuery.data]
  )
  const maxCases = 10
  const caseKeySet = useMemo(
    () => new Set(selfTestCases.map((item) => item.case_key)),
    [selfTestCases]
  )
  const [selectedCaseKeysState, setSelectedCaseKeys] = useState<
    string[] | null
  >(null)
  const selectedCaseKeys =
    selectedCaseKeysState === null
      ? selfTestCases.slice(0, maxCases).map((item) => item.case_key)
      : selectedCaseKeysState
          .filter((key) => caseKeySet.has(key))
          .slice(0, maxCases)

  const [degRunning, setDegRunning] = useState(false)
  const [liveProgress, setLiveProgress] = useState<
    Record<string, LiveCaseProgress>
  >({})
  const degAbortRef = useRef<AbortController | null>(null)

  // Fingerprint state
  const [samplesOverride, setSamplesOverride] = useState<number | null>(null)
  const [strictOverride, setStrictOverride] = useState<boolean | null>(null)
  const [tokenizerOverride, setTokenizerOverride] = useState<boolean | null>(
    null
  )
  const samples = samplesOverride ?? props.settings?.lmfp_samples ?? 3
  const strict = strictOverride ?? Boolean(props.settings?.lmfp_strict)
  const includeTokenizerProbe =
    tokenizerOverride ?? Boolean(props.settings?.tokenizer_probe_enabled)

  const [fpRunning, setFpRunning] = useState(false)
  const [liveSamples, setLiveSamples] = useState<
    Record<number, FingerprintSampleRecord>
  >({})
  const [liveFpResult, setLiveFpResult] = useState<BoardResultDTO | null>(null)
  const [selectedHistoryResult, setSelectedHistoryResult] =
    useState<BoardResultDTO | null>(null)
  const fpAbortRef = useRef<AbortController | null>(null)

  useEffect(
    () => () => {
      degAbortRef.current?.abort()
      fpAbortRef.current?.abort()
    },
    []
  )

  const toggleCaseKey = useCallback(
    (caseKey: string, checked: boolean) => {
      setSelectedCaseKeys((prev) => {
        const current = (prev ?? selfTestCases.map((item) => item.case_key))
          .filter((key) => caseKeySet.has(key))
          .slice(0, maxCases)
        if (checked) {
          if (current.length >= maxCases) return current
          return current.includes(caseKey) ? current : [...current, caseKey]
        }
        return current.filter((k) => k !== caseKey)
      })
    },
    [caseKeySet, selfTestCases]
  )

  const handleRunDegradation = useCallback(async () => {
    if (!model.trim()) {
      toast.error(t('Please select or enter a model'))
      return
    }
    if (selectedCaseKeys.length === 0) {
      toast.error(t('Please select at least one test case'))
      return
    }
    degAbortRef.current?.abort()
    const controller = new AbortController()
    degAbortRef.current = controller
    setDegRunning(true)

    const initial: Record<string, LiveCaseProgress> = {}
    for (const key of selectedCaseKeys) {
      initial[key] = { caseKey: key, status: 'pending' }
    }
    setLiveProgress(initial)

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
        onEvent: (event: ModelLabProgressEvent) => {
          const key = event.key
          if (event.type === 'probe_started' && key) {
            setLiveProgress((prev) => ({
              ...prev,
              [key]: { ...(prev[key] ?? { caseKey: key }), status: 'running' },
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
        },
      })
    } catch (err) {
      if ((err as Error)?.name !== 'AbortError') {
        handleServerError(err, t('Failed to run degradation self-test'))
      }
    } finally {
      if (degAbortRef.current === controller) {
        setLiveProgress((prev) =>
          settleLiveCaseProgress(
            prev,
            controller.signal.aborted ? 'canceled' : 'error'
          )
        )
        void queryClient.invalidateQueries({
          queryKey: ['model-lab', 'history', 'degradation'],
        })
        setDegRunning(false)
        degAbortRef.current = null
      }
    }
  }, [group, model, queryClient, reasoningEffort, selectedCaseKeys, t])

  const handleRunFingerprint = useCallback(async () => {
    if (!model.trim()) {
      toast.error(t('Please select or enter a model'))
      return
    }
    fpAbortRef.current?.abort()
    const controller = new AbortController()
    fpAbortRef.current = controller
    setFpRunning(true)
    setLiveFpResult(null)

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
        onEvent: (event: ModelLabProgressEvent) => {
          if (event.type === 'sample_update' && event.data) {
            const rec = event.data as FingerprintSampleRecord
            if (rec && typeof rec.index === 'number') {
              setLiveSamples((prev) => ({ ...prev, [rec.index]: rec }))
            }
          } else if (event.type === 'probe_done' && event.data) {
            setLiveFpResult(event.data as BoardResultDTO)
          } else if (event.type === 'error') {
            toast.error(
              t(event.message || 'Fingerprint test encountered an error')
            )
          }
        },
      })
    } catch (err) {
      if ((err as Error)?.name !== 'AbortError') {
        handleServerError(err, t('Failed to run fingerprint self-test'))
      }
    } finally {
      if (fpAbortRef.current === controller) {
        setLiveSamples((prev) =>
          settleFingerprintSamples(
            prev,
            controller.signal.aborted ? 'canceled' : 'failed'
          )
        )
        void queryClient.invalidateQueries({
          queryKey: ['model-lab', 'history', 'fingerprint'],
        })
        setFpRunning(false)
        fpAbortRef.current = null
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

  const liveFpDetails = liveFpResult
    ? asFingerprintDetails(liveFpResult.details)
    : null
  const liveFpReportJSON = useMemo(
    () => (liveFpResult ? JSON.stringify(liveFpResult, null, 2) : ''),
    [liveFpResult]
  )
  const historyFpDetails =
    selectedHistoryResult?.suite === 'fingerprint'
      ? asFingerprintDetails(selectedHistoryResult.details)
      : null
  const historyReportJSON = useMemo(
    () =>
      selectedHistoryResult
        ? JSON.stringify(selectedHistoryResult, null, 2)
        : '',
    [selectedHistoryResult]
  )

  return (
    <Card>
      <CardHeader>
        <CardTitle className='text-base'>
          {t('Admin Online Self-Test')}
        </CardTitle>
        <CardDescription>
          {t(
            'Run on-demand degradation or fingerprint probes directly as an administrator without exposing self-test controls on the public board.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-4'>
        <SelfTestTargetBar
          group={group}
          model={model}
          reasoningEffort={reasoningEffort}
          disabled={degRunning || fpRunning}
          onGroupChange={setGroup}
          onModelChange={setModel}
          onReasoningEffortChange={setReasoningEffort}
        />

        <Tabs
          value={suite}
          onValueChange={(val) =>
            setSuite(val === 'fingerprint' ? 'fingerprint' : 'degradation')
          }
          className='space-y-4'
        >
          <TabsList>
            <TabsTrigger value='degradation'>
              <FlaskConical className='mr-1.5 size-4' />
              {t('Degradation Test')}
            </TabsTrigger>
            <TabsTrigger value='fingerprint'>
              <Fingerprint className='mr-1.5 size-4' />
              {t('Fingerprint Detection')}
            </TabsTrigger>
          </TabsList>

          <TabsContent value='degradation' className='space-y-4'>
            <div className='space-y-2'>
              <div className='flex items-center justify-between text-xs'>
                <span className='font-medium'>{t('Test Cases')}</span>
                <span className='text-muted-foreground tabular-nums'>
                  {selectedCaseKeys.length}/{selfTestCases.length}
                </span>
              </div>
              <div className='grid gap-2 sm:grid-cols-2'>
                {selfTestCases.map((item) => {
                  const checked = selectedCaseKeys.includes(item.case_key)
                  return (
                    <label
                      key={item.case_key}
                      className={cn(
                        'flex cursor-pointer items-start gap-2.5 rounded-lg border px-3 py-2.5 transition-colors',
                        checked
                          ? 'border-foreground/20 bg-muted/40'
                          : 'hover:bg-muted/20'
                      )}
                    >
                      <Checkbox
                        checked={checked}
                        disabled={degRunning}
                        onCheckedChange={(val) =>
                          toggleCaseKey(item.case_key, val === true)
                        }
                        className='mt-0.5'
                      />
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center justify-between gap-2 text-xs'>
                          <span className='truncate font-medium'>
                            {modelLabCaseTitle(item.title, t)}
                          </span>
                          <span className='text-muted-foreground shrink-0'>
                            {modelLabCategoryLabel(item.category, t)}
                          </span>
                        </div>
                      </div>
                    </label>
                  )
                })}
              </div>
            </div>

            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                disabled={degRunning || !model.trim()}
                onClick={() => void handleRunDegradation()}
              >
                {degRunning ? (
                  <Loader2 className='mr-1.5 size-4 animate-spin' />
                ) : (
                  <Play className='mr-1.5 size-4' />
                )}
                {degRunning ? t('Running Self-Test...') : t('Start Self-Test')}
              </Button>
              {degRunning ? (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() => degAbortRef.current?.abort()}
                >
                  <Square className='mr-1.5 size-3.5' />
                  {t('Stop')}
                </Button>
              ) : null}
            </div>

            {Object.keys(liveProgress).length > 0 ? (
              <div className='space-y-2'>
                {Object.values(liveProgress).map((item) => {
                  const caseInfo = selfTestCases.find(
                    (c) => c.case_key === item.caseKey
                  )
                  return (
                    <div
                      key={item.caseKey}
                      className='space-y-2 rounded-lg border p-3 text-xs'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <div className='flex items-center gap-2 font-medium'>
                          <LiveCaseStatusIcon item={item} />
                          <span>
                            {caseInfo
                              ? modelLabCaseTitle(caseInfo.title, t)
                              : item.caseKey}
                          </span>
                        </div>
                        {item.result ? (
                          <ResultStatusBadge status={item.result.status} />
                        ) : null}
                      </div>
                      {item.result?.summary ? (
                        <p className='text-muted-foreground'>
                          {item.result.summary}
                        </p>
                      ) : null}
                      {item.result?.artifact_type === 'svg' &&
                      item.result.artifact_content ? (
                        <SvgSandboxFrame
                          svg={item.result.artifact_content}
                          heightClassName='h-48'
                          compact
                        />
                      ) : null}
                    </div>
                  )
                })}
              </div>
            ) : null}

            <SelfTestHistoryList
              suite='degradation'
              items={degHistoryQuery.data ?? []}
              onSelectResult={setSelectedHistoryResult}
            />
          </TabsContent>

          <TabsContent value='fingerprint' className='space-y-4'>
            <div className='grid gap-3 sm:grid-cols-3'>
              <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
                <Label
                  htmlFor='admin-fp-samples'
                  className='text-xs font-medium'
                >
                  {t('Sampling Rounds')}
                </Label>
                <Select
                  value={String(samples)}
                  disabled={fpRunning}
                  onValueChange={(val) => {
                    const next = Number(val)
                    if (next >= 1 && next <= 3) {
                      setSamplesOverride(next)
                      if (next < 3) setStrictOverride(false)
                    }
                  }}
                >
                  <SelectTrigger
                    id='admin-fp-samples'
                    className='h-8 w-28 text-xs'
                  >
                    <SelectValue>
                      {t('{{count}} samples', { count: samples })}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value='1'>
                      {t('{{count}} samples', { count: 1 })}
                    </SelectItem>
                    <SelectItem value='2'>
                      {t('{{count}} samples', { count: 2 })}
                    </SelectItem>
                    <SelectItem value='3'>
                      {t('{{count}} samples', { count: 3 })}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>

              <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
                <div className='min-w-0'>
                  <Label
                    htmlFor='admin-fp-strict'
                    className='text-xs font-medium'
                  >
                    {t('Strict Mode')}
                  </Label>
                  <p className='text-muted-foreground truncate text-[11px]'>
                    {t('Requires 3 complete samples')}
                  </p>
                </div>
                <Switch
                  id='admin-fp-strict'
                  checked={strict}
                  disabled={fpRunning || samples < 3}
                  onCheckedChange={setStrictOverride}
                />
              </div>

              <div className='flex items-center justify-between gap-3 rounded-lg border px-3.5 py-2.5'>
                <div className='min-w-0'>
                  <Label
                    htmlFor='admin-fp-tokenizer'
                    className='text-xs font-medium'
                  >
                    {t('Tokenizer Auxiliary Probe')}
                  </Label>
                  <p className='text-muted-foreground truncate text-[11px]'>
                    {t('Adds 7 lightweight token probes')}
                  </p>
                </div>
                <Switch
                  id='admin-fp-tokenizer'
                  checked={includeTokenizerProbe}
                  disabled={fpRunning}
                  onCheckedChange={setTokenizerOverride}
                />
              </div>
            </div>

            <div className='flex items-center gap-2'>
              <Button
                type='button'
                size='sm'
                disabled={fpRunning || !model.trim()}
                onClick={() => void handleRunFingerprint()}
              >
                {fpRunning ? (
                  <Loader2 className='mr-1.5 size-4 animate-spin' />
                ) : (
                  <Play className='mr-1.5 size-4' />
                )}
                {fpRunning
                  ? t('Sampling...')
                  : t('Start Fingerprint Detection')}
              </Button>
              {fpRunning ? (
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() => fpAbortRef.current?.abort()}
                >
                  <Square className='mr-1.5 size-3.5' />
                  {t('Stop')}
                </Button>
              ) : null}
            </div>

            {Object.keys(liveSamples).length > 0 ? (
              <div className='grid gap-2.5 sm:grid-cols-3'>
                {Object.values(liveSamples)
                  .sort((a, b) => a.index - b.index)
                  .map((sample) => (
                    <div
                      key={sample.index}
                      className='rounded-lg border p-3 text-xs'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <span className='font-medium'>
                          {t('Sample #{{num}}', { num: sample.index })}
                        </span>
                        <Badge variant='outline'>
                          {modelLabSampleStateLabel(sample.state, t)}
                        </Badge>
                      </div>
                      <div className='text-muted-foreground mt-1.5 space-y-0.5 tabular-nums'>
                        <div>
                          {t('Parsed numbers')}: {sample.parsed_count}/
                          {sample.expected_count || 100}
                        </div>
                        {sample.latency_ms > 0 ? (
                          <div>
                            {t('Latency')}:{' '}
                            {formatNumber(sample.latency_ms, locale)} ms
                          </div>
                        ) : null}
                      </div>
                    </div>
                  ))}
              </div>
            ) : null}

            {liveFpResult ? (
              <div className='space-y-3 rounded-lg border p-3.5'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex items-center gap-2'>
                    <span className='text-sm font-semibold'>
                      {liveFpDetails?.prediction_name ||
                        liveFpResult.detected_model ||
                        liveFpResult.model_name}
                    </span>
                    <FingerprintVerdictBadge verdict={liveFpResult.verdict} />
                  </div>
                  <CopyButton
                    value={liveFpReportJSON}
                    size='sm'
                    variant='outline'
                    tooltip={t('Copy JSON report')}
                  >
                    <span className='ml-1 text-xs'>{t('Copy JSON')}</span>
                  </CopyButton>
                </div>
                {liveFpDetails?.candidates &&
                liveFpDetails.candidates.length > 0 ? (
                  <CandidateBars
                    candidates={liveFpDetails.candidates}
                    maxItems={6}
                    locale={locale}
                    verdict={liveFpResult.verdict}
                  />
                ) : null}
              </div>
            ) : null}

            <SelfTestHistoryList
              suite='fingerprint'
              items={fpHistoryQuery.data ?? []}
              onSelectResult={setSelectedHistoryResult}
            />
          </TabsContent>
        </Tabs>
      </CardContent>

      <Dialog
        open={selectedHistoryResult !== null}
        onOpenChange={(open) => {
          if (!open) setSelectedHistoryResult(null)
        }}
      >
        <DialogContent className='max-h-[85vh] overflow-y-auto sm:max-w-2xl'>
          {selectedHistoryResult ? (
            <>
              <DialogHeader>
                <div className='flex flex-wrap items-center justify-between gap-2 pr-6'>
                  <DialogTitle className='truncate text-base'>
                    {modelLabProbeLabel(
                      selectedHistoryResult.probe_key,
                      selectedHistoryResult.probe_label,
                      t
                    )}
                  </DialogTitle>
                  <div className='flex items-center gap-1.5'>
                    {selectedHistoryResult.suite === 'fingerprint' ? (
                      <FingerprintVerdictBadge
                        verdict={selectedHistoryResult.verdict}
                      />
                    ) : (
                      <ResultStatusBadge
                        status={selectedHistoryResult.status}
                      />
                    )}
                    <CopyButton
                      value={historyReportJSON}
                      size='sm'
                      variant='ghost'
                      tooltip={t('Copy JSON report')}
                    />
                  </div>
                </div>
                <DialogDescription className='font-mono text-xs'>
                  {selectedHistoryResult.model_name}
                  {selectedHistoryResult.group_name
                    ? ` · ${selectedHistoryResult.group_name}`
                    : ''}
                  {selectedHistoryResult.latency_ms > 0
                    ? ` · ${formatNumber(selectedHistoryResult.latency_ms, locale)} ms`
                    : ''}
                </DialogDescription>
              </DialogHeader>

              <div className='space-y-3'>
                {selectedHistoryResult.summary ? (
                  <p className='text-muted-foreground text-xs leading-relaxed'>
                    {selectedHistoryResult.summary}
                  </p>
                ) : null}

                {selectedHistoryResult.artifact_type === 'svg' &&
                selectedHistoryResult.artifact_content ? (
                  <SvgSandboxFrame
                    svg={selectedHistoryResult.artifact_content}
                    title={selectedHistoryResult.model_name}
                    heightClassName='aspect-[16/10] max-h-96 w-full'
                    compact
                  />
                ) : null}

                {selectedHistoryResult.artifact_type !== 'svg' &&
                selectedHistoryResult.artifact_content ? (
                  <div className='bg-muted/20 max-h-80 overflow-auto rounded-lg border p-3 text-xs'>
                    {selectedHistoryResult.artifact_type === 'markdown' ? (
                      <Response>
                        {selectedHistoryResult.artifact_content}
                      </Response>
                    ) : (
                      <pre className='break-words whitespace-pre-wrap'>
                        {selectedHistoryResult.artifact_content}
                      </pre>
                    )}
                  </div>
                ) : null}

                {historyFpDetails?.candidates &&
                historyFpDetails.candidates.length > 0 ? (
                  <div className='rounded-lg border p-3'>
                    <CandidateBars
                      candidates={historyFpDetails.candidates}
                      maxItems={8}
                      locale={locale}
                      verdict={selectedHistoryResult.verdict}
                    />
                  </div>
                ) : null}
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </Card>
  )
}
