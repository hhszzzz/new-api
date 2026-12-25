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
import { Save } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { RequestProcessingBreadcrumb } from '@/features/request-plugins/components/request-processing-breadcrumb'
import {
  SettingsPageFooterStartPortal,
  SettingsPageFormActions,
  useSettingsPageDialog,
} from '@/features/system-settings/components/settings-page-context'
import { getGroups } from '@/features/users/api'

import {
  getPromptAuditCategories,
  getPromptAuditConfig,
  listPromptWordlists,
  testPromptAuditNode,
  updatePromptAuditConfig,
} from './api'
import { AdvancedLimitsSection } from './components/advanced-limits-section'
import { AuditModelsSection } from './components/audit-models-section'
import { EnforcementSection } from './components/enforcement-section'
import { ScopePoliciesSection } from './components/scope-policies-section'
import {
  FULL_PROMPT_DEFAULT_RUNES,
  QWEN3GUARD_DEFAULT_MODEL,
  promptAuditEndpointDrafts,
  promptAuditEndpointUpdate,
  type PromptAuditEndpointDraft,
  validatePromptAuditConfig,
} from './lib'
import {
  defaultPromptScopePolicies,
  normalizePromptScopePolicies,
} from './scopes'
import {
  auditDirectionLabel,
  promptAuditTestFailureMessage,
} from './test-failure'
import type {
  PromptAuditCategory,
  PromptAuditConfig,
  PromptAuditConfigUpdate,
} from './types'

function promptAuditConfigDraft(
  config: PromptAuditConfig
): PromptAuditConfigUpdate {
  return {
    scope_policies: normalizePromptScopePolicies(config.scope_policies),
    word_filter_enabled: config.word_filter_enabled ?? true,
    mode: config.mode,
    output_mode: config.output_mode ?? 'off',
    resume_mode: config.resume_mode ?? config.mode,
    resume_output_mode:
      config.resume_output_mode ?? config.output_mode ?? 'off',
    blocking_latest_turn_only: config.blocking_latest_turn_only ?? true,
    probe_block_enabled: config.probe_block_enabled ?? false,
    probe_phrases: config.probe_phrases ?? [],
    probe_semantic_enabled: config.probe_semantic_enabled ?? false,
    probe_semantic_threshold: config.probe_semantic_threshold,
    probe_include_admins: config.probe_include_admins ?? false,
    include_admins: config.include_admins ?? true,
    record_all: config.record_all ?? true,
    expand_base64: config.expand_base64 ?? true,
    inspect_attachments: config.inspect_attachments ?? true,
    inspect_images: config.inspect_images ?? true,
    manual_wordlist_action: config.manual_wordlist_action ?? 'block',
    enabled_categories: [...config.enabled_categories],
    controversial_block_categories: [
      ...(config.controversial_block_categories ?? []),
    ],
    review_enabled: config.review_enabled ?? false,
    review_prompt: config.review_prompt ?? '',
    all_groups: config.all_groups,
    groups: [...config.groups],
    total_timeout_ms: config.total_timeout_ms,
    chunk_overlap: config.chunk_overlap,
    chunk_concurrency: config.chunk_concurrency ?? 4,
    cache_ttl_seconds: config.cache_ttl_seconds,
    worker_count: config.worker_count,
    max_attempts: config.max_attempts,
    retention_days: config.retention_days,
    shared_content_enabled: config.shared_content_enabled ?? false,
    global_concurrency: config.global_concurrency,
    endpoint_concurrency: config.endpoint_concurrency,
    output_max_bytes: config.output_max_bytes ?? 8 * 1024 * 1024,
    output_memory_bytes: config.output_memory_bytes ?? 1024 * 1024,
    full_prompt_max_runes:
      config.full_prompt_max_runes ?? FULL_PROMPT_DEFAULT_RUNES,
    endpoints: [],
  }
}

