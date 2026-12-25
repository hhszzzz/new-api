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
import { useQuery } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useDebounce } from '@/hooks'

import {
  createUserModelRoute,
  deleteUserModelRoute,
  getUserModelRouteCandidates,
  getUserModelRoutes,
  replaceUserModelRoutes,
  setUserModelRouteEnabled,
  updateUserModelRoute,
} from '../../api'
import type { UserModelRoute } from '../../types'

export type UserModelRoutesDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  userId: number | null
  username?: string
  onSuccess?: () => void
}

type RouteDraft = {
  source_model: string
  target_model: string
  pool_name: string
  inject_prompt: string
  execution_groups: string[]
  all_groups: boolean
  groups: string[]
  channel_ids: string[]
  aggregate_ids: string[]
  enabled: boolean
}

const EMPTY_DRAFT: RouteDraft = {
  source_model: '',
  target_model: '',
  pool_name: '',
  inject_prompt: '',
  execution_groups: [],
  all_groups: true,
  groups: [],
  channel_ids: [],
  aggregate_ids: [],
  enabled: true,
}

const EMPTY_ROUTES: UserModelRoute[] = []
const EMPTY_GROUPS: string[] = []

function executionGroupsFromRoute(route: UserModelRoute): string[] {
  if (route.execution_groups && route.execution_groups.length > 0) {
    return route.execution_groups
  }
  return route.execution_group ? [route.execution_group] : []
}

function draftFromRoute(route: UserModelRoute): RouteDraft {
  return {
    source_model: route.source_model,
    target_model: route.target_model,
    pool_name: route.pool_name,
    inject_prompt: route.inject_prompt || '',
    execution_groups: executionGroupsFromRoute(route),
    all_groups: route.all_groups,
    groups: route.groups || [],
    channel_ids: (route.channel_ids || []).map(String),
    aggregate_ids: (route.aggregate_ids || []).map(String),
    enabled: route.enabled,
  }
}

function routePayload(draft: RouteDraft) {
  const executionGroups = draft.execution_groups.filter(Boolean)
  return {
    source_model: draft.source_model.trim(),
    target_model: draft.target_model.trim(),
    pool_name: draft.pool_name.trim(),
    inject_prompt: draft.inject_prompt.trim(),
    execution_group: executionGroups[0] || '',
    execution_groups: executionGroups,
    all_groups: draft.all_groups,
    groups: draft.all_groups ? [] : draft.groups,
    channel_ids: draft.channel_ids.map(Number).filter((id) => id > 0),
    aggregate_ids: draft.aggregate_ids.map(Number).filter((id) => id > 0),
    enabled: draft.enabled,
  }
}

