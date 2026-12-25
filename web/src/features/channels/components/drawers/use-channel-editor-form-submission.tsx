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
import { type ComponentProps, useEffect, useCallback } from 'react'
import type { SubmitErrorHandler } from 'react-hook-form'
import { toast } from 'sonner'

import type { Sheet } from '@/components/ui/sheet'
import { fromRequestPluginConfigDraft } from '@/features/task-plugins/lib/request-plugins'
import { handleServerError } from '@/lib/handle-server-error'

import { CHANNEL_TYPE_TASK_PLUGIN, ERROR_MESSAGES } from '../../constants'
import { useChannelMutateForm } from '../../hooks/use-channel-mutate-form'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelsQueryKeys,
  type ChannelFormValues,
  parseModelsString,
  formatModelsArray,
  hasModelConfigChanged,
  findMissingModelsInMapping,
  validateModelMappingJson,
} from '../../lib'
import { getChannelConfigurationSection } from '../../lib/channel-configuration'
import {
  collectInvalidStatusCodeEntries,
  collectNewDisallowedStatusCodeRedirects,
} from '../../lib/status-code-risk-guard'
import type { MissingModelsAction } from '../dialogs/missing-models-confirmation-dialog'
import type { PassthroughKind } from '../dialogs/passthrough-warning-dialog'
import { SENSITIVE_FORM_FIELDS } from '../editor/channel-editor-form-utils'
import { focusChannelEditorError } from './channel-editor-error-focus'
import type { ChannelEditorBaseState } from './use-channel-editor-form-base'
import type { ChannelEditorComputedState } from './use-channel-editor-form-computed'
import type { ChannelEditorModelActions } from './use-channel-editor-form-models'

type ChannelEditorSubmissionContext = ChannelEditorBaseState &
  ChannelEditorComputedState &
  ChannelEditorModelActions