type PromptAuditSettingsFormProps = {
  initialConfig: PromptAuditConfig
  categories: PromptAuditCategory[]
  availableGroups: string[]
  layout?: 'page' | 'dialog' | 'embedded'
}

function PromptAuditSettingsForm({
  initialConfig,
  categories,
  availableGroups,
  layout = 'page',
}: PromptAuditSettingsFormProps) {
  const { t } = useTranslation()
  const { onSaveSuccess } = useSettingsPageDialog()
  const queryClient = useQueryClient()
  const librariesQuery = useQuery({
    queryKey: ['prompt-audit', 'wordlists'],
    queryFn: listPromptWordlists,
  })
  const [config, setConfig] = useState<PromptAuditConfigUpdate>(() =>
    promptAuditConfigDraft(initialConfig)
  )
  const [endpoints, setEndpoints] = useState<PromptAuditEndpointDraft[]>(() =>
    promptAuditEndpointDrafts(initialConfig.endpoints)
  )
  const persistedEndpointIDs = new Set(
    initialConfig.endpoints.map((model) => model.id)
  )

  const saveMutation = useMutation({
    mutationFn: async () => {
      const payload: PromptAuditConfigUpdate = {
        ...config,
        probe_phrases: [
          ...new Set(
            (config.probe_phrases ?? [])
              .map((phrase) => phrase.trim())
              .filter(Boolean)
          ),
        ],
        groups: [
          ...new Set(
            config.groups.map((group) => group.trim()).filter(Boolean)
          ),
        ],
        endpoints: endpoints.map(promptAuditEndpointUpdate),
      }
      if (layout === 'dialog') {
        delete payload.word_filter_enabled
      }
      const validationError = validatePromptAuditConfig(payload)
      if (validationError) throw new Error(t(validationError))
      const result = await updatePromptAuditConfig(payload)
      if (!result.success || !result.data) {
        throw new Error(
          result.message || t('Failed to save prompt log settings')
        )
      }
      return result
    },
    onSuccess: (result) => {
      queryClient.setQueryData(['prompt-audit', 'config'], result)
      void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
      if (result.data) {
        setConfig(promptAuditConfigDraft(result.data))
        setEndpoints(promptAuditEndpointDrafts(result.data.endpoints))
      }
      toast.success(t('Prompt log settings saved'))
      if (layout === 'dialog') {
        onSaveSuccess?.()
      }
    },
    onError: (error) => toast.error(error.message),
  })
  const testMutation = useMutation({
    mutationFn: async (id: string) => {
      const result = await testPromptAuditNode(id)
      if (!result.success || !result.data) {
        // Name the cause the backend measured. Collapsing every kind into
        // "test failed" left a rejected token, a redirecting base URL, an
        // unreadable verdict, and a model that ignores assistant messages
        // looking identical.
        throw new Error(
          result.data
            ? promptAuditTestFailureMessage(t, result.data)
            : result.message || t('Audit model test failed')
        )
      }
      return result.data
    },
    onSuccess: (result) => {
      toast.success(
        result.tested_directions?.length
          ? t('Audit model passed {{directions}} tests in {{latency}} ms', {
              latency: result.latency_ms,
              directions: result.tested_directions
                .map((direction) => auditDirectionLabel(t, direction))
                .join(', '),
            })
          : t('Audit model responded in {{latency}} ms with {{safety}}', {
              latency: result.latency_ms,
              safety: result.safety || result.decision,
            })
      )
    },
    onError: (error) => toast.error(error.message),
  })

  const updateConfig = (patch: Partial<PromptAuditConfigUpdate>) => {
    setConfig((current) => {
      const next = { ...current, ...patch }
      if (
        (patch.mode !== undefined || patch.output_mode !== undefined) &&
        (next.mode !== 'off' || (next.output_mode ?? 'off') !== 'off')
      ) {
        next.resume_mode = next.mode
        next.resume_output_mode = next.output_mode ?? 'off'
      }
      return next
    })
  }

  const updateEndpoint = (
    index: number,
    update: Partial<PromptAuditEndpointDraft>
  ) => {
    setEndpoints((current) =>
      current.map((endpoint, endpointIndex) =>
        endpointIndex === index ? { ...endpoint, ...update } : endpoint
      )
    )
  }

  const moveEndpoint = (index: number, offset: -1 | 1) => {
    setEndpoints((current) => {
      const next = [...current]
      const target = index + offset
      if (target < 0 || target >= next.length) return current
      ;[next[index], next[target]] = [next[target], next[index]]
      return next
    })
  }

  const removeEndpoint = (index: number) => {
    setEndpoints((current) =>
      current.filter((_, endpointIndex) => endpointIndex !== index)
    )
  }

  const addEndpoint = (clientKey: string) => {
    setEndpoints((current) => [
      ...current,
      {
        client_key: clientKey,
        original_id: '',
        original_base_url: '',
        id: '',
        name: '',
        base_url: '',
        model: QWEN3GUARD_DEFAULT_MODEL,
        timeout_ms: 3000,
        input_limit: 4000,
        concurrency: config.endpoint_concurrency,
        enabled: true,
        purpose: 'classify',
        protocol: 'qwen3guard',
        directions: ['input', 'output'],
        // A Qwen3Guard node answers with a label, so the TypeSafe thresholds do
        // not apply to it; 0 is the server's "use the protocol default".
        block_threshold: 0,
        review_threshold: 0,
        has_token: false,
        token: '',
        token_changed: true,
      },
    ])
  }

  const groups = [...new Set([...availableGroups, ...config.groups])].sort()
  // testMutation.variables survives a successful run, so gate on isPending here
  // and hand the section a plain id.
  const pendingTestID = testMutation.isPending
    ? (testMutation.variables ?? null)
    : null

  const saveButtonDisabled =
    saveMutation.isPending || librariesQuery.isPending || librariesQuery.isError

  const modelAuditEnabled =
    config.mode !== 'off' || (config.output_mode ?? 'off') !== 'off'

  const handleToggleModelAudit = (checked: boolean) => {
    if (!checked) {
      const outputMode = config.output_mode ?? 'off'
      updateConfig({
        mode: 'off',
        output_mode: 'off',
        resume_mode:
          config.mode !== 'off' || outputMode !== 'off'
            ? config.mode
            : (config.resume_mode ?? 'off'),
        resume_output_mode:
          config.mode !== 'off' || outputMode !== 'off'
            ? outputMode
            : (config.resume_output_mode ?? 'off'),
      })
      return
    }
    const prev = {
      mode: config.resume_mode ?? 'off',
      output_mode: config.resume_output_mode ?? 'off',
    }
    if (prev && (prev.mode !== 'off' || prev.output_mode !== 'off')) {
      updateConfig({
        mode: prev.mode,
        output_mode: prev.output_mode,
        resume_mode: prev.mode,
        resume_output_mode: prev.output_mode,
      })
      return
    }
    const hasInputNode = endpoints.some(
      (endpoint) =>
        endpoint.enabled &&
        endpoint.purpose === 'classify' &&
        (endpoint.directions.length === 0 ||
          endpoint.directions.includes('input'))
    )
    const hasOutputNode = endpoints.some(
      (endpoint) =>
        endpoint.enabled &&
        endpoint.purpose === 'classify' &&
        (endpoint.directions.length === 0 ||
          endpoint.directions.includes('output'))
    )
    if (!hasInputNode && hasOutputNode) {
      updateConfig({
        mode: 'off',
        output_mode: 'async_audit',
        resume_mode: 'off',
        resume_output_mode: 'async_audit',
      })
      return
    }
    updateConfig({
      mode: 'async_audit',
      output_mode: 'off',
      resume_mode: 'async_audit',
      resume_output_mode: 'off',
    })
  }

  if (layout === 'dialog' || layout === 'embedded') {
    return (
      <>
        {layout === 'embedded' && (
          <div className='flex justify-end'>
            <Button
              type='button'
              disabled={saveButtonDisabled}
              onClick={() => saveMutation.mutate()}
            >
              <Save className='size-4' />
              {saveMutation.isPending ? t('Saving...') : t('Save settings')}
            </Button>
          </div>
        )}
        {layout === 'embedded' ? (
          <label className='flex items-center gap-2.5 text-sm'>
            <Switch
              aria-label={t('Enable {{name}}', { name: t('Prompt audit') })}
              checked={modelAuditEnabled}
              disabled={saveMutation.isPending}
              onCheckedChange={handleToggleModelAudit}
            />
            {t('Enabled')}
          </label>
        ) : (
          <SettingsPageFooterStartPortal>
            <label className='flex items-center gap-2.5 text-sm'>
              <Switch
                aria-label={t('Enable {{name}}', { name: t('Prompt audit') })}
                checked={modelAuditEnabled}
                disabled={saveMutation.isPending}
                onCheckedChange={handleToggleModelAudit}
              />
              {t('Enabled')}
            </label>
          </SettingsPageFooterStartPortal>
        )}
        <SettingsPageFormActions
          onSave={() => saveMutation.mutate()}
          isSaving={saveMutation.isPending}
          isSaveDisabled={saveButtonDisabled}
        />
        <Tabs defaultValue='enforcement' className='w-full gap-4'>
          <TabsList className='flex-wrap'>
            <TabsTrigger value='enforcement' className='px-3'>
              {t('Enforcement policy')}
            </TabsTrigger>
            <TabsTrigger value='models' className='px-3'>
              <span>{t('Audit models')}</span>
              {endpoints.length > 0 && (
                <Badge variant='secondary' className='h-4 px-1.5 text-[11px]'>
                  {endpoints.length}
                </Badge>
              )}
            </TabsTrigger>
            <TabsTrigger value='scopes' className='px-3'>
              {t('Inspection rules by source')}
            </TabsTrigger>
            <TabsTrigger value='advanced' className='px-3'>
              {t('Advanced parameters')}
            </TabsTrigger>
          </TabsList>
          <TabsContent value='enforcement'>
            <EnforcementSection
              config={config}
              categories={categories}
              groups={groups}
              onChange={updateConfig}
            />
          </TabsContent>
          <TabsContent value='models'>
            <AuditModelsSection
              endpoints={endpoints}
              persistedEndpointIDs={persistedEndpointIDs}
              pendingTestID={pendingTestID}
              hideTitle
              onAdd={addEndpoint}
              onChange={updateEndpoint}
              onMove={moveEndpoint}
              onRemove={removeEndpoint}
              onTest={(endpoint) => testMutation.mutate(endpoint.id)}
            />
          </TabsContent>
          <TabsContent value='scopes'>
            <div className='flex w-full flex-col gap-4'>
              {librariesQuery.isPending && <LoadingState />}
              {librariesQuery.isError && (
                <ErrorState
                  description={librariesQuery.error.message}
                  onRetry={() => void librariesQuery.refetch()}
                />
              )}
              {librariesQuery.isSuccess && (
                <ScopePoliciesSection
                  policies={
                    config.scope_policies ?? defaultPromptScopePolicies()
                  }
                  libraries={librariesQuery.data}
                  wordFilterEnabled={initialConfig.word_filter_enabled ?? true}
                  hideWordFilterToggle
                  onChange={(scope_policies) =>
                    updateConfig({ scope_policies })
                  }
                  onWordFilterChange={(word_filter_enabled) =>
                    updateConfig({ word_filter_enabled })
                  }
                />
              )}
            </div>
          </TabsContent>
          <TabsContent value='advanced'>
            <AdvancedLimitsSection
              config={config}
              onChange={updateConfig}
              collapsible={false}
            />
          </TabsContent>
        </Tabs>
      </>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Breadcrumb>
        <RequestProcessingBreadcrumb current={t('Prompt audit settings')} />
      </SectionPageLayout.Breadcrumb>
      <SectionPageLayout.Title>
        {t('Prompt audit settings')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          disabled={saveButtonDisabled}
          onClick={() => saveMutation.mutate()}
        >
          <Save className='size-4' />
          {saveMutation.isPending ? t('Saving...') : t('Save settings')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex w-full flex-col gap-6'>
          {librariesQuery.isPending && <LoadingState />}
          {librariesQuery.isError && (
            <ErrorState
              description={librariesQuery.error.message}
              onRetry={() => void librariesQuery.refetch()}
            />
          )}

          <EnforcementSection
            config={config}
            categories={categories}
            groups={groups}
            onChange={updateConfig}
          />

          <AuditModelsSection
            endpoints={endpoints}
            persistedEndpointIDs={persistedEndpointIDs}
            pendingTestID={pendingTestID}
            onAdd={addEndpoint}
            onChange={updateEndpoint}
            onMove={moveEndpoint}
            onRemove={removeEndpoint}
            onTest={(endpoint) => testMutation.mutate(endpoint.id)}
          />

          {librariesQuery.isSuccess && (
            <ScopePoliciesSection
              policies={config.scope_policies ?? defaultPromptScopePolicies()}
              libraries={librariesQuery.data}
              wordFilterEnabled={config.word_filter_enabled ?? true}
              onChange={(scope_policies) => updateConfig({ scope_policies })}
              onWordFilterChange={(word_filter_enabled) =>
                updateConfig({ word_filter_enabled })
              }
            />
          )}

          <AdvancedLimitsSection config={config} onChange={updateConfig} />
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function usePromptAuditSettingsData() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const configQuery = useQuery({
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
  })
  const categoriesQuery = useQuery({
    queryKey: ['prompt-audit', 'categories'],
    queryFn: async () => {
      const result = await getPromptAuditCategories()
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load risk categories'))
      }
      return result.data
    },
    staleTime: 5 * 60 * 1000,
  })
  const groupsQuery = useQuery({
    queryKey: ['groups', 'prompt-audit-settings'],
    queryFn: async () => {
      const result = await getGroups()
      return result.success ? (result.data ?? []) : []
    },
    staleTime: 5 * 60 * 1000,
  })

  return {
    t,
    queryClient,
    configQuery,
    categoriesQuery,
    groupsQuery,
  }
}

export function PromptAuditSettingsDialogContent() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()

  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return <LoadingState />
  }

  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <ErrorState
        description={error?.message || t('Prompt log settings are unavailable')}
        onRetry={() =>
          void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
        }
      />
    )
  }

  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
      layout='dialog'
    />
  )
}

export function PromptAuditSettingsInlineContent() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()
  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return <LoadingState />
  }
  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <ErrorState
        description={error?.message || t('Prompt log settings are unavailable')}
        onRetry={() =>
          void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
        }
      />
    )
  }
  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
      layout='embedded'
    />
  )
}

export function PromptAuditSettings() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()

  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Breadcrumb>
          <RequestProcessingBreadcrumb current={t('Prompt audit settings')} />
        </SectionPageLayout.Breadcrumb>
        <SectionPageLayout.Title>
          {t('Prompt audit settings')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <LoadingState />
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Breadcrumb>
          <RequestProcessingBreadcrumb current={t('Prompt audit settings')} />
        </SectionPageLayout.Breadcrumb>
        <SectionPageLayout.Title>
          {t('Prompt audit settings')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <ErrorState
            description={
              error?.message || t('Prompt log settings are unavailable')
            }
            onRetry={() =>
              void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
            }
          />
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
    />
  )
}
