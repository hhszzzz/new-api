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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { useSettingsPageDialog } from '@/features/system-settings/components/settings-page-context'

import {
  listPromptWordlists,
  testPromptAuditNode,
  updatePromptAuditConfig,
} from './api'
import {
  CORPUS_DEFAULT_HOT_RETENTION_HOURS,
  CORPUS_DEFAULT_MAX_LOCAL_GB,
  CORPUS_DEFAULT_MEDIA_MAX_MB,
  CORPUS_DEFAULT_DIR,
  CORPUS_DEFAULT_PACK_MAX_HOURS,
  CORPUS_DEFAULT_PACK_MAX_MB,
  FULL_PROMPT_DEFAULT_RUNES,
  QWEN3GUARD_DEFAULT_MODEL,
  promptAuditEndpointDrafts,
  promptAuditEndpointUpdate,
  type PromptAuditEndpointDraft,
  validatePromptAuditConfig,
} from './lib'
import { normalizePromptScopePolicies } from './scopes'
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
    corpus_enabled: config.corpus_enabled ?? false,
    corpus_dir: config.corpus_dir ?? CORPUS_DEFAULT_DIR,
    corpus_store_media: config.corpus_store_media ?? false,
    corpus_media_max_mb:
      config.corpus_media_max_mb ?? CORPUS_DEFAULT_MEDIA_MAX_MB,
    corpus_pack_max_mb: config.corpus_pack_max_mb ?? CORPUS_DEFAULT_PACK_MAX_MB,
    corpus_pack_max_hours:
      config.corpus_pack_max_hours ?? CORPUS_DEFAULT_PACK_MAX_HOURS,
    corpus_max_local_gb:
      config.corpus_max_local_gb ?? CORPUS_DEFAULT_MAX_LOCAL_GB,
    corpus_hot_retention_hours:
      config.corpus_hot_retention_hours ?? CORPUS_DEFAULT_HOT_RETENTION_HOURS,
    global_concurrency: config.global_concurrency,
    endpoint_concurrency: config.endpoint_concurrency,
    output_max_bytes: config.output_max_bytes ?? 8 * 1024 * 1024,
    output_memory_bytes: config.output_memory_bytes ?? 1024 * 1024,
    full_prompt_max_runes:
      config.full_prompt_max_runes ?? FULL_PROMPT_DEFAULT_RUNES,
    endpoints: [],
  }
}

export type PromptAuditSettingsFormProps = {
  initialConfig: PromptAuditConfig
  categories: PromptAuditCategory[]
  availableGroups: string[]
  layout?: 'page' | 'dialog' | 'embedded'
}

export function usePromptAuditSettingsFormState(
  props: PromptAuditSettingsFormProps
) {
  const { initialConfig, availableGroups, layout = 'page' } = props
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
          result.message || t('Failed to save content moderation settings')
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
      toast.success(t('Content moderation log settings saved'))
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

  return {
    config,
    endpoints,
    persistedEndpointIDs,
    groups,
    librariesQuery,
    modelAuditEnabled,
    pendingTestID,
    saveButtonDisabled,
    saveMutation,
    testMutation,
    addEndpoint,
    handleToggleModelAudit,
    moveEndpoint,
    removeEndpoint,
    updateConfig,
    updateEndpoint,
  }
}
