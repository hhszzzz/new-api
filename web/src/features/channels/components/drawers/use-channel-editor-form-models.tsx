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
import { useMemo, useCallback } from 'react'
import { toast } from 'sonner'

import { PluginIcon } from '@/features/task-plugins/components/plugin-icon'
import { localizedPluginName } from '@/features/task-plugins/lib/plugin-name'

import {
  CHANNEL_TYPE_TASK_PLUGIN,
  ERROR_MESSAGES,
  MODEL_FETCHABLE_TYPES,
} from '../../constants'
import {
  useChannelModelDiscovery,
  type ChannelModelDiscoveryRequest,
} from '../../hooks/use-channel-model-discovery'
import { REDIRECT_PANEL_MIN_VIEWPORT } from '../../hooks/use-redirect-panel-placement'
import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  parseModelsString,
  formatModelsArray,
  mergeModelMappingPairs,
  type ModelMappingPair,
} from '../../lib'
import { supportsNewAPIUpstream } from '../../lib/channel-plugin-extensions'
import type {
  ModelMappingBatchResult,
  ModelMappingBatchSource,
} from '../model-mapping-batch-dialog'
import type { ChannelEditorBaseState } from './use-channel-editor-form-base'
import type { ChannelEditorComputedState } from './use-channel-editor-form-computed'

type ChannelEditorModelContext = ChannelEditorBaseState &
  ChannelEditorComputedState

