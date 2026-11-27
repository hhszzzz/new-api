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

import { deleteModelLabSelfTestHistory } from '../api'
import { modelLabRunStatusLabel } from '../lib/display'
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
            <Card key={item.run.run_id} className='overflow-hidden'>
              <CardContent className='space-y-3 p-4'>
                <div className='flex flex-wrap items-center justify-between gap-2'>
                  <div className='flex flex-wrap items-center gap-2'>
                    <span className='font-medium'>
                      {first?.model_name ?? item.run.run_id}
                    </span>
                    {first?.group_name ? (
                      <Badge variant='outline'>{first.group_name}</Badge>
                    ) : null}
                    <Badge variant='secondary'>
                      {modelLabRunStatusLabel(item.run.status, t)}
                    </Badge>
                    <span className='text-muted-foreground text-xs'>
                      {startedText}
                    </span>
                  </div>
                  <Button
                    variant='ghost'
                    size='icon'
                    aria-label={t('Delete')}
                    onClick={() => setDeleteTarget(item.run.run_id)}
                  >
                    <Trash2 className='size-4' />
                  </Button>
                </div>

                <div className='grid gap-2 sm:grid-cols-2 lg:grid-cols-3'>
                  {item.results.map((res) => (
                    <button
                      key={res.id || `${res.run_id}-${res.probe_key}`}
                      type='button'
                      onClick={() => props.onSelectResult?.(res)}
                      className='hover:bg-accent/50 flex flex-col gap-1.5 rounded-lg border p-2.5 text-left transition-colors'
                    >
                      <div className='flex items-center justify-between gap-2'>
                        <span className='truncate text-xs font-medium'>
                          {res.probe_key}
                        </span>
                        {props.suite === 'fingerprint' ? (
                          <FingerprintVerdictBadge verdict={res.verdict} />
                        ) : (
                          <ResultStatusBadge status={res.status} />
                        )}
                      </div>
                      <p className='text-muted-foreground line-clamp-2 text-xs'>
                        {res.detected_model
                          ? `${res.detected_model} · ${res.summary}`
                          : res.summary}
                      </p>
                      <div className='text-muted-foreground flex items-center gap-3 text-[11px]'>
                        {res.score != null ? (
                          <span>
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
