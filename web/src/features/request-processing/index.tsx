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
import { useNavigate } from '@tanstack/react-router'
import { ArrowDown, ArrowUp, Pencil, Play, Plus, Trash2 } from 'lucide-react'
import { useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { getEnabledModels, getGroups } from '@/features/channels/api'
import {
  getDistributionRiskConfig,
  updateDistributionRiskConfig,
} from '@/features/distribution-risk/api'
import {
  getPromptAuditConfig,
  listPromptWordlists,
  updatePromptAuditConfig,
} from '@/features/prompt-audit/api'
import type { PromptAuditMode } from '@/features/prompt-audit/types'
import { parseProtocolPolicy } from '@/features/protocols/policy'
import { NodeSyncIndicator } from '@/features/system-info/components/node-sync-indicator'
import { updateSystemOption } from '@/features/system-settings/api'
import {
  getOptionValue,
  useSystemOptions,
} from '@/features/system-settings/hooks/use-system-options'
import type { SystemOptionsResponse } from '@/features/system-settings/types'
import {
  listRequestPluginInstances,
  listRequestPluginOptions,
  saveRequestPluginInstances,
} from '@/features/task-plugins/api'
import { PluginIcon } from '@/features/task-plugins/components/plugin-icon'
import { PluginScopeSummary } from '@/features/task-plugins/components/plugin-scope-summary'
import { RequestPluginDryRunDialog } from '@/features/task-plugins/components/request-plugin-dry-run-dialog'
import { RequestPluginInstanceEditor } from '@/features/task-plugins/components/request-plugin-instance-editor'
import { localizedPluginName } from '@/features/task-plugins/lib/plugin-name'
import { pluginScopeNeedsReview } from '@/features/task-plugins/lib/plugin-scope'
import {
  REQUEST_PLUGIN_INSTANCES_QUERY_KEY,
  REQUEST_PLUGIN_OPTIONS_QUERY_KEY,
  REQUEST_PLUGIN_STAGE_LABELS,
} from '@/features/task-plugins/lib/request-plugins'
import type { RequestPluginInstance } from '@/features/task-plugins/types'
import { ROLE } from '@/lib/roles'
import {
  createServerError,
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import { BuiltinProcessorDialog } from './builtin-processor-dialog'
import {
  DEFAULT_CLIENT_POLICY_SETTINGS,
  DEFAULT_PROTOCOL_POLICY_SETTINGS,
  getAccessibleBuiltinItems,
  type BuiltinRequestProcessingId,
} from './builtin-registry'

type BuiltinRowSummary = {
  scope: string
  enabled: boolean | null
  hint?: string
}

function patchSystemOptionsData(
  current: SystemOptionsResponse | undefined,
  key: string,
  value: string
): SystemOptionsResponse | undefined {
  if (!current?.data) return current
  const hasKey = current.data.some((option) => option.key === key)
  return {
    ...current,
    data: hasKey
      ? current.data.map((option) =>
          option.key === key ? { ...option, value } : option
        )
      : [...current.data, { key, value }],
  }
}

function parseClientPolicySummary(rawRules: string, rawGroupPolicies: string) {
  let rulesCount = 0
  try {
    const parsed = JSON.parse(rawRules)
    if (Array.isArray(parsed)) rulesCount = parsed.length
  } catch {
    rulesCount = 0
  }

  const restrictedGroups: string[] = []
  try {
    const parsed = JSON.parse(rawGroupPolicies)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      for (const [group, value] of Object.entries(
        parsed as Record<string, { mode?: string }>
      )) {
        if (value?.mode && value.mode !== 'unrestricted') {
          restrictedGroups.push(group)
        }
      }
    }
  } catch {
    // Ignore malformed JSON and fall back to unrestricted display.
  }

  return { rulesCount, restrictedGroups }
}

type RequestProcessingProps = {
  initialBuiltin?: BuiltinRequestProcessingId
}

/**
 * The request processing page: plugin instances in the order they run plus
 * built-in request processors in the same table, picker, and modal workflow.
 */
export function RequestProcessing(props: RequestProcessingProps = {}) {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const user = useAuthStore((state) => state.auth.user)
  const canManageRequestPlugins = user?.role === ROLE.SUPER_ADMIN
  const builtinItems = useMemo(() => getAccessibleBuiltinItems(user), [user])
  const hasPromptAudit = useMemo(
    () => builtinItems.some((item) => item.access === 'prompt-audit'),
    [builtinItems]
  )
  const hasRiskDetection = useMemo(
    () => builtinItems.some((item) => item.access === 'distribution-risk'),
    [builtinItems]
  )
  const [editing, setEditing] = useState<RequestPluginInstance | 'new' | null>(
    null
  )
  const [selectedBuiltin, setSelectedBuiltin] = useState<{
    sourceInitial: BuiltinRequestProcessingId | undefined
    id: BuiltinRequestProcessingId | null
    fromPicker: boolean
  }>({
    sourceInitial: props.initialBuiltin,
    id: props.initialBuiltin ?? null,
    fromPicker: false,
  })
  const [deleteTarget, setDeleteTarget] =
    useState<RequestPluginInstance | null>(null)
  const [dryRunOpen, setDryRunOpen] = useState(false)
  const [pendingBuiltins, setPendingBuiltins] = useState<
    Partial<Record<BuiltinRequestProcessingId, boolean>>
  >({})
  const previousProtocolConversionRef = useRef<'lossless' | 'safe' | 'lossy'>(
    'safe'
  )
  const activeBuiltinId =
    selectedBuiltin.sourceInitial === props.initialBuiltin
      ? selectedBuiltin.id
      : (props.initialBuiltin ?? null)
  const builtinFromPicker =
    selectedBuiltin.sourceInitial === props.initialBuiltin
      ? selectedBuiltin.fromPicker
      : false

  const instancesQuery = useQuery({
    queryKey: REQUEST_PLUGIN_INSTANCES_QUERY_KEY,
    queryFn: listRequestPluginInstances,
    enabled: canManageRequestPlugins,
    meta: { errorToast: false },
  })
  const pluginsQuery = useQuery({
    queryKey: REQUEST_PLUGIN_OPTIONS_QUERY_KEY,
    queryFn: listRequestPluginOptions,
    enabled: canManageRequestPlugins,
  })
  const groupsQuery = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    enabled: canManageRequestPlugins,
  })
  const modelsQuery = useQuery({
    queryKey: ['enabled-models'],
    queryFn: async () => requireServerSuccess(await getEnabledModels()),
    enabled: canManageRequestPlugins,
  })
  const systemOptionsQuery = useSystemOptions({
    enabled: canManageRequestPlugins,
    errorToast: false,
  })
  const promptAuditConfigQuery = useQuery({
    queryKey: ['prompt-audit', 'config'],
    queryFn: async () => {
      const result = await getPromptAuditConfig()
      if (!result.success || !result.data) {
        throw new Error(
          result.message || t('Failed to load prompt log settings')
        )
      }
      return result
    },
    enabled: hasPromptAudit,
    meta: { errorToast: false },
  })
  const wordlistsQuery = useQuery({
    queryKey: ['prompt-audit', 'wordlists'],
    queryFn: listPromptWordlists,
    enabled: hasPromptAudit,
    meta: { errorToast: false },
  })
  const riskConfigQuery = useQuery({
    queryKey: ['distribution-risk', 'config'],
    queryFn: getDistributionRiskConfig,
    enabled: hasRiskDetection,
    meta: { errorToast: false },
  })

  const onSaved = (instances: RequestPluginInstance[]) =>
    queryClient.setQueryData(REQUEST_PLUGIN_INSTANCES_QUERY_KEY, instances)
  const listMutation = useMutation({
    mutationFn: saveRequestPluginInstances,
    onSuccess: (instances) => {
      onSaved(instances)
      setDeleteTarget(null)
    },
  })
  const editorMutation = useMutation({
    mutationFn: saveRequestPluginInstances,
    meta: { errorToast: false },
    onSuccess: (instances) => {
      onSaved(instances)
      setEditing(null)
    },
  })
  const instances = instancesQuery.data ?? []
  const plugins = pluginsQuery.data ?? []
  const instanceCounts: Record<string, number> = {}
  for (const instance of instances) {
    instanceCounts[instance.plugin] = (instanceCounts[instance.plugin] ?? 0) + 1
  }
  const groups = groupsQuery.data?.data ?? []
  const models = modelsQuery.data?.data ?? []
  const busy = listMutation.isPending || editorMutation.isPending

  const builtinSummaries = useMemo<
    Record<BuiltinRequestProcessingId, BuiltinRowSummary>
  >(() => {
    const options = systemOptionsQuery.data?.data
    const protocolOption = options
      ? getOptionValue(options, DEFAULT_PROTOCOL_POLICY_SETTINGS)
      : null
    const protocolPolicy = protocolOption
      ? parseProtocolPolicy(protocolOption['global.protocol_policy'])
      : null

    let protocolEnabled: boolean | null = null
    let protocolHint: string | undefined
    if (protocolPolicy) {
      protocolEnabled = protocolPolicy.conversion !== 'native_only'
      if (protocolPolicy.conversion === 'native_only') {
        protocolHint = t('Conversion off')
      } else if (protocolPolicy.conversion === 'lossless') {
        protocolHint = t('Lossless conversion')
      } else if (protocolPolicy.conversion === 'lossy') {
        protocolHint = t('Allow lossy conversion')
      } else {
        protocolHint = t('Allow safe degradation')
      }
    }

    const clientOption = options
      ? getOptionValue(options, DEFAULT_CLIENT_POLICY_SETTINGS)
      : null
    const clientSummary = clientOption
      ? parseClientPolicySummary(
          clientOption['client_policy_setting.rules'],
          clientOption['client_policy_setting.group_policies']
        )
      : null
    const clientEnabled = clientOption
      ? clientOption['client_policy_setting.enabled'] !== 'false'
      : null
    let clientScope = t('All requests')
    if (clientSummary) {
      if (clientSummary.restrictedGroups.length > 0) {
        clientScope = clientSummary.restrictedGroups.join(', ')
      } else if (clientSummary.rulesCount === 0) {
        clientScope = t('Unrestricted')
      }
    }

    const auditConfig = promptAuditConfigQuery.data?.data
    let auditEnabled: boolean | null = null
    let auditHint: string | undefined
    let auditScope = t('All requests')
    if (auditConfig) {
      const outputActive =
        Boolean(auditConfig.output_mode) && auditConfig.output_mode !== 'off'
      auditEnabled = auditConfig.mode !== 'off' || outputActive
      if (auditEnabled) {
        const activeParts: string[] = []
        if (auditConfig.mode === 'blocking') {
          activeParts.push(t('Blocking'))
        } else if (auditConfig.mode === 'async_audit') {
          activeParts.push(t('Async audit'))
        }
        if (auditConfig.output_mode === 'blocking') {
          activeParts.push(t('Full-buffer blocking'))
        } else if (auditConfig.output_mode === 'async_audit') {
          activeParts.push(t('Async observation'))
        }
        if (activeParts.length > 0) {
          auditHint = activeParts.join(' · ')
        }
      } else {
        const passiveParts: string[] = []
        if (auditConfig.probe_block_enabled) {
          passiveParts.push(t('Probe blocking'))
        }
        if (auditConfig.record_all) {
          passiveParts.push(t('Recording'))
        }
        if (passiveParts.length > 0) {
          auditHint = passiveParts.join(' · ')
        }
      }

      if (!auditConfig.all_groups) {
        auditScope =
          auditConfig.groups.length > 0
            ? auditConfig.groups.join(', ')
            : t('None')
      }
    }

    const wordlists = wordlistsQuery.data
    const wordlistsEnabled = auditConfig
      ? (auditConfig.word_filter_enabled ?? true)
      : null
    let wordlistsHint: string | undefined
    if (wordlists) {
      const enabledCount = wordlists.filter((item) => item.enabled).length
      wordlistsHint = `${enabledCount}/${wordlists.length}`
    }

    const riskConfig = riskConfigQuery.data
    let riskEnabled: boolean | null = null
    let riskHint: string | undefined
    if (riskConfig) {
      riskEnabled = riskConfig.enabled
      if (riskConfig.enabled) {
        riskHint = riskConfig.mode === 'enforce' ? t('Enforcing') : t('Shadow')
      }
    }

    return {
      protocols: {
        scope: t('All requests'),
        enabled: protocolEnabled,
        hint: protocolHint,
      },
      'client-policy': {
        scope: clientScope,
        enabled: clientEnabled,
      },
      'prompt-audit': {
        scope: auditScope,
        enabled: auditEnabled,
        hint: auditHint,
      },
      wordlists: {
        scope: t('All requests'),
        enabled: wordlistsEnabled,
        hint: wordlistsHint,
      },
      'risk-detection': {
        scope: t('All requests'),
        enabled: riskEnabled,
        hint: riskHint,
      },
    }
  }, [
    promptAuditConfigQuery.data,
    riskConfigQuery.data,
    systemOptionsQuery.data,
    t,
    wordlistsQuery.data,
  ])

  const pickerBuiltinOptions = useMemo(
    () =>
      builtinItems.map((item) => ({
        id: item.id,
        title: t(item.titleKey),
        description: t(item.descriptionKey),
        icon: item.icon,
        iconClassName: item.iconClassName,
        stages: item.stages,
        enabled: builtinSummaries[item.id].enabled ?? undefined,
      })),
    [builtinItems, builtinSummaries, t]
  )

  const activeBuiltinItem = useMemo(
    () => builtinItems.find((item) => item.id === activeBuiltinId) ?? null,
    [activeBuiltinId, builtinItems]
  )

  const setBuiltinPending = (
    id: BuiltinRequestProcessingId,
    pending: boolean
  ) => {
    setPendingBuiltins((current) => ({ ...current, [id]: pending }))
  }

  const handleToggleBuiltin = async (
    id: BuiltinRequestProcessingId,
    checked: boolean
  ) => {
    if (pendingBuiltins[id]) return

    if (id === 'protocols') {
      const options = systemOptionsQuery.data?.data
      if (!options) return
      const protocolOption = getOptionValue(
        options,
        DEFAULT_PROTOCOL_POLICY_SETTINGS
      )
      const currentPolicy = parseProtocolPolicy(
        protocolOption['global.protocol_policy']
      )
      if (!currentPolicy) return
      if (
        !checked &&
        (currentPolicy.conversion === 'lossless' ||
          currentPolicy.conversion === 'safe' ||
          currentPolicy.conversion === 'lossy')
      ) {
        previousProtocolConversionRef.current = currentPolicy.conversion
      }
      const nextConversion = checked
        ? previousProtocolConversionRef.current
        : 'native_only'
      const nextValue = JSON.stringify({
        ...currentPolicy,
        version: 1,
        conversion: nextConversion,
      })

      setBuiltinPending(id, true)
      try {
        requireServerSuccess(
          await updateSystemOption({
            key: 'global.protocol_policy',
            value: nextValue,
          })
        )
        queryClient.setQueryData<SystemOptionsResponse | undefined>(
          ['system-options'],
          (current) =>
            patchSystemOptionsData(current, 'global.protocol_policy', nextValue)
        )
        void queryClient.invalidateQueries({ queryKey: ['system-options'] })
        void queryClient.invalidateQueries({ queryKey: ['protocol-catalog'] })
      } catch (err) {
        toast.error(getServerErrorMessage(err))
      } finally {
        setBuiltinPending(id, false)
      }
      return
    }

    if (id === 'client-policy') {
      const nextValue = String(checked)
      setBuiltinPending(id, true)
      try {
        requireServerSuccess(
          await updateSystemOption({
            key: 'client_policy_setting.enabled',
            value: nextValue,
          })
        )
        queryClient.setQueryData<SystemOptionsResponse | undefined>(
          ['system-options'],
          (current) =>
            patchSystemOptionsData(
              current,
              'client_policy_setting.enabled',
              nextValue
            )
        )
        void queryClient.invalidateQueries({ queryKey: ['system-options'] })
      } catch (err) {
        toast.error(getServerErrorMessage(err))
      } finally {
        setBuiltinPending(id, false)
      }
      return
    }

    if (id === 'prompt-audit') {
      const auditConfig = promptAuditConfigQuery.data?.data
      if (!auditConfig) return

      let payload: {
        mode: PromptAuditMode
        output_mode: PromptAuditMode
      }
      if (!checked) {
        payload = { mode: 'off', output_mode: 'off' }
      } else {
        const endpoints = auditConfig.endpoints ?? []
        const hasInputNode = endpoints.some(
          (endpoint) =>
            endpoint.enabled &&
            (endpoint.purpose === 'classify' || !endpoint.purpose) &&
            ((endpoint.directions ?? []).length === 0 ||
              (endpoint.directions ?? []).includes('input'))
        )
        const hasOutputNode = endpoints.some(
          (endpoint) =>
            endpoint.enabled &&
            (endpoint.purpose === 'classify' || !endpoint.purpose) &&
            ((endpoint.directions ?? []).length === 0 ||
              (endpoint.directions ?? []).includes('output'))
        )
        if (!hasInputNode && !hasOutputNode) {
          toast.info(t('Configure and enable an audit model first'))
          openBuiltin('prompt-audit')
          return
        }
        if (
          !auditConfig.all_groups &&
          (auditConfig.groups ?? []).length === 0
        ) {
          toast.info(t('Select at least one group or enable all groups.'))
          openBuiltin('prompt-audit')
          return
        }
        const resumeMode = auditConfig.resume_mode ?? 'off'
        const resumeOutputMode = auditConfig.resume_output_mode ?? 'off'
        let nextMode: PromptAuditMode = 'off'
        if (hasInputNode) {
          nextMode = resumeMode !== 'off' ? resumeMode : 'async_audit'
        }
        let nextOutputMode: PromptAuditMode = 'off'
        if (hasOutputNode) {
          if (resumeOutputMode !== 'off') {
            nextOutputMode = resumeOutputMode
          } else if (!hasInputNode) {
            nextOutputMode = 'async_audit'
          }
        }
        payload = { mode: nextMode, output_mode: nextOutputMode }
      }

      setBuiltinPending(id, true)
      try {
        const result = await updatePromptAuditConfig(payload)
        if (!result.success || !result.data) {
          throw createServerError(result)
        }
        queryClient.setQueryData(['prompt-audit', 'config'], result)
      } catch (err) {
        toast.error(getServerErrorMessage(err))
      } finally {
        setBuiltinPending(id, false)
      }
      return
    }

    if (id === 'wordlists') {
      setBuiltinPending(id, true)
      try {
        const result = await updatePromptAuditConfig({
          word_filter_enabled: checked,
        })
        if (!result.success || !result.data) {
          throw createServerError(result)
        }
        queryClient.setQueryData(['prompt-audit', 'config'], result)
      } catch (err) {
        toast.error(getServerErrorMessage(err))
      } finally {
        setBuiltinPending(id, false)
      }
      return
    }

    if (id === 'risk-detection') {
      setBuiltinPending(id, true)
      try {
        const updated = await updateDistributionRiskConfig({ enabled: checked })
        queryClient.setQueryData(['distribution-risk', 'config'], updated)
      } catch (err) {
        toast.error(getServerErrorMessage(err))
      } finally {
        setBuiltinPending(id, false)
      }
    }
  }

  const move = (index: number, offset: -1 | 1) => {
    const next = [...instances]
    ;[next[index], next[index + offset]] = [next[index + offset], next[index]]
    listMutation.mutate(next)
  }
  const openEditor = (instance: RequestPluginInstance | 'new') => {
    editorMutation.reset()
    setEditing(instance)
  }
  const openBuiltin = (id: BuiltinRequestProcessingId) => {
    setSelectedBuiltin({
      sourceInitial: props.initialBuiltin,
      id,
      fromPicker: false,
    })
  }
  const closeBuiltin = () => {
    setSelectedBuiltin({
      sourceInitial: props.initialBuiltin,
      id: null,
      fromPicker: false,
    })
    if (props.initialBuiltin) {
      void navigate({ to: '/request-processing', replace: true })
    }
  }
  const handlePickBuiltin = (id: string) => {
    const target = builtinItems.find((item) => item.id === id)
    if (!target) return
    setEditing(null)
    setSelectedBuiltin({
      sourceInitial: props.initialBuiltin,
      id: target.id,
      fromPicker: true,
    })
  }
  const handleBackToPicker = () => {
    setSelectedBuiltin({
      sourceInitial: props.initialBuiltin,
      id: null,
      fromPicker: false,
    })
    openEditor('new')
  }

  let content = null
  if (canManageRequestPlugins && instancesQuery.isPending) {
    content = <LoadingState />
  } else if (canManageRequestPlugins && instancesQuery.isError) {
    content = (
      <ErrorState
        description={getServerErrorMessage(instancesQuery.error)}
        onRetry={() => void instancesQuery.refetch()}
      />
    )
  } else if (instances.length === 0 && builtinItems.length === 0) {
    content = (
      <EmptyState
        title={t('No request processing yet')}
        description={t(
          'Add an instance to check or change requests before they reach the model.'
        )}
      />
    )
  } else {
    content = (
      <div className='overflow-x-auto rounded-md border'>
        <Table aria-label={t('Request processing')}>
          <TableHeader>
            <TableRow>
              <TableHead className='w-24'>{t('Order')}</TableHead>
              <TableHead>{t('Name')}</TableHead>
              <TableHead>{t('Source')}</TableHead>
              <TableHead>{t('Stage')}</TableHead>
              <TableHead>{t('Applies to')}</TableHead>
              <TableHead>{t('Enabled')}</TableHead>
              <TableHead className='text-right'>{t('Actions')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {canManageRequestPlugins &&
              instances.map((instance, index) => {
                const plugin = plugins.find(
                  (item) => item.key === instance.plugin
                )
                let scope = t('Channels only')
                if (instance.global) scope = t('All requests')
                else if (instance.groups.length) {
                  scope = instance.groups.join(', ')
                }
                const needsReview = pluginScopeNeedsReview(instance, plugin)
                const stageSummary = plugin?.transform_hooks?.length
                  ? plugin.transform_hooks
                      .map((stage) =>
                        t(REQUEST_PLUGIN_STAGE_LABELS[stage] ?? stage)
                      )
                      .join(' · ')
                  : '—'
                return (
                  <TableRow key={instance.id || index}>
                    <TableCell>
                      <div className='flex items-center gap-1'>
                        <span className='text-muted-foreground w-5 text-xs tabular-nums'>
                          {index + 1}
                        </span>
                        <Button
                          variant='ghost'
                          size='icon-sm'
                          disabled={busy || index === 0}
                          aria-label={t('Move {{name}} up', {
                            name: instance.name,
                          })}
                          onClick={() => move(index, -1)}
                        >
                          <ArrowUp aria-hidden='true' />
                        </Button>
                        <Button
                          variant='ghost'
                          size='icon-sm'
                          disabled={busy || index === instances.length - 1}
                          aria-label={t('Move {{name}} down', {
                            name: instance.name,
                          })}
                          onClick={() => move(index, 1)}
                        >
                          <ArrowDown aria-hidden='true' />
                        </Button>
                      </div>
                    </TableCell>
                    <TableCell className='max-w-48 font-medium break-words whitespace-normal'>
                      <button
                        type='button'
                        className='text-left hover:underline disabled:no-underline'
                        disabled={busy || !pluginsQuery.isSuccess}
                        onClick={() => openEditor(instance)}
                      >
                        {instance.name}
                      </button>
                    </TableCell>
                    <TableCell>
                      <div className='flex min-w-0 items-center gap-2'>
                        <PluginIcon
                          plugin={plugin ?? { key: instance.plugin }}
                          size={18}
                        />
                        <span className='min-w-0 truncate'>
                          {plugin
                            ? localizedPluginName(plugin, i18n.language)
                            : instance.plugin}
                        </span>
                        {!plugin && pluginsQuery.isSuccess && (
                          <Badge variant='secondary'>
                            {t('Plugin disabled')}
                          </Badge>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className='text-muted-foreground max-w-52 text-xs break-words whitespace-normal'>
                      {stageSummary}
                    </TableCell>
                    <TableCell className='max-w-72 break-words whitespace-normal'>
                      {instance.plugin_scope ? (
                        <div className='space-y-1.5'>
                          <span>{t('Where the plugin suggests')}</span>
                          <PluginScopeSummary
                            scope={instance.plugin_scope}
                            className='text-xs'
                          />
                          {needsReview && (
                            <Button
                              variant='link'
                              size='sm'
                              className='h-auto p-0'
                              disabled={busy}
                              onClick={() => openEditor(instance)}
                            >
                              <Badge variant='warning'>
                                {t('Plugin changed where it runs')}
                              </Badge>
                              {t('Review')}
                            </Button>
                          )}
                        </div>
                      ) : (
                        scope
                      )}
                      {/* Servers before the model filter send no list. */}
                      {!instance.plugin_scope &&
                        (instance.models ?? []).length > 0 && (
                        <span className='text-muted-foreground block text-xs'>
                          {t('Models: {{models}}', {
                            models: instance.models.join(', '),
                          })}
                        </span>
                      )}
                    </TableCell>
                    <TableCell>
                      <Switch
                        checked={instance.enabled}
                        disabled={busy}
                        aria-label={t('Enable {{name}}', {
                          name: instance.name,
                        })}
                        onCheckedChange={(checked) =>
                          listMutation.mutate(
                            instances.map((item, itemIndex) =>
                              itemIndex === index
                                ? { ...item, enabled: checked }
                                : item
                            )
                          )
                        }
                      />
                    </TableCell>
                    <TableCell>
                      <div className='flex justify-end gap-1'>
                        <Button
                          variant='ghost'
                          size='icon-sm'
                          disabled={busy || !pluginsQuery.isSuccess}
                          aria-label={t('Edit {{name}}', {
                            name: instance.name,
                          })}
                          onClick={() => openEditor(instance)}
                        >
                          <Pencil aria-hidden='true' />
                        </Button>
                        <Button
                          variant='ghost'
                          size='icon-sm'
                          disabled={busy}
                          aria-label={t('Delete {{name}}', {
                            name: instance.name,
                          })}
                          onClick={() => setDeleteTarget(instance)}
                        >
                          <Trash2 aria-hidden='true' />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                )
              })}
            {builtinItems.map((item) => {
              const Icon = item.icon
              const title = t(item.titleKey)
              const summary = builtinSummaries[item.id]
              const stageSummary = item.stages
                .map((stage) => t(REQUEST_PLUGIN_STAGE_LABELS[stage] ?? stage))
                .join(' · ')
              return (
                <TableRow key={`builtin:${item.id}`}>
                  <TableCell>
                    <span className='text-muted-foreground pl-1 text-xs'>
                      —
                    </span>
                  </TableCell>
                  <TableCell className='max-w-48 font-medium break-words whitespace-normal'>
                    <button
                      type='button'
                      className='text-left hover:underline'
                      onClick={() => openBuiltin(item.id)}
                    >
                      {title}
                    </button>
                  </TableCell>
                  <TableCell>
                    <div className='flex min-w-0 items-center gap-2'>
                      <Icon
                        aria-hidden='true'
                        className={cn('size-4 shrink-0', item.iconClassName)}
                      />
                      <Badge variant='secondary'>{t('Built-in')}</Badge>
                    </div>
                  </TableCell>
                  <TableCell className='text-muted-foreground max-w-52 text-xs break-words whitespace-normal'>
                    {stageSummary}
                  </TableCell>
                  <TableCell className='max-w-56 break-words whitespace-normal'>
                    {summary.scope}
                  </TableCell>
                  <TableCell>
                    {summary.enabled !== null ? (
                      <div className='flex items-center gap-2'>
                        <Switch
                          checked={summary.enabled}
                          disabled={busy || Boolean(pendingBuiltins[item.id])}
                          aria-label={t('Enable {{name}}', { name: title })}
                          onCheckedChange={(checked) =>
                            void handleToggleBuiltin(item.id, checked)
                          }
                        />
                        {summary.hint && (
                          <span className='text-muted-foreground text-xs tabular-nums'>
                            {summary.hint}
                          </span>
                        )}
                      </div>
                    ) : (
                      <span className='text-muted-foreground text-xs'>—</span>
                    )}
                  </TableCell>
                  <TableCell>
                    <div className='flex justify-end gap-1'>
                      <Button
                        variant='ghost'
                        size='icon-sm'
                        aria-label={t('Edit {{name}}', { name: title })}
                        onClick={() => openBuiltin(item.id)}
                      >
                        <Pencil aria-hidden='true' />
                      </Button>
                    </div>
                  </TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>
    )
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Request processing')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          {canManageRequestPlugins && (
            <>
              <NodeSyncIndicator topics={['options']} />
              <Button
                variant='outline'
                disabled={!instancesQuery.isSuccess || busy}
                onClick={() => setDryRunOpen(true)}
              >
                <Play aria-hidden='true' />
                {t('Dry run')}
              </Button>
            </>
          )}
          <Button
            disabled={
              canManageRequestPlugins
                ? !instancesQuery.isSuccess || !pluginsQuery.isSuccess || busy
                : builtinItems.length === 0
            }
            onClick={() => openEditor('new')}
          >
            <Plus aria-hidden='true' />
            {t('Add')}
          </Button>
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <div className='space-y-4'>
            {canManageRequestPlugins && (
              <p className='text-muted-foreground text-sm'>
                {t(
                  "Instances run from top to bottom. Those for all requests run first, then those for the request's group, then those a channel adds."
                )}
              </p>
            )}
            {canManageRequestPlugins && pluginsQuery.isError && (
              <div
                role='alert'
                className='text-destructive flex items-center gap-2 text-sm'
              >
                <span>{getServerErrorMessage(pluginsQuery.error)}</span>
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => void pluginsQuery.refetch()}
                >
                  {t('Retry')}
                </Button>
              </div>
            )}
            {canManageRequestPlugins && pluginsQuery.isPending && (
              <p role='status' className='text-muted-foreground text-sm'>
                {t('Loading plugins...')}
              </p>
            )}
            {content}
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
      <RequestPluginInstanceEditor
        open={editing !== null}
        instance={editing === 'new' ? null : editing}
        plugins={canManageRequestPlugins ? plugins : []}
        instanceCounts={instanceCounts}
        builtinItems={pickerBuiltinOptions}
        groups={groups}
        models={models}
        saving={editorMutation.isPending}
        error={
          editorMutation.isError
            ? getServerErrorMessage(editorMutation.error)
            : undefined
        }
        onOpenChange={(open) => {
          if (!open) setEditing(null)
        }}
        onPickBuiltin={handlePickBuiltin}
        onSave={(instance) => {
          const index =
            editing === 'new' || editing === null
              ? -1
              : instances.findIndex((item) => item.id === editing.id)
          editorMutation.mutate(
            index < 0
              ? [...instances, instance]
              : instances.map((item, itemIndex) =>
                  itemIndex === index ? instance : item
                )
          )
        }}
      />
      <BuiltinProcessorDialog
        item={activeBuiltinItem}
        fromPicker={builtinFromPicker}
        onOpenChange={(open) => {
          if (!open) closeBuiltin()
        }}
        onBackToPicker={handleBackToPicker}
      />
      {canManageRequestPlugins && (
        <>
          <RequestPluginDryRunDialog
            open={dryRunOpen}
            onOpenChange={setDryRunOpen}
            instances={instances}
            plugins={plugins}
            groups={groups}
          />
          <ConfirmDialog
            open={Boolean(deleteTarget)}
            onOpenChange={(open) => {
              if (!open && !listMutation.isPending) setDeleteTarget(null)
            }}
            title={t('Delete instance?')}
            desc={t(
              '{{name}} stops processing requests, including on channels that added it.',
              { name: deleteTarget?.name }
            )}
            destructive
            isLoading={listMutation.isPending}
            confirmText={t('Delete')}
            handleConfirm={() => {
              if (!deleteTarget) return
              listMutation.mutate(
                instances.filter((instance) => instance.id !== deleteTarget.id)
              )
            }}
          />
        </>
      )}
    </>
  )
}
