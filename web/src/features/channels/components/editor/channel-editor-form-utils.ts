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
import {
  parseModelsString,
  type ChannelFormValues,
} from '../../lib'

export type ModelMappingGuardrail = {
  invalidJson: boolean
  entries: Array<{ source: string; target: string }>
  missingSourceModels: string[]
  exposedTargetModels: string[]
}

export const createEmptyModelMappingGuardrail = (): ModelMappingGuardrail => ({
  invalidJson: false,
  entries: [],
  missingSourceModels: [],
  exposedTargetModels: [],
})

// Mappings already reflected in the model list count as synced, so redirect
// sync only reverts changes made for the channel being edited.
export const getModelMappingSyncBaseline = (
  mapping: string,
  modelsValue: string
): { aliases: Set<string>; targets: Set<string> } => {
  const aliases = new Set<string>()
  const targets = new Set<string>()
  let parsed: unknown
  try {
    parsed = JSON.parse(mapping.trim() || '{}')
  } catch {
    return { aliases, targets }
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { aliases, targets }
  }
  const models = new Set(parseModelsString(modelsValue))
  for (const [rawFrom, rawTo] of Object.entries(parsed)) {
    if (typeof rawTo !== 'string') continue
    const from = rawFrom.trim()
    const to = rawTo.trim()
    if (!from || !to) continue
    if (models.has(from)) aliases.add(from)
    if (!models.has(to)) targets.add(to)
  }
  return { aliases, targets }
}

export const formatModelNames = (models: string[]): string =>
  models.map((model) => `"${model}"`).join(', ')

export const MODEL_MAPPING_PREVIEW_FALLBACK: Array<{
  source: string
  target: string
}> = [{ source: 'client-model', target: 'upstream-model' }]

export const ADVANCED_CUSTOM_ROUTE_TYPE_PREVIEW_LIMIT = 3
export const UPSTREAM_DETECTED_MODEL_PREVIEW_LIMIT = 8

export const SENSITIVE_FORM_FIELDS = [
  'type',
  'base_url',
  'key',
  'openai_organization',
  'other',
  'key_mode',
  'param_override',
  'header_override',
  'settings',
  'setting',
  'advanced_custom',
  'protocol_policy_json',
  'protocol_capabilities_enabled',
  'protocol_selection_mode',
  'protocol_upstream_protocols',
  'protocol_allow_conversion',
  'protocol_allow_lossy_conversion',
  'protocol_model_overrides',
  'context_limits',
  'is_enterprise_account',
  'vertex_key_type',
  'vertex_project_id',
  'vertex_api_version',
  'aws_key_type',
  'aws_api_type',
  'azure_responses_version',
  'force_format',
  'thinking_to_content',
  'proxy',
  'http_protocol',
  'http2_connection_shards',
  'tls_insecure_skip_verify',
  'no_charge_empty_failure',
  'pass_through_body_enabled',
  'responses_websocket_enabled',
  'system_prompt',
  'system_prompt_override',
  'allow_alpha_search',
  'allow_service_tier',
  'disable_store',
  'allow_safety_identifier',
  'allow_include_obfuscation',
  'allow_inference_geo',
  'allow_speed',
  'claude_beta_query',
  'ollama_openai_chat',
  'disable_task_polling_sleep',
  'dify_require_successful_workflow',
  'upstream_model_update_check_enabled',
  'upstream_model_update_auto_sync_enabled',
  'upstream_model_update_ignored_models',
  'aggregate_id',
  'inherit_aggregate_base_url',
  'inherit_aggregate_proxy',
  'inherit_aggregate_client_policy',
  'inherit_aggregate_header_override',
  'client_policy_mode',
  'client_policy_clients',
  'plugin_config',
  'plugin_routes',
  'plugin_config_draft',
] satisfies (keyof ChannelFormValues)[]

export function parseSettingsRecord(
  settings: string | undefined
): Record<string, unknown> {
  if (!settings?.trim()) return {}
  try {
    const parsed = JSON.parse(settings)
    if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
      return parsed as Record<string, unknown>
    }
  } catch {
    return {}
  }
  return {}
}
