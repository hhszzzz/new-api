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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState, useMemo, useCallback, useRef } from 'react'
import { type Resolver, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import type { PluginIconInput } from '@/features/task-plugins/lib/plugin-icon'
import { localizedPluginName } from '@/features/task-plugins/lib/plugin-name'
import { useCopyToClipboard } from '@/hooks/use-copy-to-clipboard'
import { useHiddenClickUnlock } from '@/hooks/use-hidden-click-unlock'
import { useLatestAsyncTask } from '@/hooks/use-latest-async-task'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import {
  parseChannelConnectionInfo,
  type ChannelConnectionInfo,
} from '@/lib/channel-connection-info'
import { resolveLocalizedText } from '@/lib/localized-text'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  getAllModels,
  getChannel,
  getChannelAggregates,
  getChannelDefaultBaseURLs,
  getGroups,
  getPrefillGroups,
  getTaskPluginOptions,
} from '../../api'
import {
  ADD_MODE_OPTIONS,
  CHANNEL_TYPE_OPTIONS,
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_VLLM,
  CHANNEL_TYPE_SGLANG,
  FIELD_PLACEHOLDERS,
} from '../../constants'
import { useChannelKeyDisclosure } from '../../hooks/use-channel-key-disclosure'
import {
  REDIRECT_PANEL_MIN_VIEWPORT,
  useRedirectPanelPlacement,
} from '../../hooks/use-redirect-panel-placement'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  allowsEmptyLoginPluginModels,
  channelFormOptionalModelsSchema,
  channelFormSchema,
  routingFormSchema,
  channelsQueryKeys,
  getAdvancedCustomStats,
  type ChannelFormInput,
  type ChannelFormValues,
  getChannelAggregateById,
  parseModelsString,
} from '../../lib'
import type {
  ChannelConfigurationSection,
  ChannelProviderTarget,
} from '../../lib/channel-configuration'
import {
  getChannelPluginExtensions,
  supportsChannelPluginExtensions,
} from '../../lib/channel-plugin-extensions'
import { getChannelTypeConfig } from '../../lib/channel-type-config'
import { parseChannelSettings } from '../../lib/channel-utils'
import { useChannels } from '../channels-provider'
import type { MissingModelsAction } from '../dialogs/missing-models-confirmation-dialog'
import type { PassthroughKind } from '../dialogs/passthrough-warning-dialog'
import {
  ADVANCED_CUSTOM_ROUTE_TYPE_PREVIEW_LIMIT,
  getModelMappingSyncBaseline,
} from '../editor/channel-editor-form-utils'
import type { ModelMappingBatchSource } from '../model-mapping-batch-dialog'
import type { ModelMappingDraftRequest } from '../model-mapping-editor'

