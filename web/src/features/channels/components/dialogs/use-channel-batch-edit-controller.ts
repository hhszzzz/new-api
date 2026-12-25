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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useRef, useState } from 'react'
import { type FieldErrors, useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useLatestAsyncTask } from '@/hooks/use-latest-async-task'

import { batchUpdateChannels, previewChannelBatch } from '../../api'
import {
  CHANNEL_BATCH_EDIT_DEFAULT_VALUES,
  buildChannelBatchUpdates,
  channelBatchEditSchema,
  channelsQueryKeys,
  type ChannelBatchEditValues,
} from '../../lib'
import type { ChannelBatchTarget } from '../../types'
import type { ChannelBatchEditDialogProps } from './channel-batch-edit-types'

function getApiErrorMessage(error: unknown): string | undefined {
  if (error instanceof Error) return error.message
  if (!error || typeof error !== 'object') return undefined
  const response = 'response' in error ? error.response : undefined
  if (!response || typeof response !== 'object' || !('data' in response)) {
    return undefined
  }
  const data = response.data
  if (!data || typeof data !== 'object' || !('message' in data)) {
    return undefined
  }
  return typeof data.message === 'string' ? data.message : undefined
}

function getApiErrorStatus(error: unknown): number | undefined {
  if (!error || typeof error !== 'object' || !('response' in error)) {
    return undefined
  }
  const response = error.response
  if (!response || typeof response !== 'object' || !('status' in response)) {
    return undefined
  }
  return typeof response.status === 'number' ? response.status : undefined
}

function getFirstFormError(
  errors: FieldErrors<ChannelBatchEditValues>
): string | undefined {
  for (const error of Object.values(errors)) {
    if (!error) continue
    if ('message' in error && typeof error.message === 'string') {
      return error.message
    }
  }
  return undefined
}

function useLatestValue<T>(value: T): () => T {
  const ref = useRef(value)
  useEffect(() => {
    ref.current = value
  }, [value])
  return useCallback(() => ref.current, [])
}