export function useChannelEditorSubmission(
  context: ChannelEditorSubmissionContext
) {
  const {
    beginChannelSubmitTask,
    boundTaskPlugin,
    canEditSensitive,
    cancelPendingChannelConfirmations,
    channelData,
    channelFormRef,
    channelId,
    configurationSection,
    currentRow,
    form,
    initialModelMappingRef,
    initialModelsRef,
    initialStatusCodeMappingRef,
    invalidateChannelSubmitTask,
    isEditing,
    isMultiKeyChannel,
    missingModelsResolveRef,
    onOpenChange,
    passthroughWarningResolveRef,
    pendingErrorFocus,
    pluginConfigSchema,
    pluginLogin,
    pluginLoginBindingChanged,
    providerTarget,
    queryClient,
    resolvePendingChannelConfirmations,
    sensitiveLocked,
    setChoosingProvider,
    setClipboardConnectionInfo,
    setConfigurationSection,
    setLoginRequest,
    setMissingModelsDialogOpen,
    setMissingModelsList,
    setOpen,
    setPassthroughWarningKind,
    setPendingErrorFocus,
    setStatusCodeRiskDetailItems,
    setStatusCodeRiskOpen,
    showProviderPicker,
    statusCodeRiskResolveRef,
    submitScope,
    t,
    taskPluginOptionsQuery,
  } = context
  // Handle successful submission
  const handleSuccess = useCallback(
    (createdChannelId: number | undefined, data: ChannelFormValues) => {
      if (data.type === CHANNEL_TYPE_TASK_PLUGIN) {
        const plugin = taskPluginOptionsQuery.data?.find(
          (item) => item.key === data.task_plugin_key
        )
        const loginChannelId =
          createdChannelId ?? (isEditing ? channelId : undefined)
        if (
          loginChannelId &&
          plugin?.login &&
          (!isEditing || pluginLoginBindingChanged)
        ) {
          setLoginRequest({
            channelId: loginChannelId,
            keyIndex: null,
            plugin,
            placement: 'waiting-for-drawer',
          })
        }
      }
      invalidateChannelSubmitTask()
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.aggregates(),
      })
      if (channelId) {
        queryClient.invalidateQueries({
          queryKey: channelsQueryKeys.detail(channelId),
        })
      }
      form.reset(CHANNEL_FORM_DEFAULT_VALUES)
      onOpenChange(false)
      setOpen(null)
    },
    [
      channelId,
      invalidateChannelSubmitTask,
      onOpenChange,
      queryClient,
      form,
      setOpen,
      taskPluginOptionsQuery.data,
      isEditing,
      pluginLoginBindingChanged,
      setLoginRequest,
    ]
  )

  // Show missing models confirmation dialog
  const confirmMissingModelMappings = useCallback(
    (missingModels: string[]): Promise<MissingModelsAction> => {
      return new Promise((resolve) => {
        const resolvePrevious = missingModelsResolveRef.current
        missingModelsResolveRef.current = null
        resolvePrevious?.('cancel')
        setMissingModelsList(missingModels)
        setMissingModelsDialogOpen(true)
        missingModelsResolveRef.current = resolve
      })
    },
    [missingModelsResolveRef, setMissingModelsDialogOpen, setMissingModelsList]
  )

  // Handle missing models dialog action
  const handleMissingModelsAction = useCallback(
    (action: MissingModelsAction) => {
      setMissingModelsDialogOpen(false)
      if (missingModelsResolveRef.current) {
        missingModelsResolveRef.current(action)
        missingModelsResolveRef.current = null
      }
    },
    [missingModelsResolveRef, setMissingModelsDialogOpen]
  )

  const confirmStatusCodeRisk = useCallback(
    (detailItems: string[]): Promise<boolean> =>
      new Promise((resolve) => {
        const resolvePrevious = statusCodeRiskResolveRef.current
        statusCodeRiskResolveRef.current = null
        resolvePrevious?.(false)
        statusCodeRiskResolveRef.current = resolve
        setStatusCodeRiskDetailItems(detailItems)
        setStatusCodeRiskOpen(true)
      }),
    [
      setStatusCodeRiskDetailItems,
      setStatusCodeRiskOpen,
      statusCodeRiskResolveRef,
    ]
  )

  const handleStatusCodeRiskAction = useCallback(
    (confirmed: boolean) => {
      setStatusCodeRiskOpen(false)
      setStatusCodeRiskDetailItems([])
      if (statusCodeRiskResolveRef.current) {
        statusCodeRiskResolveRef.current(confirmed)
        statusCodeRiskResolveRef.current = null
      }
    },
    [
      setStatusCodeRiskDetailItems,
      setStatusCodeRiskOpen,
      statusCodeRiskResolveRef,
    ]
  )

  // Passthrough bypasses model redirect, overrides and conversion, so every
  // control that enables it (quick options, request section, header template)
  // routes through this single confirmation before the value changes.
  const confirmEnablePassthrough = useCallback(
    (kind: PassthroughKind): Promise<boolean> =>
      new Promise((resolve) => {
        passthroughWarningResolveRef.current?.(false)
        passthroughWarningResolveRef.current = resolve
        setPassthroughWarningKind(kind)
      }),
    [passthroughWarningResolveRef, setPassthroughWarningKind]
  )

  const handlePassthroughWarningAction = useCallback(
    (confirmed: boolean) => {
      setPassthroughWarningKind(null)
      if (passthroughWarningResolveRef.current) {
        passthroughWarningResolveRef.current(confirmed)
        passthroughWarningResolveRef.current = null
      }
    },
    [passthroughWarningResolveRef, setPassthroughWarningKind]
  )

  useEffect(() => {
    return () => {
      passthroughWarningResolveRef.current?.(false)
      passthroughWarningResolveRef.current = null
    }
  }, [passthroughWarningResolveRef])

  useEffect(() => {
    return () => {
      if (statusCodeRiskResolveRef.current) {
        statusCodeRiskResolveRef.current(false)
        statusCodeRiskResolveRef.current = null
      }
    }
  }, [statusCodeRiskResolveRef])

  const channelMutation = useChannelMutateForm({
    currentRow,
    isEditing,
    isMultiKeyChannel,
    onSuccess: handleSuccess,
  })
  const resetChannelMutation = channelMutation.reset

  useEffect(() => {
    invalidateChannelSubmitTask()
    resetChannelMutation()
    cancelPendingChannelConfirmations()
    return resolvePendingChannelConfirmations
  }, [
    cancelPendingChannelConfirmations,
    invalidateChannelSubmitTask,
    resetChannelMutation,
    resolvePendingChannelConfirmations,
    submitScope,
  ])

  const isSubmitting = channelMutation.isPending || form.formState.isSubmitting

  // Submit handler
  const onSubmit = useCallback(
    async (data: ChannelFormValues) => {
      const isCurrent = beginChannelSubmitTask()
      if (isEditing && !channelData?.data) return
      if (!isEditing && (!providerTarget || !canEditSensitive)) return
      // Validate key is required when creating
      if (!isEditing && !pluginLogin && !data.key?.trim()) {
        form.setError('key', {
          type: 'manual',
          message: ERROR_MESSAGES.REQUIRED_KEY,
        })
        setConfigurationSection('connection')
        setPendingErrorFocus('key')
        return
      }

      if (sensitiveLocked) {
        const dirtyFields = form.formState.dirtyFields as Partial<
          Record<keyof ChannelFormValues, unknown>
        >
        const hasSensitiveChanges = SENSITIVE_FORM_FIELDS.some((field) =>
          Boolean(dirtyFields[field])
        )
        if (hasSensitiveChanges) {
          toast.error(
            t('You do not have permission to edit sensitive channel settings.')
          )
          return
        }
      }

      // Edited plugin settings are saved as values; untouched ones stay as
      // they were saved.
      if (
        data.type === CHANNEL_TYPE_TASK_PLUGIN &&
        pluginConfigSchema &&
        data.plugin_config_draft
      ) {
        const parsed = fromRequestPluginConfigDraft(
          pluginConfigSchema,
          data.plugin_config_draft,
          '',
          data.plugin_config ?? {}
        )
        if (Object.keys(parsed.errors).length > 0) {
          setConfigurationSection('connection')
          setPendingErrorFocus('plugin_config')
          toast.error(t('Please fix the highlighted fields before saving'))
          return
        }
        data.plugin_config = parsed.config
      }

      // Validate status_code_mapping entries
      if (data.status_code_mapping?.trim()) {
        const invalidEntries = collectInvalidStatusCodeEntries(
          data.status_code_mapping
        )
        if (invalidEntries.length > 0) {
          const message = t(
            'Invalid status code mapping entries: {{entries}}',
            {
              entries: invalidEntries.join(', '),
            }
          )
          form.setError('status_code_mapping', { type: 'manual', message })
          setConfigurationSection('request')
          setPendingErrorFocus('status_code_mapping')
          toast.error(message)
          return
        }

        const riskyRedirects = collectNewDisallowedStatusCodeRedirects(
          initialStatusCodeMappingRef.current,
          data.status_code_mapping
        )
        if (riskyRedirects.length > 0) {
          const confirmed = await confirmStatusCodeRisk(riskyRedirects)
          if (!isCurrent()) return
          if (!confirmed) return
        }
      }

      // Validate model_mapping JSON format
      const hasModelMapping =
        typeof data.model_mapping === 'string' &&
        data.model_mapping.trim() !== ''
      const modelMappingValue = data.model_mapping || ''

      if (hasModelMapping) {
        const validation = validateModelMappingJson(modelMappingValue)
        if (!validation.valid) {
          form.setError('model_mapping', {
            type: 'manual',
            message: t(validation.error || 'Invalid model mapping'),
          })
          setConfigurationSection('routing')
          setPendingErrorFocus('model_mapping')
          handleServerError(
            validation,
            t(validation.error || 'Invalid model mapping')
          )
          return
        }
      }

      // Normalize models array
      const normalizedModels = parseModelsString(data.models || '')

      // Check for missing models in model_mapping
      if (hasModelMapping) {
        const missingModels = findMissingModelsInMapping(
          modelMappingValue,
          normalizedModels
        )

        const shouldPromptMissing =
          missingModels.length > 0 &&
          hasModelConfigChanged(
            normalizedModels,
            data.model_mapping || '',
            initialModelsRef.current,
            initialModelMappingRef.current
          )

        if (shouldPromptMissing) {
          const confirmAction = await confirmMissingModelMappings(missingModels)
          if (!isCurrent()) return
          if (confirmAction === 'cancel') {
            return
          }
          if (confirmAction === 'add') {
            const updatedModels = [
              ...new Set([...normalizedModels, ...missingModels]),
            ]
            data.models = formatModelsArray(updatedModels)
            form.setValue('models', data.models)
          }
        }
      }

      if (!isCurrent()) return
      // A login plugin never takes a typed key, even one left over from
      // another provider.
      const loginPlugin = pluginLogin ? boundTaskPlugin : undefined
      if (loginPlugin) data.key = ''

      try {
        await channelMutation.mutateAsync({ data, isCurrent })
      } catch {
        // Current-session errors are reported by the guarded mutation callback.
      }
    },
    [
      beginChannelSubmitTask,
      isEditing,
      pluginLogin,
      boundTaskPlugin,
      pluginConfigSchema,
      providerTarget,
      canEditSensitive,
      sensitiveLocked,
      channelData,
      form,
      confirmMissingModelMappings,
      confirmStatusCodeRisk,
      channelMutation,
      t,
      initialModelsRef,
      initialModelMappingRef,
      initialStatusCodeMappingRef,
      setConfigurationSection,
      setPendingErrorFocus,
    ]
  )

  const onInvalid: SubmitErrorHandler<ChannelFormValues> = useCallback(
    (errors) => {
      const field = Object.keys(errors)[0]
      if (field) {
        setConfigurationSection(getChannelConfigurationSection(field))
        setPendingErrorFocus(field)
      }
      toast.error(t('Please fix the highlighted fields before saving'))
    },
    [setConfigurationSection, setPendingErrorFocus, t]
  )

  useEffect(() => {
    if (!pendingErrorFocus || showProviderPicker) return
    const frame = window.requestAnimationFrame(() => {
      focusChannelEditorError(channelFormRef)
      setPendingErrorFocus(null)
    })
    return () => window.cancelAnimationFrame(frame)
  }, [
    pendingErrorFocus,
    configurationSection,
    showProviderPicker,
    setPendingErrorFocus,
    channelFormRef,
  ])

  // Handle drawer close
  const handleOpenChange = useCallback<
    NonNullable<ComponentProps<typeof Sheet>['onOpenChange']>
  >(
    (v, details) => {
      if (!v && isSubmitting) return
      if (
        !v &&
        showProviderPicker &&
        providerTarget &&
        details.reason === 'escape-key'
      ) {
        details.cancel()
        setChoosingProvider(false)
        return
      }
      if (!v) {
        invalidateChannelSubmitTask()
        resetChannelMutation()
        cancelPendingChannelConfirmations()
        setLoginRequest((current) =>
          current?.placement === 'drawer' ? null : current
        )
      }
      onOpenChange(v)
      if (!v) {
        form.reset(CHANNEL_FORM_DEFAULT_VALUES)
        setClipboardConnectionInfo(null)
      }
    },
    [
      onOpenChange,
      form,
      isSubmitting,
      showProviderPicker,
      providerTarget,
      invalidateChannelSubmitTask,
      resetChannelMutation,
      cancelPendingChannelConfirmations,
      setChoosingProvider,
      setLoginRequest,
      setClipboardConnectionInfo,
    ]
  )

  return {
    onInvalid,
    channelMutation,
    confirmEnablePassthrough,
    confirmMissingModelMappings,
    confirmStatusCodeRisk,
    handleMissingModelsAction,
    handleOpenChange,
    handlePassthroughWarningAction,
    handleStatusCodeRiskAction,
    handleSuccess,
    isSubmitting,
    onSubmit,
    resetChannelMutation,
  }
}