export function useChannelEditorBaseState(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: import('../../types').Channel | null
}) {
  const { open, onOpenChange, currentRow } = props
  const NO_UPSTREAM_MODELS: string[] = []
  const { t, i18n } = useTranslation()
  const queryClient = useQueryClient()
  const { setOpen, prefillAggregateId, setPrefillAggregateId } = useChannels()
  const currentUser = useAuthStore((s) => s.auth.user)
  const canEditSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )
  const canOperateChannel = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )
  const canBindTaskPlugin = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.TASK_PLUGIN,
    ADMIN_PERMISSION_ACTIONS.BIND
  )
  const canRevealChannelKey = currentUser?.role === ROLE.SUPER_ADMIN
  const [disabledModelsDialogOpen, setDisabledModelsDialogOpen] =
    useState(false)
  const [isCodexCredentialRefreshing, setIsCodexCredentialRefreshing] =
    useState(false)
  const initialModelsRef = useRef<string[]>([])
  const initialModelMappingRef = useRef<string>('')
  const initialStatusCodeMappingRef = useRef<string>('')
  const [statusCodeRiskOpen, setStatusCodeRiskOpen] = useState(false)
  const [statusCodeRiskDetailItems, setStatusCodeRiskDetailItems] = useState<
    string[]
  >([])
  const statusCodeRiskResolveRef = useRef<
    ((confirmed: boolean) => void) | null
  >(null)
  const [passthroughWarningKind, setPassthroughWarningKind] =
    useState<PassthroughKind | null>(null)
  const passthroughWarningResolveRef = useRef<
    ((confirmed: boolean) => void) | null
  >(null)
  const [missingModelsDialogOpen, setMissingModelsDialogOpen] = useState(false)
  const [missingModelsList, setMissingModelsList] = useState<string[]>([])
  const missingModelsResolveRef = useRef<
    ((action: MissingModelsAction) => void) | null
  >(null)
  const resolvePendingChannelConfirmations = useCallback(() => {
    const resolveMissingModels = missingModelsResolveRef.current
    missingModelsResolveRef.current = null
    resolveMissingModels?.('cancel')

    const resolveStatusCodeRisk = statusCodeRiskResolveRef.current
    statusCodeRiskResolveRef.current = null
    resolveStatusCodeRisk?.(false)
  }, [])
  const cancelPendingChannelConfirmations = useCallback(() => {
    resolvePendingChannelConfirmations()
    setMissingModelsDialogOpen(false)
    setMissingModelsList([])
    setStatusCodeRiskOpen(false)
    setStatusCodeRiskDetailItems([])
  }, [resolvePendingChannelConfirmations])
  const channelFormRef = useRef<HTMLFormElement>(null)
  const [modelConfiguration, setModelConfiguration] = useState<{
    pluginKey?: string
  } | null>(null)
  const [paramOverrideEditorOpen, setParamOverrideEditorOpen] = useState(false)
  const [advancedCustomEditorOpen, setAdvancedCustomEditorOpen] =
    useState(false)
  const [clipboardConnectionInfo, setClipboardConnectionInfo] =
    useState<ChannelConnectionInfo | null>(null)
  // Outlives the drawer: "Save and log in" closes it, then logs in.
  const [loginRequest, setLoginRequest] = useState<{
    channelId: number
    keyIndex: number | null
    add?: boolean
    plugin: PluginIconInput
    placement: 'drawer' | 'waiting-for-drawer' | 'standalone'
  } | null>(null)

  const isEditing = Boolean(currentRow)
  const requestedSide = isEditing ? 'left' : 'right'
  const [drawerSide, setDrawerSide] = useState<'left' | 'right'>(requestedSide)
  // The parent clears currentRow as soon as closing starts. Keep the last
  // open direction until the next opening, including the entire exit animation.
  if (open && drawerSide !== requestedSide) {
    setDrawerSide(requestedSide)
  }
  const channelId = currentRow?.id ?? null
  const submitScope = open ? (channelId ?? 'create') : null
  const {
    begin: beginChannelSubmitTask,
    invalidate: invalidateChannelSubmitTask,
  } = useLatestAsyncTask(submitScope)
  const sensitiveLocked = isEditing && !canEditSensitive
  const [providerTarget, setProviderTarget] =
    useState<ChannelProviderTarget | null>(null)
  const [choosingProvider, setChoosingProvider] = useState(true)
  const [configurationSection, setConfigurationSection] =
    useState<ChannelConfigurationSection>('connection')
  const [pendingErrorFocus, setPendingErrorFocus] = useState<string | null>(
    null
  )
  const [mappingDraftRequest, setMappingDraftRequest] =
    useState<ModelMappingDraftRequest | null>(null)
  const mappingDraftTokenRef = useRef(0)
  const [batchMapping, setBatchMapping] = useState<{
    source: ModelMappingBatchSource
  } | null>(null)
  const [redirectPanelOpen, setRedirectPanelOpen] = useState(false)
  const [redirectSyncModels, setRedirectSyncModels] = useState(true)
  const syncedAliasesRef = useRef(new Set<string>())
  const syncedTargetsRef = useRef(new Set<string>())
  // The drawer stays mounted between channels, so the sync baseline must be
  // rebuilt whenever another channel is loaded.
  const resetModelMappingSync = useCallback(
    (mapping = '', modelsValue = '') => {
      const baseline = getModelMappingSyncBaseline(mapping, modelsValue)
      syncedAliasesRef.current = baseline.aliases
      syncedTargetsRef.current = baseline.targets
    },
    []
  )
  const [viewportWide, setViewportWide] = useState(
    () => window.innerWidth >= REDIRECT_PANEL_MIN_VIEWPORT
  )
  useEffect(() => {
    const update = () =>
      setViewportWide(window.innerWidth >= REDIRECT_PANEL_MIN_VIEWPORT)
    update()
    window.addEventListener('resize', update)
    return () => window.removeEventListener('resize', update)
  }, [])
  const redirectPanelPlacement = useRedirectPanelPlacement(
    channelFormRef,
    redirectPanelOpen && viewportWide,
    drawerSide
  )
  const redirectPanelActive =
    redirectPanelOpen && viewportWide && redirectPanelPlacement !== null
  const showProviderPicker =
    choosingProvider && (!isEditing || Boolean(providerTarget))
  const providerControlRef = useRef<HTMLButtonElement>(null)
  const previousProviderPicker = useRef(false)
  useEffect(() => {
    if (open && previousProviderPicker.current && !showProviderPicker) {
      providerControlRef.current?.focus({ preventScroll: true })
    }
    previousProviderPicker.current = showProviderPicker
  }, [open, showProviderPicker])
  const loadedForm = useRef<{ channelId: number; snapshot: string } | null>(
    null
  )
  const clearLoadedForm = useCallback(() => {
    loadedForm.current = null
  }, [])
  const updateLoadedForm = useCallback(
    (value: { channelId: number; snapshot: string }) => {
      loadedForm.current = value
    },
    []
  )

  const { data: defaultBaseURLs } = useQuery({
    queryKey: channelsQueryKeys.defaultBaseURLs(),
    // Optional hints must not trigger the global error-page redirect.
    queryFn: () => getChannelDefaultBaseURLs().catch(() => null),
    enabled: open,
    staleTime: 5 * 60 * 1000,
  })

  // Fetch channel details if editing
  const {
    data: channelData,
    isLoading: isChannelLoading,
    isError: isChannelError,
    error: channelError,
    refetch: refetchChannel,
  } = useQuery({
    queryKey: channelsQueryKeys.detail(channelId || 0),
    queryFn: async () => requireServerSuccess(await getChannel(channelId || 0)),
    enabled: open && isEditing && Boolean(channelId),
    meta: { errorToast: false },
  })

  // Fetch available groups
  const { data: groupsData, isLoading: isLoadingGroups } = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    enabled: open && !showProviderPicker,
  })

  const { data: aggregatesData } = useQuery({
    queryKey: channelsQueryKeys.aggregates(),
    queryFn: getChannelAggregates,
    enabled: open,
  })

  // Fetch all available models
  const { data: allModelsData } = useQuery({
    queryKey: ['channel_models'],
    queryFn: async () => requireServerSuccess(await getAllModels()),
    enabled: open && !showProviderPicker,
  })

  // Fetch prefill model groups
  const { data: prefillGroupsData } = useQuery({
    queryKey: ['prefill_groups', 'model'],
    queryFn: async () => requireServerSuccess(await getPrefillGroups('model')),
    enabled: open && !showProviderPicker,
  })

  const { copyToClipboard } = useCopyToClipboard()

  const { channelKey, isChannelKeyLoading, handleRevealKey, verification } =
    useChannelKeyDisclosure(open, channelId)

  // Check if this is a multi-key channel
  const isMultiKeyChannel =
    isEditing && channelData?.data?.channel_info?.is_multi_key === true

  const taskPluginOptionsQuery = useQuery({
    queryKey: ['task-plugin-options'],
    queryFn: async () => requireServerSuccess(await getTaskPluginOptions()),
    enabled: open && canBindTaskPlugin,
    meta: { errorToast: false },
  })

  const formResolver = useCallback<
    Resolver<ChannelFormInput, unknown, ChannelFormValues>
  >(
    (values, context, options) => {
      const plugin = taskPluginOptionsQuery.data?.find(
        (item) => item.key === values.task_plugin_key
      )
      const modelsOptional = allowsEmptyLoginPluginModels(
        values,
        plugin?.login === true,
        isEditing,
        channelData?.data?.status,
        channelData?.data?.models
      )
      if (sensitiveLocked) {
        return zodResolver(routingFormSchema)(values, context, options)
      }
      if (modelsOptional) {
        return zodResolver(channelFormOptionalModelsSchema)(
          values,
          context,
          options
        )
      }
      return zodResolver(channelFormSchema)(values, context, options)
    },
    [
      taskPluginOptionsQuery.data,
      isEditing,
      channelData?.data?.status,
      channelData?.data?.models,
      sensitiveLocked,
    ]
  )

  // Form setup
  const form = useForm<ChannelFormInput, unknown, ChannelFormValues>({
    resolver: formResolver,
    defaultValues: CHANNEL_FORM_DEFAULT_VALUES,
  })

  // Watch values once for conditional fields and configuration indicators.
  // React Hook Form watch supplies the existing render subscription.
  // eslint-disable-next-line react/incompatible-library
  const formValues = form.watch()
  const multiKeyMode = formValues.multi_key_mode
  const multiKeyType = formValues.multi_key_type
  const keyMode = formValues.key_mode
  const currentGroups = formValues.group
  const currentType = formValues.type
  const baseUrlPlaceholder = [CHANNEL_TYPE_VLLM, CHANNEL_TYPE_SGLANG].includes(
    currentType
  )
    ? t(
        getChannelTypeConfig(currentType).hints?.baseUrl ||
          FIELD_PLACEHOLDERS.BASE_URL
      )
    : defaultBaseURLs?.[currentType] || t(FIELD_PLACEHOLDERS.BASE_URL)
  const currentStatus = formValues.status
  const currentBaseUrl = formValues.base_url
  const currentTaskPluginKey = formValues.task_plugin_key
  const currentTaskExtendPluginKeys = formValues.task_extend_plugin_keys
  const currentKey = formValues.key
  const currentModels = formValues.models
  const currentModelMapping = formValues.model_mapping
  const awsKeyType = formValues.aws_key_type
  const vertexKeyType = formValues.vertex_key_type
  const upstreamModelUpdateCheckEnabled =
    formValues.upstream_model_update_check_enabled
  const currentSettings = formValues.settings
  const currentAdvancedCustom = formValues.advanced_custom
  const currentHeaderOverride = formValues.header_override
  const currentProxy = formValues.proxy
  const currentAggregateId = formValues.aggregate_id
  const currentAggregate = getChannelAggregateById(
    aggregatesData?.data ?? [],
    currentAggregateId
  )
  const currentInheritAggregateBaseURL = formValues.inherit_aggregate_base_url
  const currentClientPolicyMode = formValues.client_policy_mode
  const currentClientPolicyClients = formValues.client_policy_clients
  const currentHttpProtocol = formValues.http_protocol
  const {
    unlocked: doubaoApiEditUnlocked,
    handleClick: handleApiConfigSecretClick,
    reset: resetDoubaoApiUnlock,
  } = useHiddenClickUnlock({
    requiredClicks: 10,
    disabled: currentType !== 45 || sensitiveLocked,
    onUnlock: () => {
      toast.info(t('Doubao custom API address editing unlocked'))
    },
  })

  useEffect(() => {
    if (!open) {
      resetDoubaoApiUnlock()
    }
  }, [open, resetDoubaoApiUnlock])

  useEffect(() => {
    if (
      currentType !== 37 &&
      form.getValues('dify_require_successful_workflow')
    ) {
      form.setValue('dify_require_successful_workflow', false, {
        shouldDirty: true,
      })
    }
  }, [currentType, form])

  const applyConnectionInfo = useCallback(
    (connectionInfo: ChannelConnectionInfo) => {
      form.setValue('key', connectionInfo.key, {
        shouldDirty: true,
        shouldValidate: true,
      })
      form.setValue('base_url', connectionInfo.url, {
        shouldDirty: true,
        shouldValidate: true,
      })
      setClipboardConnectionInfo(null)
      toast.success(t('Connection info filled in'))
    },
    [form, t]
  )

  const pasteConnectionInfoFromClipboard = useCallback(async () => {
    if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
      toast.error(t('Unable to read clipboard'))
      return
    }

    try {
      const text = await navigator.clipboard.readText()
      const parsed = parseChannelConnectionInfo(text)
      if (parsed) {
        applyConnectionInfo(parsed)
        return
      }
      toast.info(t('No connection info found in clipboard'))
    } catch {
      toast.error(t('Unable to read clipboard'))
    }
  }, [applyConnectionInfo, t])

  useEffect(() => {
    if (!open || isEditing || showProviderPicker) {
      setClipboardConnectionInfo(null)
      return
    }

    if (typeof navigator === 'undefined' || !navigator.clipboard?.readText) {
      return
    }

    let cancelled = false
    void navigator.clipboard
      .readText()
      .then((text) => {
        if (cancelled) return
        setClipboardConnectionInfo(parseChannelConnectionInfo(text))
      })
      .catch(() => {
        /* Clipboard detection is best-effort on drawer open. */
      })

    return () => {
      cancelled = true
    }
  }, [isEditing, open, showProviderPicker])

  // Helper computed values
  const isBatchMode =
    multiKeyMode === 'batch' || multiKeyMode === 'multi_to_single'
  const isChannelDetailLoading =
    isEditing &&
    (isChannelLoading ||
      !channelData?.data ||
      channelData.data.id !== channelId)
  const supportsMultiKeyAddMode =
    currentType !== 57 && !(currentType === 41 && vertexKeyType === 'api_key')
  const addModeOptions = useMemo(
    () =>
      supportsMultiKeyAddMode
        ? ADD_MODE_OPTIONS
        : ADD_MODE_OPTIONS.filter((option) => option.value === 'single'),
    [supportsMultiKeyAddMode]
  )
  const advancedCustomStats = useMemo(
    () => getAdvancedCustomStats(currentAdvancedCustom),
    [currentAdvancedCustom]
  )
  const advancedCustomRouteTypeLabels =
    advancedCustomStats.routeTypeLabels.slice(
      0,
      ADVANCED_CUSTOM_ROUTE_TYPE_PREVIEW_LIMIT
    )
  const hiddenAdvancedCustomRouteTypeCount =
    advancedCustomStats.routeTypeLabels.length -
    advancedCustomRouteTypeLabels.length
  const advancedCustomRouteTypeTitle =
    hiddenAdvancedCustomRouteTypeCount > 0
      ? advancedCustomStats.routeTypeLabels.join(', ')
      : undefined

  // Get all models list
  const allModelsList = useMemo(
    () => allModelsData?.data?.map((model) => model.id).filter(Boolean) || [],
    [allModelsData]
  )

  // Get basic models for the current channel type
  const basicModels = useMemo(() => {
    if (!allModelsList.length) return []
    // Filter models based on common patterns for specific types
    if (currentType === 1) {
      return allModelsList.filter(
        (model) => model.startsWith('gpt-') || model.startsWith('text-')
      )
    }
    return allModelsList
  }, [allModelsList, currentType])

  // Get prefill groups
  const prefillGroups = useMemo(
    () => prefillGroupsData?.data || [],
    [prefillGroupsData]
  )

  // Transform groups to multi-select options
  const groupOptions = useMemo(() => {
    if (!groupsData?.data) return []
    const allGroups = new Set([...groupsData.data, ...(currentGroups || [])])
    return [...allGroups].map((group) => ({
      value: group,
      label: group,
    }))
  }, [groupsData, currentGroups])

  // Parse current models as array
  const currentModelsArray = useMemo(
    () => parseModelsString(currentModels),
    [currentModels]
  )
  const currentClientPolicyClientList = useMemo(
    () =>
      String(currentClientPolicyClients || '')
        .split(',')
        .map((client) => client.trim().toLowerCase())
        .filter(Boolean),
    [currentClientPolicyClients]
  )

  const currentTypeLabel = useMemo(
    () =>
      CHANNEL_TYPE_OPTIONS.find((option) => option.value === currentType)
        ?.label || `#${currentType}`,
    [currentType]
  )
  const canHavePluginExtensions = supportsChannelPluginExtensions(currentType)
  const pluginExtensions = useMemo(() => {
    if (!canBindTaskPlugin || !taskPluginOptionsQuery.isSuccess) return []
    return getChannelPluginExtensions(
      currentType,
      taskPluginOptionsQuery.data,
      currentTaskExtendPluginKeys
    )
  }, [
    canBindTaskPlugin,
    currentType,
    currentTaskExtendPluginKeys,
    taskPluginOptionsQuery.isSuccess,
    taskPluginOptionsQuery.data,
  ])
  const boundTaskPlugin =
    currentType === CHANNEL_TYPE_TASK_PLUGIN
      ? taskPluginOptionsQuery.data?.find(
          (item) => item.key === currentTaskPluginKey
        )
      : undefined
  const providerLabel =
    (boundTaskPlugin && localizedPluginName(boundTaskPlugin, i18n.language)) ||
    (currentType === CHANNEL_TYPE_TASK_PLUGIN && currentTaskPluginKey) ||
    t(currentTypeLabel)
  // Credentials of a plugin with its own login come from that login, so a
  // credential panel replaces the key input.
  const pluginLogin = boundTaskPlugin?.login === true
  const currentPluginKey =
    currentRow?.type === CHANNEL_TYPE_TASK_PLUGIN
      ? parseChannelSettings(currentRow.setting)?.task_plugin_key
      : undefined
  const pluginLoginBindingChanged =
    isEditing &&
    (currentRow?.type !== CHANNEL_TYPE_TASK_PLUGIN ||
      currentPluginKey !== currentTaskPluginKey)
  // Login acts on the saved channel, so a plugin picked in this edit waits
  // for the save.
  const loginChannelId =
    isEditing &&
    !form.formState.dirtyFields.type &&
    !form.formState.dirtyFields.task_plugin_key
      ? channelId
      : null
  const pluginConfigSchema =
    boundTaskPlugin?.channelConfig &&
    Object.keys(boundTaskPlugin.channelConfig.properties ?? {}).length > 0
      ? boundTaskPlugin.channelConfig
      : undefined
  const pluginKeyHint = resolveLocalizedText(
    boundTaskPlugin?.keyHint,
    i18n.language
  )
  const responsesWebsocketSupported =
    currentType === CHANNEL_TYPE_TASK_PLUGIN
      ? boundTaskPlugin?.responsesWebsocket === true
      : undefined
  // Batch mode makes one channel per key line, and a login plugin has none.
  const keyAddModeOptions = pluginLogin
    ? addModeOptions.filter((option) => option.value !== 'batch')
    : addModeOptions

  return {
    NO_UPSTREAM_MODELS,
    addModeOptions,
    advancedCustomEditorOpen,
    advancedCustomRouteTypeLabels,
    advancedCustomRouteTypeTitle,
    advancedCustomStats,
    aggregatesData,
    allModelsData,
    allModelsList,
    applyConnectionInfo,
    awsKeyType,
    baseUrlPlaceholder,
    basicModels,
    batchMapping,
    beginChannelSubmitTask,
    boundTaskPlugin,
    canBindTaskPlugin,
    canEditSensitive,
    canHavePluginExtensions,
    canOperateChannel,
    canRevealChannelKey,
    cancelPendingChannelConfirmations,
    channelData,
    channelError,
    channelFormRef,
    channelId,
    channelKey,
    choosingProvider,
    clipboardConnectionInfo,
    configurationSection,
    copyToClipboard,
    currentAdvancedCustom,
    currentAggregate,
    currentAggregateId,
    currentBaseUrl,
    currentClientPolicyClientList,
    currentClientPolicyClients,
    currentClientPolicyMode,
    currentGroups,
    currentHeaderOverride,
    currentHttpProtocol,
    currentInheritAggregateBaseURL,
    currentKey,
    currentModelMapping,
    currentModels,
    currentModelsArray,
    currentPluginKey,
    currentProxy,
    currentRow,
    currentSettings,
    currentStatus,
    currentTaskExtendPluginKeys,
    currentTaskPluginKey,
    currentType,
    currentTypeLabel,
    currentUser,
    defaultBaseURLs,
    disabledModelsDialogOpen,
    doubaoApiEditUnlocked,
    drawerSide,
    form,
    formValues,
    groupOptions,
    groupsData,
    handleApiConfigSecretClick,
    handleRevealKey,
    hiddenAdvancedCustomRouteTypeCount,
    i18n,
    initialModelMappingRef,
    initialModelsRef,
    initialStatusCodeMappingRef,
    invalidateChannelSubmitTask,
    isBatchMode,
    isChannelDetailLoading,
    isChannelError,
    isChannelKeyLoading,
    isChannelLoading,
    isCodexCredentialRefreshing,
    isEditing,
    isLoadingGroups,
    isMultiKeyChannel,
    keyAddModeOptions,
    keyMode,
    loadedForm,
    clearLoadedForm,
    updateLoadedForm,
    loginChannelId,
    loginRequest,
    mappingDraftRequest,
    mappingDraftTokenRef,
    missingModelsDialogOpen,
    missingModelsList,
    missingModelsResolveRef,
    modelConfiguration,
    multiKeyMode,
    multiKeyType,
    onOpenChange,
    open,
    paramOverrideEditorOpen,
    passthroughWarningKind,
    passthroughWarningResolveRef,
    pasteConnectionInfoFromClipboard,
    pendingErrorFocus,
    pluginConfigSchema,
    pluginExtensions,
    pluginKeyHint,
    pluginLogin,
    pluginLoginBindingChanged,
    prefillAggregateId,
    prefillGroups,
    prefillGroupsData,
    previousProviderPicker,
    providerControlRef,
    providerLabel,
    providerTarget,
    queryClient,
    redirectPanelActive,
    redirectPanelOpen,
    redirectPanelPlacement,
    redirectSyncModels,
    refetchChannel,
    requestedSide,
    resetDoubaoApiUnlock,
    resetModelMappingSync,
    resolvePendingChannelConfirmations,
    responsesWebsocketSupported,
    sensitiveLocked,
    setAdvancedCustomEditorOpen,
    setBatchMapping,
    setChoosingProvider,
    setClipboardConnectionInfo,
    setConfigurationSection,
    setDisabledModelsDialogOpen,
    setDrawerSide,
    setIsCodexCredentialRefreshing,
    setLoginRequest,
    setMappingDraftRequest,
    setMissingModelsDialogOpen,
    setMissingModelsList,
    setModelConfiguration,
    setOpen,
    setParamOverrideEditorOpen,
    setPassthroughWarningKind,
    setPendingErrorFocus,
    setPrefillAggregateId,
    setProviderTarget,
    setRedirectPanelOpen,
    setRedirectSyncModels,
    setStatusCodeRiskDetailItems,
    setStatusCodeRiskOpen,
    setViewportWide,
    showProviderPicker,
    statusCodeRiskDetailItems,
    statusCodeRiskOpen,
    statusCodeRiskResolveRef,
    submitScope,
    supportsMultiKeyAddMode,
    syncedAliasesRef,
    syncedTargetsRef,
    t,
    taskPluginOptionsQuery,
    upstreamModelUpdateCheckEnabled,
    verification,
    vertexKeyType,
    viewportWide,
  }
}

export type ChannelEditorBaseState = ReturnType<
  typeof useChannelEditorBaseState
>