export function useUserModelRoutesDialogController(
  props: UserModelRoutesDialogProps
) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<RouteDraft>(EMPTY_DRAFT)
  const [editingId, setEditingId] = useState<number | null>(null)
  const [saving, setSaving] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<UserModelRoute | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [editorMode, setEditorMode] = useState<'form' | 'json'>('form')
  const [jsonDraft, setJsonDraft] = useState('')
  const [jsonSaving, setJsonSaving] = useState(false)
  const [togglingRouteId, setTogglingRouteId] = useState<number | null>(null)

  const routesQuery = useQuery({
    queryKey: ['user-model-routes', props.userId],
    queryFn: () => getUserModelRoutes(props.userId as number),
    enabled: props.open && props.userId !== null,
    staleTime: 30 * 1000,
  })
  const candidatesQuery = useQuery({
    queryKey: ['user-model-route-candidates', props.userId],
    queryFn: () => getUserModelRouteCandidates(props.userId as number),
    enabled: props.open && props.userId !== null,
    staleTime: 60 * 1000,
  })
  const debouncedTargetModel = useDebounce(draft.target_model.trim(), 350)
  const channelsQuery = useQuery({
    queryKey: [
      'user-model-route-candidate-channels',
      props.userId,
      debouncedTargetModel,
      draft.execution_groups,
    ],
    queryFn: () =>
      getUserModelRouteCandidates(props.userId as number, {
        target_model: debouncedTargetModel,
        execution_groups: draft.execution_groups.join(','),
      }),
    enabled:
      props.open &&
      props.userId !== null &&
      debouncedTargetModel.length > 0 &&
      draft.execution_groups.length > 0,
    staleTime: 30 * 1000,
  })
  const targetModel = draft.target_model.trim()
  const targetQuerySettled =
    targetModel.length > 0 && debouncedTargetModel === targetModel
  const channelQueryReady =
    targetQuerySettled && draft.execution_groups.length > 0
  const channelData =
    channelQueryReady && channelsQuery.data?.success === true
      ? channelsQuery.data.data
      : undefined

  const routes =
    routesQuery.data?.success === true
      ? (routesQuery.data.data ?? EMPTY_ROUTES)
      : EMPTY_ROUTES
  const candidateData =
    candidatesQuery.data?.success === true
      ? candidatesQuery.data.data
      : undefined
  const applicableGroups = candidateData?.applicable_groups ?? EMPTY_GROUPS
  const executionGroups = candidateData?.execution_groups ?? EMPTY_GROUPS
  const executionGroupCounts = useMemo(
    () => channelData?.execution_group_channel_counts ?? {},
    [channelData]
  )
  const sourceModelOptions = useMemo(() => {
    const values = new Set([
      ...(candidateData?.source_models || []),
      ...routes.map((route) => route.source_model),
      draft.source_model,
    ])
    return [...values]
      .filter(Boolean)
      .sort((left, right) => left.localeCompare(right))
      .map((model) => ({ value: model, label: model }))
  }, [candidateData?.source_models, routes, draft.source_model])
  const targetModelOptions = useMemo(() => {
    const values = new Set([
      ...(candidateData?.target_models || []),
      ...routes.map((route) => route.target_model),
      draft.target_model,
    ])
    return [...values]
      .filter(Boolean)
      .sort((left, right) => left.localeCompare(right))
      .map((model) => ({ value: model, label: model }))
  }, [candidateData?.target_models, routes, draft.target_model])
  const executionGroupOptions = useMemo(
    () =>
      executionGroups.map((group) => {
        const channelCount = executionGroupCounts[group] ?? 0
        const channelCountsLoaded = channelData !== undefined
        let label = group
        if (channelCountsLoaded) {
          const countLabel = t('{{count}} channels', { count: channelCount })
          label =
            channelCount === 0
              ? `${group} (${countLabel} · ${t(
                  'No enabled channels for this model in this group'
                )})`
              : `${group} (${countLabel})`
        }
        return { value: group, label }
      }),
    [channelData, executionGroupCounts, executionGroups, t]
  )
  const applicableGroupOptions = useMemo(
    () => applicableGroups.map((group) => ({ value: group, label: group })),
    [applicableGroups]
  )
  const channelOptions = useMemo(() => {
    const selectedIds = new Set(draft.channel_ids)
    const selectedAggregateIds = new Set(draft.aggregate_ids)
    const channels = channelData?.channels ?? []
    const aggregateChildren = new Map<
      number,
      { name: string; channelIds: string[] }
    >()
    for (const channel of channels) {
      if (!channel.aggregate_id || !channel.aggregate_name) continue
      const aggregate = aggregateChildren.get(channel.aggregate_id) ?? {
        name: channel.aggregate_name,
        channelIds: [],
      }
      aggregate.channelIds.push(String(channel.id))
      aggregateChildren.set(channel.aggregate_id, aggregate)
    }
    const compatibilitySummary = (channel: (typeof channels)[number]) => {
      const matrix = channel.protocol_compatibility ?? {}
      return (['chat', 'messages', 'responses', 'gemini'] as const)
        .map((protocol) => {
          const status = matrix[protocol] ?? 'incompatible'
          let statusLabel = t('Incompatible')
          if (status === 'native') statusLabel = t('Native')
          else if (status === 'convertible') {
            statusLabel = t('Convertible')
          }
          return `${protocol}: ${statusLabel}`
        })
        .join(' · ')
    }
    return [
      ...[...aggregateChildren.entries()].map(([aggregateId, aggregate]) => ({
        value: `aggregate:${aggregateId}`,
        label: `${t('Aggregate channel (dynamic)')}: ${aggregate.name} (${t(
          '{{count}} channels',
          { count: aggregate.channelIds.length }
        )})`,
      })),
      ...channels.map((channel) => ({
        value: String(channel.id),
        label: `${channel.aggregate_name ? `${channel.aggregate_name} / ` : ''}${
          channel.name || `#${channel.id}`
        } (#${channel.id}) · ${t('Priority')} ${channel.priority ?? 0} · ${t(
          'Weight'
        )} ${channel.weight} · ${t('Execution groups')}: ${(
          channel.execution_groups ?? []
        ).join(', ')} · ${compatibilitySummary(channel)}`,
      })),
      ...[...selectedIds]
        .filter((id) => !channels.some((channel) => String(channel.id) === id))
        .map((id) => ({ value: id, label: `#${id}` })),
      ...[...selectedAggregateIds]
        .filter((id) => !aggregateChildren.has(Number(id)))
        .map((id) => ({
          value: `aggregate:${id}`,
          label: `${t('Aggregate channel (dynamic)')} #${id}`,
        })),
    ]
  }, [channelData, draft.aggregate_ids, draft.channel_ids, t])

  const routesFailed =
    routesQuery.isError || routesQuery.data?.success === false
  const editorFailed =
    candidatesQuery.isError || candidatesQuery.data?.success === false
  const editorLoading = candidatesQuery.isLoading
  const channelsFailed =
    channelQueryReady &&
    (channelsQuery.isError || channelsQuery.data?.success === false)
  const channelsLoading =
    channelQueryReady && (channelsQuery.isLoading || channelsQuery.isFetching)
  const draftComplete =
    draft.source_model.trim().length > 0 &&
    draft.target_model.trim().length > 0 &&
    draft.execution_groups.length > 0 &&
    (draft.all_groups || draft.groups.length > 0) &&
    (draft.channel_ids.length > 0 || draft.aggregate_ids.length > 0)
  const canSave =
    props.userId !== null &&
    !saving &&
    !deleting &&
    !routesQuery.isLoading &&
    !routesFailed &&
    !editorLoading &&
    !editorFailed &&
    channelQueryReady &&
    !channelsLoading &&
    !channelsFailed &&
    channelData !== undefined &&
    draftComplete
  const availableChannelIds = useMemo(
    () =>
      new Set(
        (channelData?.channels ?? []).map((channel) => String(channel.id))
      ),
    [channelData]
  )
  const invalidSelectedChannelIds = useMemo(
    () =>
      editingId === null || channelsLoading
        ? []
        : draft.channel_ids.filter((id) => !availableChannelIds.has(id)),
    [availableChannelIds, channelsLoading, draft.channel_ids, editingId]
  )
  const canSaveRoute = canSave && invalidSelectedChannelIds.length === 0

  const [prevOpenUserId, setPrevOpenUserId] = useState<string | null>(null)
  const openUserId = `${props.open}:${props.userId}`
  if (prevOpenUserId !== openUserId) {
    setPrevOpenUserId(openUserId)
    if (props.open) {
      setDraft(EMPTY_DRAFT)
      setEditingId(null)
    }
  }

  if (draft.execution_groups.length === 0 && executionGroups.length > 0) {
    setDraft((current) => ({
      ...current,
      execution_groups: [executionGroups[0]],
    }))
  }

  if (channelData && !channelsQuery.isFetching) {
    const queryTarget = debouncedTargetModel
    const queryGroups = draft.execution_groups.join(',')
    const recommendedGroup = channelData.recommended_execution_group || ''
    const selectedChannelCount = draft.execution_groups.reduce(
      (count, group) =>
        count + (channelData.execution_group_channel_counts?.[group] ?? 0),
      0
    )
    const queryScopeMatches =
      draft.target_model.trim() === queryTarget &&
      draft.execution_groups.join(',') === queryGroups
    if (
      editingId === null &&
      recommendedGroup &&
      selectedChannelCount === 0 &&
      !draft.execution_groups.includes(recommendedGroup)
    ) {
      if (queryScopeMatches) {
        setDraft({
          ...draft,
          execution_groups: [recommendedGroup],
          channel_ids: [],
        })
      }
    } else if (editingId === null && queryScopeMatches) {
      const eligibleIds = new Set(
        (channelData.channels || []).map((channel) => String(channel.id))
      )
      const channelIds = draft.channel_ids.filter((id) => eligibleIds.has(id))
      if (channelIds.length !== draft.channel_ids.length) {
        setDraft({ ...draft, channel_ids: channelIds })
      }
    }
  }

  const updateChannelSelection = (values: string[]) => {
    const selectedChannels = new Set<string>()
    const selectedAggregates = new Set<string>()
    for (const value of values) {
      if (value.startsWith('aggregate:')) {
        const aggregateId = value.slice('aggregate:'.length).trim()
        if (aggregateId) {
          selectedAggregates.add(aggregateId)
        }
      } else if (value.trim()) {
        selectedChannels.add(value.trim())
      }
    }
    setDraft((current) => ({
      ...current,
      channel_ids: [...selectedChannels],
      aggregate_ids: [...selectedAggregates],
    }))
  }

  const selectedPoolValues = useMemo(
    () => [
      ...draft.aggregate_ids.map((id) => `aggregate:${id}`),
      ...draft.channel_ids,
    ],
    [draft.aggregate_ids, draft.channel_ids]
  )

  const resetDraft = () => {
    setDraft({
      ...EMPTY_DRAFT,
      execution_groups: executionGroups[0] ? [executionGroups[0]] : [],
    })
    setEditingId(null)
  }

  const handleSave = async () => {
    if (!props.userId) return
    const payload = routePayload(draft)
    if (!payload.source_model || !payload.target_model) {
      toast.error(t('Source and target models are required'))
      return
    }
    if (payload.execution_groups.length === 0) {
      toast.error(t('Select at least one execution group'))
      return
    }
    if (!payload.all_groups && payload.groups.length === 0) {
      toast.error(t('Select at least one applicable group'))
      return
    }
    if (
      payload.channel_ids.length === 0 &&
      payload.aggregate_ids.length === 0
    ) {
      toast.error(t('Select at least one channel'))
      return
    }

    setSaving(true)
    try {
      const result = editingId
        ? await updateUserModelRoute(props.userId, editingId, payload)
        : await createUserModelRoute(props.userId, payload)
      if (!result.success) {
        toast.error(result.message || t('Failed to save model route'))
        return
      }
      toast.success(
        editingId ? t('Model route updated') : t('Model route added')
      )
      resetDraft()
      await routesQuery.refetch()
      props.onSuccess?.()
    } catch {
      toast.error(t('Operation failed'))
    } finally {
      setSaving(false)
    }
  }

  const handleDelete = async () => {
    if (!props.userId || !deleteTarget) return
    setDeleting(true)
    try {
      const result = await deleteUserModelRoute(props.userId, deleteTarget.id)
      if (!result.success) {
        toast.error(result.message || t('Failed to delete model route'))
        return
      }
      toast.success(t('Model route deleted'))
      if (editingId === deleteTarget.id) resetDraft()
      setDeleteTarget(null)
      await routesQuery.refetch()
      props.onSuccess?.()
    } catch {
      toast.error(t('Operation failed'))
    } finally {
      setDeleting(false)
    }
  }

  const handleRouteEnabledChange = async (
    route: UserModelRoute,
    enabled: boolean
  ) => {
    if (!props.userId || route.enabled === enabled) return
    setTogglingRouteId(route.id)
    try {
      const result = await setUserModelRouteEnabled(
        props.userId,
        route.id,
        enabled
      )
      if (!result.success) {
        toast.error(result.message || t('Failed to save model route'))
        return
      }
      toast.success(t('Model route updated'))
      await routesQuery.refetch()
      props.onSuccess?.()
    } catch {
      toast.error(t('Operation failed'))
    } finally {
      setTogglingRouteId(null)
    }
  }

  const handleClose = (open: boolean) => {
    if (!open && !saving && !deleting) {
      resetDraft()
      setEditorMode('form')
      setJsonDraft('')
    }
    props.onOpenChange(open)
  }

  const serializeRoutesToJson = (list: UserModelRoute[]) =>
    JSON.stringify(
      list.map((route) => ({
        source_model: route.source_model,
        target_model: route.target_model,
        pool_name: route.pool_name,
        inject_prompt: route.inject_prompt || '',
        execution_group: route.execution_group,
        execution_groups: executionGroupsFromRoute(route),
        all_groups: route.all_groups,
        groups: route.groups || [],
        channel_ids: route.channel_ids || [],
        aggregate_ids: route.aggregate_ids || [],
        enabled: route.enabled,
      })),
      null,
      2
    )

  const handleEditorModeChange = (mode: string) => {
    if (mode !== 'form' && mode !== 'json') return
    if (mode === 'json') {
      setJsonDraft(serializeRoutesToJson(routes))
    }
    setEditorMode(mode)
  }

  const handleJsonSave = async () => {
    if (!props.userId) return
    let parsed: unknown
    try {
      parsed = jsonDraft.trim() === '' ? [] : JSON.parse(jsonDraft)
    } catch {
      toast.error(t('Routes must be a valid JSON array'))
      return
    }
    if (!Array.isArray(parsed)) {
      toast.error(t('Routes must be a valid JSON array'))
      return
    }
    setJsonSaving(true)
    try {
      const result = await replaceUserModelRoutes(
        props.userId,
        parsed as Parameters<typeof replaceUserModelRoutes>[1]
      )
      if (!result.success) {
        toast.error(result.message || t('Failed to save model route'))
        return
      }
      toast.success(t('Model routes replaced'))
      setJsonDraft(serializeRoutesToJson(result.data ?? []))
      await routesQuery.refetch()
      props.onSuccess?.()
    } catch {
      toast.error(t('Operation failed'))
    } finally {
      setJsonSaving(false)
    }
  }

  return {
    draft,
    setDraft,
    editingId,
    setEditingId,
    saving,
    deleteTarget,
    setDeleteTarget,
    deleting,
    editorMode,
    setEditorMode,
    jsonDraft,
    setJsonDraft,
    jsonSaving,
    routesQuery,
    candidatesQuery,
    channelsQuery,
    editorFailed,
    editorLoading,
    channelsFailed,
    channelsLoading,
    channelQueryReady,
    sourceModelOptions,
    targetModelOptions,
    executionGroupOptions,
    applicableGroupOptions,
    channelOptions,
    selectedPoolValues,
    invalidSelectedChannelIds,
    routes,
    routesFailed,
    canSaveRoute,
    togglingRouteId,
    updateChannelSelection,
    resetDraft,
    handleSave,
    handleDelete,
    handleRouteEnabledChange,
    handleClose,
    handleEditorModeChange,
    handleJsonSave,
    draftFromRoute,
  }
}
