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
import { useEffect, useMemo, useCallback } from 'react'
import { toast } from 'sonner'

import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import { refreshCodexCredential } from '../../api'
import { CHANNEL_TYPE_OPTIONS, CHANNEL_TYPE_TASK_PLUGIN } from '../../constants'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  allowsEmptyLoginPluginModels,
  channelsQueryKeys,
  transformChannelToFormDefaults,
  deduplicateKeys,
  getChannelAggregateById,
  parseModelsString,
  formatModelsArray,
  extractRedirectModels,
  extractMappingSourceModels,
} from '../../lib'
import {
  getChannelConfigurationState,
  type ChannelProviderTarget,
} from '../../lib/channel-configuration'
import {
  assessBaseUrlTrust,
  nextTaskPluginBaseUrl,
} from '../../lib/task-plugin-base-url'
import {
  createEmptyModelMappingGuardrail,
  MODEL_MAPPING_PREVIEW_FALLBACK,
  parseSettingsRecord,
  UPSTREAM_DETECTED_MODEL_PREVIEW_LIMIT,
  type ModelMappingGuardrail,
} from '../editor/channel-editor-form-utils'
import type { ChannelEditorBaseState } from './use-channel-editor-form-base'

export function useChannelEditorComputedState(base: ChannelEditorBaseState) {
  const {
    aggregatesData,
    allModelsList,
    boundTaskPlugin,
    canBindTaskPlugin,
    canEditSensitive,
    channelData,
    channelId,
    clearLoadedForm,
    currentAggregate,
    currentBaseUrl,
    currentInheritAggregateBaseURL,
    currentModelMapping,
    currentModelsArray,
    currentSettings,
    currentType,
    form,
    formValues,
    groupsData,
    initialModelMappingRef,
    initialModelsRef,
    initialStatusCodeMappingRef,
    isEditing,
    loadedForm,
    multiKeyMode,
    open,
    pluginExtensions,
    pluginLogin,
    prefillAggregateId,
    providerTarget,
    queryClient,
    resetModelMappingSync,
    setChoosingProvider,
    setConfigurationSection,
    setIsCodexCredentialRefreshing,
    setModelConfiguration,
    setPendingErrorFocus,
    setPrefillAggregateId,
    setProviderTarget,
    supportsMultiKeyAddMode,
    t,
    taskPluginOptionsQuery,
    updateLoadedForm,
  } = base
  const selectProvider = useCallback(
    (target: ChannelProviderTarget) => {
      if (!canEditSensitive) return
      if (
        (target.kind === 'builtin' &&
          providerTarget?.kind === 'builtin' &&
          target.type === providerTarget.type) ||
        (target.kind === 'plugin' &&
          providerTarget?.kind === 'plugin' &&
          target.key === providerTarget.key)
      ) {
        setChoosingProvider(false)
        return
      }
      if (target.kind === 'plugin') {
        if (!canBindTaskPlugin) return
        const plugin = taskPluginOptionsQuery.data?.find(
          (item) => item.key === target.key
        )
        if (!plugin) return
        const previousKey = form.getValues('task_plugin_key')
        const previousPlugin = taskPluginOptionsQuery.data?.find(
          (item) => item.key === previousKey
        )
        form.setValue('type', CHANNEL_TYPE_TASK_PLUGIN, { shouldDirty: true })
        form.setValue('task_plugin_key', plugin.key, { shouldDirty: true })
        // Settings belong to the plugin that declared them.
        if (previousKey !== plugin.key) {
          form.setValue('plugin_config', {}, { shouldDirty: true })
          form.setValue('plugin_routes', {}, { shouldDirty: true })
          form.setValue('plugin_config_draft', null, { shouldDirty: true })
        }
        if (!plugin.responsesWebsocket) {
          form.setValue('responses_websocket_enabled', false, {
            shouldDirty: true,
          })
        }
        if (plugin.login && form.getValues('multi_key_mode') === 'batch') {
          form.setValue('multi_key_mode', 'single', { shouldDirty: true })
        }
        if (!isEditing && !providerTarget && !form.getValues('name').trim()) {
          form.setValue('name', plugin.name)
        }
        if (plugin.models.length) {
          form.setValue('models', formatModelsArray(plugin.models), {
            shouldDirty: true,
          })
        } else if (
          previousPlugin &&
          previousPlugin.key !== plugin.key &&
          previousPlugin.models.length > 0 &&
          form.getValues('models') === formatModelsArray(previousPlugin.models)
        ) {
          form.setValue('models', '', { shouldDirty: true })
        }
        const baseUrl = nextTaskPluginBaseUrl(
          form.getValues('base_url'),
          previousPlugin?.baseUrl,
          plugin.baseUrl
        )
        if (baseUrl !== null) {
          form.setValue('base_url', baseUrl, {
            shouldDirty: true,
            shouldValidate: true,
          })
        }
      } else {
        if (
          !Number.isSafeInteger(target.type) ||
          target.type <= 0 ||
          target.type === CHANNEL_TYPE_TASK_PLUGIN
        ) {
          return
        }
        form.setValue('type', target.type, { shouldDirty: true })
        if (!isEditing && !providerTarget && !form.getValues('name').trim()) {
          const label = CHANNEL_TYPE_OPTIONS.find(
            (option) => option.value === target.type
          )?.label
          form.setValue('name', label ? t(label) : `#${target.type}`)
        }
      }
      setProviderTarget(target)
      setChoosingProvider(false)
    },
    [
      canBindTaskPlugin,
      canEditSensitive,
      setChoosingProvider,
      setProviderTarget,
      providerTarget,
      isEditing,
      form,
      t,
      taskPluginOptionsQuery.data,
    ]
  )
  // The plugin author proposes the destination host once a default is
  // prefilled, so the admin is told when the key would travel over plain HTTP
  // or to a private network before the channel is saved.
  const taskPluginBaseUrlTrust =
    currentType === CHANNEL_TYPE_TASK_PLUGIN
      ? assessBaseUrlTrust(currentBaseUrl)
      : null

  const modelsOptional = allowsEmptyLoginPluginModels(
    formValues,
    pluginLogin,
    isEditing,
    channelData?.data?.status,
    channelData?.data?.models
  )
  const formErrors = form.formState.errors
  const configuration = getChannelConfigurationState(
    formValues,
    formErrors,
    isEditing || pluginLogin,
    boundTaskPlugin,
    modelsOptional
  )

  // Extract redirect models from model_mapping (target values)
  const redirectModelList = useMemo(
    () => extractRedirectModels(currentModelMapping || ''),
    [currentModelMapping]
  )

  // Extract source keys from model_mapping (models being remapped FROM)
  const redirectModelKeyList = useMemo(
    () => extractMappingSourceModels(currentModelMapping || ''),
    [currentModelMapping]
  )

  const modelMappingGuardrail = useMemo<ModelMappingGuardrail>(() => {
    if (!currentModelMapping?.trim()) {
      return createEmptyModelMappingGuardrail()
    }

    try {
      const parsed = JSON.parse(currentModelMapping)
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
        return { ...createEmptyModelMappingGuardrail(), invalidJson: true }
      }

      const entries = Object.entries(parsed).reduce<
        Array<{ source: string; target: string }>
      >((acc, [rawSource, rawTarget]) => {
        const source = String(rawSource).trim()
        const target = String(rawTarget ?? '').trim()

        if (!source || !target) {
          return acc
        }

        acc.push({ source, target })
        return acc
      }, [])

      const missingSourceModels = [
        ...new Set(
          entries
            .filter(
              (entry) =>
                Boolean(entry.source) &&
                !currentModelsArray.includes(entry.source)
            )
            .map((entry) => entry.source)
        ),
      ]

      const exposedTargetModels = [
        ...new Set(
          entries
            .filter(
              (entry) =>
                Boolean(entry.target) &&
                currentModelsArray.includes(entry.target)
            )
            .map((entry) => entry.target)
        ),
      ]

      return {
        invalidJson: false,
        entries,
        missingSourceModels,
        exposedTargetModels,
      }
    } catch {
      return { ...createEmptyModelMappingGuardrail(), invalidJson: true }
    }
  }, [currentModelMapping, currentModelsArray])

  const mappingPreviewPairs =
    modelMappingGuardrail.entries.length > 0
      ? modelMappingGuardrail.entries.slice(0, 3)
      : MODEL_MAPPING_PREVIEW_FALLBACK
  const remainingMappingCount =
    modelMappingGuardrail.entries.length > 3
      ? modelMappingGuardrail.entries.length - 3
      : 0
  const mappingCount = modelMappingGuardrail.entries.length
  const upstreamAliases = useMemo(() => {
    const aliases: Record<string, string> = {}
    for (const entry of modelMappingGuardrail.entries) {
      aliases[entry.target] ??= entry.source
    }
    return aliases
  }, [modelMappingGuardrail.entries])

  // Transform models to multi-select options. Redirected models carry their
  // upstream target as a hint so the picker shows which names are aliases.
  const modelOptions = useMemo(() => {
    const targetBySource = new Map(
      modelMappingGuardrail.entries.map((entry) => [entry.source, entry.target])
    )
    const allModels = new Set([
      ...allModelsList,
      ...currentModelsArray,
      ...pluginExtensions.flatMap((plugin) => plugin.models),
    ])
    return [...allModels].map((model) => {
      const target = targetBySource.get(model)
      return {
        value: model,
        label: model,
        hint: target
          ? t('Redirects to {{model}}', { model: target })
          : undefined,
      }
    })
  }, [
    allModelsList,
    currentModelsArray,
    pluginExtensions,
    modelMappingGuardrail.entries,
    t,
  ])

  const upstreamUpdateMeta = useMemo(() => {
    const settings = parseSettingsRecord(currentSettings)
    const detectedModels = Array.isArray(
      settings.upstream_model_update_last_detected_models
    )
      ? settings.upstream_model_update_last_detected_models
          .map((model) => String(model || '').trim())
          .filter(Boolean)
      : []

    return {
      lastCheckTime: settings.upstream_model_update_last_check_time,
      detectedModels: [...new Set(detectedModels)],
    }
  }, [currentSettings])

  const upstreamDetectedModelsPreview = upstreamUpdateMeta.detectedModels.slice(
    0,
    UPSTREAM_DETECTED_MODEL_PREVIEW_LIMIT
  )
  const upstreamDetectedModelsOmittedCount =
    upstreamUpdateMeta.detectedModels.length -
    upstreamDetectedModelsPreview.length

  // Load channel data into form when editing
  useEffect(() => {
    if (!open) {
      setModelConfiguration(null)
      form.reset(CHANNEL_FORM_DEFAULT_VALUES)
      clearLoadedForm()
      setProviderTarget(null)
      setChoosingProvider(true)
      setConfigurationSection('connection')
      setPendingErrorFocus(null)
      resetModelMappingSync()
      return
    }
    if (isEditing && channelData?.data?.id === channelId) {
      const isNewChannel = loadedForm.current?.channelId !== channelId
      // Model selectors also change values without setting RHF's dirty flag.
      // Refresh untouched forms, while retaining every kind of unsaved input.
      if (
        !isNewChannel &&
        loadedForm.current?.snapshot !== JSON.stringify(form.getValues())
      ) {
        return
      }
      const defaults = transformChannelToFormDefaults(channelData.data)
      form.reset(defaults)
      resetModelMappingSync(defaults.model_mapping, defaults.models)
      updateLoadedForm({
        channelId: channelData.data.id,
        snapshot: JSON.stringify(form.getValues()),
      })
      setProviderTarget(
        defaults.type === CHANNEL_TYPE_TASK_PLUGIN
          ? { kind: 'plugin', key: defaults.task_plugin_key || '' }
          : { kind: 'builtin', type: defaults.type }
      )
      if (isNewChannel) {
        setModelConfiguration(null)
        setChoosingProvider(false)
        setConfigurationSection('connection')
        setPendingErrorFocus(null)
      }
      // Store initial values for comparison
      initialModelsRef.current = parseModelsString(
        channelData.data.models || ''
      )
      initialModelMappingRef.current = channelData.data.model_mapping || ''
      initialStatusCodeMappingRef.current =
        channelData.data.status_code_mapping || ''
    } else if (!isEditing) {
      form.reset(CHANNEL_FORM_DEFAULT_VALUES)
      resetModelMappingSync()
      initialModelsRef.current = []
      initialModelMappingRef.current = ''
      initialStatusCodeMappingRef.current = ''
    }
  }, [
    isEditing,
    channelId,
    channelData,
    form,
    open,
    resetModelMappingSync,
    setModelConfiguration,
    setProviderTarget,
    setChoosingProvider,
    setConfigurationSection,
    setPendingErrorFocus,
    loadedForm,
    clearLoadedForm,
    updateLoadedForm,
    initialModelsRef,
    initialModelMappingRef,
    initialStatusCodeMappingRef,
  ])

  // Handle type change - set default values for specific types
  useEffect(() => {
    if (isEditing) return // Don't auto-set defaults when editing

    // Type 45 (VolcEngine) - set default base_url
    if (currentType === 45) {
      const currentBaseUrlValue = form.getValues('base_url')
      if (!currentBaseUrlValue || currentBaseUrlValue === '') {
        form.setValue('base_url', 'https://ark.cn-beijing.volces.com')
      }
    }

    // Type 18 (Xunfei) - set default other (version)
    if (currentType === 18) {
      const currentOther = form.getValues('other')
      if (!currentOther || currentOther === '') {
        form.setValue('other', 'v2.1')
      }
    }
  }, [currentType, isEditing, form])

  useEffect(() => {
    if (!open || isEditing || !groupsData?.data) return

    const registeredGroups = groupsData.data
    const currentGroups = form.getValues('group') ?? []
    const validGroups = currentGroups.filter((group) =>
      registeredGroups.includes(group)
    )
    let nextGroups = validGroups
    if (registeredGroups.length === 0) {
      nextGroups = []
    } else if (nextGroups.length === 0) {
      nextGroups = [registeredGroups[0]]
    }

    if (currentGroups.join('\0') !== nextGroups.join('\0')) {
      form.setValue('group', nextGroups, { shouldDirty: false })
    }
  }, [form, groupsData?.data, isEditing, open])

  useEffect(() => {
    if (!open || isEditing || !prefillAggregateId) return
    const target = getChannelAggregateById(
      aggregatesData?.data ?? [],
      prefillAggregateId
    )
    form.setValue('aggregate_id', prefillAggregateId, { shouldDirty: false })
    if (target) {
      if (target.base_url) {
        form.setValue('inherit_aggregate_base_url', true, {
          shouldDirty: false,
        })
      }
      if (target.proxy) {
        form.setValue('inherit_aggregate_proxy', true, { shouldDirty: false })
      }
      if (target.client_policy) {
        form.setValue('inherit_aggregate_client_policy', true, {
          shouldDirty: false,
        })
      }
      if (target.header_override) {
        form.setValue('inherit_aggregate_header_override', true, {
          shouldDirty: false,
        })
      }
    }
    setPrefillAggregateId(null)
  }, [
    open,
    isEditing,
    prefillAggregateId,
    aggregatesData?.data,
    form,
    setPrefillAggregateId,
  ])

  useEffect(() => {
    if (!currentAggregate || !currentInheritAggregateBaseURL) return
    if (currentAggregate.base_url) {
      form.setValue('base_url', currentAggregate.base_url, {
        shouldDirty: false,
        shouldValidate: true,
      })
    }
  }, [currentAggregate, currentInheritAggregateBaseURL, form])

  useEffect(() => {
    if (currentType !== 45 || currentBaseUrl !== 'doubao-coding-plan') return

    form.setValue('base_url', 'https://ark.cn-beijing.volces.com', {
      shouldDirty: false,
      shouldValidate: true,
    })
  }, [currentBaseUrl, currentType, form])

  useEffect(() => {
    if (isEditing || supportsMultiKeyAddMode) return
    if (multiKeyMode && multiKeyMode !== 'single') {
      form.setValue('multi_key_mode', 'single', {
        shouldDirty: true,
        shouldValidate: true,
      })
    }
  }, [form, isEditing, multiKeyMode, supportsMultiKeyAddMode])

  // Validate base_url - warn if it ends with /v1
  useEffect(() => {
    if (!currentBaseUrl || !currentBaseUrl.endsWith('/v1')) return

    // Show warning toast
    const timer = setTimeout(() => {
      toast.warning(
        t(
          'Warning: Base URL should not end with /v1. New API will handle it automatically. This may cause request failures.'
        ),
        { duration: 5000 }
      )
    }, 500)

    return () => clearTimeout(timer)
  }, [currentBaseUrl, t])

  // Handle key deduplication
  const handleDeduplicateKeys = () => {
    const currentKey = form.getValues('key')
    if (!currentKey || currentKey.trim() === '') {
      toast.info(t('Please enter keys first'))
      return
    }

    const result = deduplicateKeys(currentKey)

    if (result.removedCount === 0) {
      toast.info(t('No duplicate keys found'))
    } else {
      form.setValue('key', result.deduplicatedText)
      toast.success(
        t(
          'Removed {{removed}} duplicate key(s). Before: {{before}}, After: {{after}}',
          {
            removed: result.removedCount,
            before: result.beforeCount,
            after: result.afterCount,
          }
        )
      )
    }
  }

  const handleRefreshCodexCredential = useCallback(async () => {
    if (!channelId) return
    setIsCodexCredentialRefreshing(true)
    try {
      const res = await refreshCodexCredential(channelId)
      if (!res.success) {
        throw createServerError(res, t('Failed to refresh credential'))
      }
      toast.success(t('Credential refreshed'))
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.detail(channelId),
      })
    } catch (error) {
      handleServerError(error, t('Refresh failed'))
    } finally {
      setIsCodexCredentialRefreshing(false)
    }
  }, [channelId, queryClient, t, setIsCodexCredentialRefreshing])

  return {
    configuration,
    formErrors,
    handleDeduplicateKeys,
    handleRefreshCodexCredential,
    mappingCount,
    mappingPreviewPairs,
    modelMappingGuardrail,
    modelsOptional,
    modelOptions,
    redirectModelKeyList,
    redirectModelList,
    remainingMappingCount,
    selectProvider,
    taskPluginBaseUrlTrust,
    upstreamAliases,
    upstreamDetectedModelsOmittedCount,
    upstreamDetectedModelsPreview,
    upstreamUpdateMeta,
  }
}

export type ChannelEditorComputedState = ReturnType<
  typeof useChannelEditorComputedState
>