export function useChannelEditorModelActions(
  context: ChannelEditorModelContext
) {
  const {
    NO_UPSTREAM_MODELS,
    basicModels,
    boundTaskPlugin,
    canEditSensitive,
    canOperateChannel,
    channelData,
    channelId,
    copyToClipboard,
    currentAdvancedCustom,
    currentBaseUrl,
    currentHeaderOverride,
    currentKey,
    currentModelsArray,
    currentProxy,
    currentTaskPluginKey,
    currentType,
    form,
    i18n,
    isEditing,
    mappingDraftTokenRef,
    open,
    pluginLogin,
    redirectSyncModels,
    resetModelMappingSync,
    setConfigurationSection,
    setMappingDraftRequest,
    setPendingErrorFocus,
    setRedirectPanelOpen,
    syncedAliasesRef,
    syncedTargetsRef,
    t,
    taskPluginOptionsQuery,
  } = context
  // Unified function to update models
  const updateModels = useCallback(
    (newModels: string[], merge: boolean = false) => {
      const finalModels = merge
        ? formatModelsArray([...currentModelsArray, ...newModels])
        : formatModelsArray(newModels)
      form.setValue('models', finalModels)
      return newModels.length
    },
    [currentModelsArray, form]
  )

  // Ordinary edits use the saved channel. Advanced Custom retains its existing
  // preview path, which reuses the saved credential on the server.
  const previewModels =
    !isEditing ||
    (currentType === CHANNEL_TYPE_ADVANCED_CUSTOM && canEditSensitive)
  const canDiscoverModels = previewModels ? canEditSensitive : canOperateChannel
  // A plugin channel lists models when its plugin has relay routes. A plugin
  // that logs in has no credential before the channel is saved.
  const modelFetchable =
    MODEL_FETCHABLE_TYPES.has(currentType) ||
    (boundTaskPlugin?.provider === true && (isEditing || !pluginLogin))
  const previewKey = isEditing ? undefined : currentKey
  const previewRequest = useMemo<ChannelModelDiscoveryRequest>(
    () => ({
      kind: 'preview',
      data: {
        type: currentType,
        key: previewKey,
        channel_id: isEditing ? channelId || undefined : undefined,
        task_plugin_key:
          currentType === CHANNEL_TYPE_TASK_PLUGIN
            ? currentTaskPluginKey
            : undefined,
        base_url: currentBaseUrl || '',
        advanced_custom: currentAdvancedCustom,
        header_override: currentHeaderOverride,
        proxy: currentProxy,
      },
    }),
    [
      currentType,
      previewKey,
      isEditing,
      channelId,
      currentTaskPluginKey,
      currentBaseUrl,
      currentAdvancedCustom,
      currentHeaderOverride,
      currentProxy,
    ]
  )
  const savedRequest = useMemo<ChannelModelDiscoveryRequest>(
    () => ({ kind: 'saved', channelId: channelId || 0 }),
    [channelId]
  )
  const discovery = useChannelModelDiscovery({
    enabled:
      open &&
      canDiscoverModels &&
      modelFetchable &&
      (!isEditing || Boolean(channelData?.data)),
    request: previewModels ? previewRequest : savedRequest,
  })
  const upstreamModelList =
    discovery.status === 'success' ? discovery.models : NO_UPSTREAM_MODELS
  const batchMappingSource: ModelMappingBatchSource =
    upstreamModelList.length > 0 ? 'upstream' : 'channel'
  const canBatchMap =
    currentModelsArray.length > 0 || upstreamModelList.length > 0
  const fetchDiscoveredModels = discovery.fetch
  const handleFetchModels = useCallback(async () => {
    const type = form.getValues('type')
    if (!modelFetchable) {
      toast.error(t('This channel type does not support fetching models'))
      return
    }
    if (!canDiscoverModels) {
      toast.error(t("You don't have necessary permission"))
      return
    }
    if (
      !isEditing &&
      type !== CHANNEL_TYPE_ADVANCED_CUSTOM &&
      !form.getValues('key')?.trim()
    ) {
      form.setError('key', {
        type: 'manual',
        message: ERROR_MESSAGES.REQUIRED_KEY,
      })
      setConfigurationSection('connection')
      setPendingErrorFocus('key')
      return
    }
    await fetchDiscoveredModels()
  }, [
    isEditing,
    canDiscoverModels,
    modelFetchable,
    form,
    t,
    fetchDiscoveredModels,
    setConfigurationSection,
    setPendingErrorFocus,
  ])

  // Handle model operations
  const handleFillRelatedModels = useCallback(() => {
    if (!basicModels.length) {
      toast.info(t('No related models available for this channel type'))
      return
    }
    updateModels(basicModels)
    toast.success(
      t('Filled {{count}} related model(s)', { count: basicModels.length })
    )
  }, [basicModels, updateModels, t])

  const handleClearModels = useCallback(() => {
    form.setValue('models', '')
    toast.success(t('Cleared all models'))
  }, [form, t])

  const handleCopyModels = useCallback(async () => {
    const models = form.getValues('models')
    if (!models?.trim()) {
      toast.info(t('No models to copy'))
      return
    }
    await copyToClipboard(models)
  }, [form, copyToClipboard, t])

  // Handle adding prefill group models
  const handleAddPrefillGroup = useCallback(
    (group: { id: number; name: string; items: string | string[] }) => {
      try {
        const items = Array.isArray(group.items)
          ? group.items
          : JSON.parse(group.items)

        if (!Array.isArray(items)) {
          throw new Error('Invalid items format')
        }

        const count = updateModels(items, true)
        toast.success(
          t('Added {{count}} models from "{{name}}"', {
            count,
            name: group.name,
          })
        )
      } catch {
        toast.error(t('Failed to parse group items'))
      }
    },
    [updateModels, t]
  )

  // Handle model selection change from MultiSelect
  const handleModelsChange = useCallback(
    (selected: string[]) => {
      form.setValue('models', selected.join(','))
    },
    [form]
  )

  const taskPluginExtensionOptions = useMemo(
    () =>
      (taskPluginOptionsQuery.data ?? [])
        .filter(supportsNewAPIUpstream)
        .map((plugin) => ({
          value: plugin.key,
          label: localizedPluginName(plugin, i18n.language),
          hint: plugin.key,
          icon: <PluginIcon plugin={plugin} size={16} />,
        })),
    [taskPluginOptionsQuery.data, i18n.language]
  )

  // Binding an upstream plugin publishes its models like the type-61 prefill;
  // unbinding removes the models that no remaining bound plugin declares.
  const handleTaskExtendPluginKeysChange = useCallback(
    (keys: string[]) => {
      const plugins = taskPluginOptionsQuery.data ?? []
      const declaredBy = (bound: readonly string[]) =>
        new Set(
          plugins
            .filter((plugin) => bound.includes(plugin.key))
            .flatMap((plugin) => plugin.models)
        )
      const previous = form.getValues('task_extend_plugin_keys') ?? []
      const added = declaredBy(keys.filter((key) => !previous.includes(key)))
      const kept = declaredBy(keys)
      const dropped = declaredBy(previous.filter((key) => !keys.includes(key)))
      const models = parseModelsString(form.getValues('models') || '').filter(
        (model) => kept.has(model) || !dropped.has(model)
      )
      for (const model of added) {
        if (!models.includes(model)) models.push(model)
      }
      form.setValue('task_extend_plugin_keys', keys, { shouldDirty: true })
      form.setValue('models', models.join(','), { shouldDirty: true })
    },
    [form, taskPluginOptionsQuery.data]
  )

  const raiseMappingDraft = useCallback(
    (from: string, to: string, focus?: 'from' | 'to') => {
      mappingDraftTokenRef.current += 1
      setMappingDraftRequest({
        from,
        to,
        focus,
        token: mappingDraftTokenRef.current,
      })
    },
    [mappingDraftTokenRef, setMappingDraftRequest]
  )

  // Open a mapping row for a model the user picked elsewhere and hand focus to
  // the editor on the routing tab. Drafts are saved once both names are set.
  const requestMappingDraft = useCallback(
    (from: string, to: string) => {
      setConfigurationSection('routing')
      raiseMappingDraft(from, to)
    },
    [raiseMappingDraft, setConfigurationSection]
  )

  // Keep the model list in step with mappings edited from the redirect panel:
  // complete pairs publish the request name and hide the raw upstream name,
  // deleting a pair reverses that. The refs remember what this sync changed so
  // only its own additions and removals are undone.
  const syncModelsWithMapping = useCallback(
    (mapping: string) => {
      const aliasSet = new Set<string>()
      const targetSet = new Set<string>()
      let parsed: unknown
      try {
        parsed = JSON.parse(mapping.trim() || '{}')
      } catch {
        return
      }
      if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return
      for (const [from, to] of Object.entries(parsed)) {
        if (typeof to !== 'string' || !from.trim() || !to.trim()) continue
        aliasSet.add(from.trim())
        targetSet.add(to.trim())
      }
      let models = parseModelsString(form.getValues('models') || '')
      models = models.filter(
        (model) =>
          !(syncedAliasesRef.current.has(model) && !aliasSet.has(model))
      )
      for (const target of syncedTargetsRef.current) {
        if (!targetSet.has(target) && !models.includes(target)) {
          models.push(target)
        }
      }
      models = models.filter((model) => !targetSet.has(model))
      for (const alias of aliasSet) {
        if (!models.includes(alias)) models.push(alias)
      }
      syncedAliasesRef.current = aliasSet
      syncedTargetsRef.current = targetSet
      form.setValue('models', formatModelsArray(models))
    },
    [form, syncedAliasesRef, syncedTargetsRef]
  )

  const applyMappingPairs = useCallback(
    (pairs: ModelMappingPair[], sync: boolean) => {
      const current = form.getValues('model_mapping') || ''
      const merged = mergeModelMappingPairs(current, pairs)
      if (merged === null) return
      form.setValue('model_mapping', merged, { shouldDirty: true })
      if (sync) {
        // Mapping edits made outside the redirect panel are not synced, so
        // rebase on the current values and revert only this batch's changes.
        resetModelMappingSync(current, form.getValues('models') || '')
        syncModelsWithMapping(merged)
      }
    },
    [form, resetModelMappingSync, syncModelsWithMapping]
  )

  const handleBatchMappingApply = useCallback(
    (result: ModelMappingBatchResult) =>
      applyMappingPairs(result.pairs, result.syncModels),
    [applyMappingPairs]
  )

  const handlePanelMappingChange = useCallback(
    (value: string) => {
      form.setValue('model_mapping', value, { shouldDirty: true })
    },
    [form]
  )

  const handlePanelMappingCommit = useCallback(
    (value: string) => {
      if (redirectSyncModels) syncModelsWithMapping(value)
    },
    [redirectSyncModels, syncModelsWithMapping]
  )

  const openRedirectPanel = useCallback(() => {
    // Pre-existing mappings count as already synced, so opening the panel
    // never rewrites the model list on its own.
    resetModelMappingSync(
      form.getValues('model_mapping') || '',
      form.getValues('models') || ''
    )
    setRedirectPanelOpen(true)
  }, [form, resetModelMappingSync, setRedirectPanelOpen])

  const closeRedirectPanel = useCallback(() => {
    setRedirectPanelOpen(false)
  }, [setRedirectPanelOpen])

  // Open a draft without guessing or publishing a request name.
  const handleFetchedRedirect = useCallback(
    (model: string) => {
      if (window.innerWidth < REDIRECT_PANEL_MIN_VIEWPORT) {
        requestMappingDraft('', model)
        return
      }
      openRedirectPanel()
      raiseMappingDraft('', model, 'from')
    },
    [requestMappingDraft, openRedirectPanel, raiseMappingDraft]
  )

  return {
    applyMappingPairs,
    batchMappingSource,
    canBatchMap,
    canDiscoverModels,
    closeRedirectPanel,
    discovery,
    fetchDiscoveredModels,
    handleAddPrefillGroup,
    handleBatchMappingApply,
    handleClearModels,
    handleCopyModels,
    handleFetchModels,
    handleFetchedRedirect,
    handleFillRelatedModels,
    handleModelsChange,
    handlePanelMappingChange,
    handlePanelMappingCommit,
    handleTaskExtendPluginKeysChange,
    modelFetchable,
    openRedirectPanel,
    previewKey,
    previewModels,
    previewRequest,
    raiseMappingDraft,
    requestMappingDraft,
    savedRequest,
    syncModelsWithMapping,
    taskPluginExtensionOptions,
    updateModels,
    upstreamModelList,
  }
}

export type ChannelEditorModelActions = ReturnType<
  typeof useChannelEditorModelActions
>
