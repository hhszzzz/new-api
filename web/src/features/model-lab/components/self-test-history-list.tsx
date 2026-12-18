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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Clock, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import {
  deleteModelLabSelfTestHistory,
  getModelLabSelfTestHistoryDetail,
} from '../api'
import { modelLabProbeLabel, modelLabRunStatusLabel } from '../lib/display'
import type {
  BoardResultDTO,
  ModelLabSuite,
  SelfTestHistoryItem,
} from '../types'
import {
  FingerprintVerdictBadge,
  ResultStatusBadge,
} from './result-status-badge'

export type SelfTestHistoryListProps = {
  suite: ModelLabSuite
  items: SelfTestHistoryItem[]
  onSelectResult?: (result: BoardResultDTO) => void
}

export function SelfTestHistoryList(props: SelfTestHistoryListProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const [deleteTarget, setDeleteTarget] = useState<string | null>(null)
  const [loadingKey, setLoadingKey] = useState<string | null>(null)

  const handleOpenResult = async (res: BoardResultDTO) => {
    if (!props.onSelectResult) return
    if (res.artifact_content || res.details) {
      props.onSelectResult(res)
      return
    }
    const key = `${res.run_id}:${res.probe_key}`
    setLoadingKey(key)
    try {
      const detail = await getModelLabSelfTestHistoryDetail(res.run_id)
      const matched =
        detail.results.find(
          (item) => item.id === res.id || item.probe_key === res.probe_key
        ) ?? res
      props.onSelectResult(matched)
    } catch (err) {
      handleServerError(err, t('Failed to load test details'))
    } finally {
      setLoadingKey((prev) => (prev === key ? null : prev))
    }
  }

  const deleteMutation = useMutation({
    mutationFn: (runId: string) => deleteModelLabSelfTestHistory(runId),
    onSuccess: () => {
      toast.success(t('Self-test record deleted'))
      setDeleteTarget(null)
      void queryClient.invalidateQueries({
        queryKey: ['model-lab', 'history', props.suite],
      })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to delete record'))
    },
  })

  if (props.items.length === 0) {
    return (
      <EmptyState
        bordered
        icon={Clock}
        title={t('No self-test history yet')}
        description={t(
          'Your personal test runs will appear here once you complete a self-test.'
        )}
      />
    )
  }

  return (
    <>
      <div className='space-y-3'>
        {props.items.map((item) => {
          const first = item.results[0]
          const startedText = item.run.started_at
            ? new Date(item.run.started_at * 1000).toLocaleString(locale)
            : '-'

          return (
            <Card key={item.run.run_id} size='sm' className='overflow-hidden'>
              <CardContent className='space-y-3'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='font-semibold tracking-tight'>
                      {first?.model_name ?? item.run.run_id}
                    </span>
                    {first?.group_name ? (
                      <Badge variant='outline'>{first.group_name}</Badge>
                    ) : null}
                    {first?.reasoning_effort ? (
                      <Badge variant='outline' className='font-mono'>
                        {first.reasoning_effort}
                      </Badge>
                    ) : null}
                    <Badge variant='secondary'>
                      {modelLabRunStatusLabel(item.run.status, t)}
                    </Badge>
                    <span className='text-muted-foreground text-xs tabular-nums'>
                      {startedText}
                    </span>
                  </div>
                  <Button
                    variant='ghost'
                    size='icon'
                    className='size-7'
                    aria-label={t('Delete')}
                    onClick={() => setDeleteTarget(item.run.run_id)}
                  >
                    <Trash2 className='size-3.5' />
                  </Button>
                </div>

                <div className='grid gap-2 sm:grid-cols-2 lg:grid-cols-3'>
                  {item.results.map((res) => (
                    <button
                      key={res.id || `${res.run_id}-${res.probe_key}`}
                      type='button'
                      disabled={loadingKey === `${res.run_id}:${res.probe_key}`}
                      onClick={() => void handleOpenResult(res)}
                      className='bg-muted/20 hover:border-primary/30 hover:bg-accent/40 flex flex-col gap-1.5 rounded-lg border p-3 text-left transition-colors disabled:opacity-60'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <span className='truncate text-xs font-medium'>
                          {modelLabProbeLabel(
                            res.probe_key,
                            res.probe_label,
                            t
                          )}
                        </span>
                        {props.suite === 'fingerprint' ? (
                          <FingerprintVerdictBadge verdict={res.verdict} />
                        ) : (
                          <ResultStatusBadge status={res.status} />
                        )}
                      </div>
                      <p className='text-muted-foreground line-clamp-2 text-xs leading-relaxed'>
                        {res.detected_model
                          ? `${res.detected_model} · ${res.summary}`
                          : res.summary}
                      </p>
                      <div className='text-muted-foreground mt-auto flex items-center gap-3 pt-0.5 text-[11px] tabular-nums'>
                        {res.score != null ? (
                          <span className='text-foreground/80 font-medium'>
                            {t('Score')}: {formatNumber(res.score, locale)}
                          </span>
                        ) : null}
                        <span>{formatNumber(res.latency_ms, locale)} ms</span>
                      </div>
                    </button>
                  ))}
                </div>
              </CardContent>
            </Card>
          )
        })}
      </div>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null)
        }}
        title={t('Delete self-test record')}
        desc={t(
          'This will permanently remove this self-test run and its outputs from your history.'
        )}
        destructive
        isLoading={deleteMutation.isPending}
        handleConfirm={() => {
          if (deleteTarget) deleteMutation.mutate(deleteTarget)
        }}
      />
    </>
  )
}