export function useChannelBatchEditController(
  props: ChannelBatchEditDialogProps
) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [preview, setPreview] = useState<{
    count: number
    fingerprint: string
  } | null>(null)

  const form = useForm<ChannelBatchEditValues>({
    resolver: zodResolver(channelBatchEditSchema),
    defaultValues: CHANNEL_BATCH_EDIT_DEFAULT_VALUES,
  })

  const formControl = form.control

  const targetMode = useWatch({ control: formControl, name: 'targetMode' })
  const filterKey = [
    props.filter.keyword ?? '',
    props.filter.group ?? '',
    props.filter.model ?? '',
    props.filter.status ?? '',
    props.filter.type ?? '',
  ].join('\u0000')
  const selectedIdsKey = [...props.selectedIds]
    .sort((left, right) => left - right)
    .join(',')
  const targetScope = props.open ? `${selectedIdsKey}\u0000${filterKey}` : null
  const { begin: beginPreviewTask, invalidate: invalidatePreviewTask } =
    useLatestAsyncTask(targetScope)
  const { begin: beginUpdateTask, invalidate: invalidateUpdateTask } =
    useLatestAsyncTask(targetScope)

  const previewMutation = useMutation({
    mutationFn: () => previewChannelBatch(props.filter),
  })
  const updateMutation = useMutation({
    mutationFn: (request: {
      target: ChannelBatchTarget
      updates: ReturnType<typeof buildChannelBatchUpdates>
    }) => batchUpdateChannels(request.target, request.updates),
  })

  const getPreviewMutation = useLatestValue(previewMutation)
  const getTranslate = useLatestValue(t)

  const loadPreview = useCallback(async (): Promise<void> => {
    const isCurrent = beginPreviewTask()
    try {
      const response = await getPreviewMutation().mutateAsync()
      if (!isCurrent()) return
      if (!response.success || !response.data) {
        throw new Error(
          response.message || getTranslate()('Failed to preview channels')
        )
      }
      setPreview(response.data)
    } catch (error) {
      if (!isCurrent()) return
      setPreview(null)
      toast.error(
        getApiErrorMessage(error) ||
          getTranslate()('Failed to preview channels')
      )
    }
  }, [beginPreviewTask, getPreviewMutation, getTranslate])

  const initialTargetMode =
    props.selectedIds.length > 0 ? 'selected' : 'filtered'
  const previewResetScope = JSON.stringify([
    props.open,
    selectedIdsKey,
    filterKey,
    initialTargetMode,
  ])
  const [syncedPreviewResetScope, setSyncedPreviewResetScope] =
    useState(previewResetScope)
  if (syncedPreviewResetScope !== previewResetScope) {
    setSyncedPreviewResetScope(previewResetScope)
    setPreview(null)
  }

  useEffect(() => {
    invalidatePreviewTask()
    invalidateUpdateTask()
    if (!props.open) return
    form.reset({
      ...CHANNEL_BATCH_EDIT_DEFAULT_VALUES,
      targetMode: initialTargetMode,
    })
    if (initialTargetMode === 'filtered') {
      void Promise.resolve().then(() => loadPreview())
    }
  }, [
    filterKey,
    form,
    initialTargetMode,
    invalidatePreviewTask,
    invalidateUpdateTask,
    loadPreview,
    props.open,
    selectedIdsKey,
  ])

  const handleTargetModeChange = (values: string[]): void => {
    const next = values.find((value) => value !== targetMode)
    if (next !== 'selected' && next !== 'filtered') return
    invalidatePreviewTask()
    invalidateUpdateTask()
    form.setValue('targetMode', next, { shouldValidate: true })
    setPreview(null)
    if (next === 'filtered') void loadPreview()
  }

  const handleClose = (): void => {
    if (updateMutation.isPending) return
    invalidatePreviewTask()
    invalidateUpdateTask()
    props.onOpenChange(false)
  }

  const handleSubmit = async (
    values: ChannelBatchEditValues
  ): Promise<void> => {
    const isCurrent = beginUpdateTask()
    let target: ChannelBatchTarget
    if (values.targetMode === 'selected') {
      target = { mode: 'selected', ids: props.selectedIds }
    } else {
      if (!preview) {
        toast.error(t('Preview the filtered channels before saving'))
        return
      }
      target = {
        mode: 'filtered',
        filter: props.filter,
        fingerprint: preview.fingerprint,
      }
    }

    try {
      const response = await updateMutation.mutateAsync({
        target,
        updates: buildChannelBatchUpdates(values),
      })
      if (!isCurrent()) return
      if (!response.success) {
        throw new Error(response.message || t('Failed to update channels'))
      }

      const updated = response.data?.updated ?? 0
      toast.success(
        t('{{count}} channels updated', {
          count: updated,
        })
      )
      await queryClient.invalidateQueries({ queryKey: channelsQueryKeys.all })
      if (!isCurrent()) return
      props.onSuccess()
      props.onOpenChange(false)
    } catch (error) {
      if (!isCurrent()) return
      if (
        getApiErrorStatus(error) === 409 &&
        values.targetMode === 'filtered'
      ) {
        setPreview(null)
        await loadPreview()
        if (!isCurrent()) return
        toast.warning(t('Filtered channels changed. Review the new count.'))
        return
      }
      toast.error(getApiErrorMessage(error) || t('Failed to update channels'))
    }
  }

  const targetCount =
    targetMode === 'selected' ? props.selectedIds.length : preview?.count
  const canApply =
    !updateMutation.isPending &&
    !(targetMode === 'selected' && props.selectedIds.length === 0) &&
    !(targetMode === 'filtered' && (!preview || preview.count === 0))
  const handleInvalid = (errors: FieldErrors<ChannelBatchEditValues>) => {
    toast.error(t(getFirstFormError(errors) || 'Invalid form values'))
  }

  return {
    form,
    targetMode,
    preview,
    targetCount,
    isPreviewLoading: previewMutation.isPending,
    isSaving: updateMutation.isPending,
    canApply,
    loadPreview,
    handleTargetModeChange,
    handleClose,
    handleSubmit,
    handleInvalid,
  }
}
