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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { toIntlLocale } from '@/i18n/languages'
import { handleServerError } from '@/lib/handle-server-error'

import {
  getModelLabCases,
  getModelLabSelfTestHistory,
  streamModelLabSelfTest,
} from '../api'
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

export type AdminSelfTestPanelProps = {
  settings: ModelLabSetting | null
}

function asFingerprintDetails(
  details: BoardResultDTO['details']
): FingerprintDetails | null {
  if (!details || typeof details !== 'object') return null
  return details as FingerprintDetails
}

export function useAdminSelfTestPanelController(
  props: AdminSelfTestPanelProps
) {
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

  return {
    props,
    t,
    locale,
    group,
    model,
    reasoningEffort,
    setGroup,
    setModel,
    setReasoningEffort,
    suite,
    setSuite,
    selfTestCases,
    selectedCaseKeys,
    toggleCaseKey,
    degRunning,
    liveProgress,
    degAbortRef,
    degHistoryQuery,
    fpHistoryQuery,
    handleRunDegradation,
    samples,
    strict,
    includeTokenizerProbe,
    fpRunning,
    liveSamples,
    liveFpResult,
    selectedHistoryResult,
    fpAbortRef,
    liveFpDetails,
    liveFpReportJSON,
    historyFpDetails,
    historyReportJSON,
    setSelectedHistoryResult,
    setSamplesOverride,
    setStrictOverride,
    setTokenizerOverride,
    handleRunFingerprint,
  }
}
