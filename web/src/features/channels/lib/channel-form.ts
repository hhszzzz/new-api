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
import { z } from 'zod'

import {
  inheritedProtocolPolicy,
  parseProtocolPolicy,
} from '@/features/protocols/policy'

import {
  CLAUDE_FIELD_PASSTHROUGH_TYPES,
  CHANNEL_TYPE_NEW_API,
  CHANNEL_TYPE_OLLAMA,
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_VLLM,
  CHANNEL_TYPE_SGLANG,
  CHANNEL_STATUS,
  ERROR_MESSAGES,
  FIELD_PASSTHROUGH_TYPES,
  MODEL_FETCHABLE_TYPES,
  OPENAI_FIELD_PASSTHROUGH_TYPES,
} from '../constants'
import {
  channelScheduleSchema,
  channelUserRateLimitSchema,
  type Channel,
  type ProtocolCapabilities,
  type ProtocolSelectionMode,
  type UpstreamProtocol,
} from '../types'
import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  advancedCustomConfigUsesRelativeUpstreamPath,
  hasValidAdvancedCustomModelListRoute,
  parseAdvancedCustomConfig,
  stringifyAdvancedCustomConfig,
  validateAdvancedCustomConfig,
} from './advanced-custom'
import { readTaskExtendPluginKeys } from './channel-plugin-extensions'
import {
  createEmptyChannelSchedule,
  normalizeChannelSchedule,
} from './channel-schedule'
import {
  contextLimitsTextSchema,
  formatContextLimits,
  parseContextLimits,
} from './context-limits'
import {
  UPSTREAM_PROTOCOLS,
  formatProtocolModelOverrides,
  parseProtocolModelOverrides,
  protocolConversionMode,
  protocolModelOverridesTextSchema,
  protocolSelectionMode,
} from './protocol-capabilities'
import { supportsResponsesWebSocket } from './responses-websocket'

// ============================================================================
// Form Validation Schema
// ============================================================================

const SUPPORTED_PROXY_PROTOCOLS = new Set([
  'http:',
  'https:',
  'socks5:',
  'socks5h:',
])

function isOptionalProxyURL(value: string | undefined): boolean {
  const trimmedValue = value?.trim() || ''
  if (!trimmedValue) return true

  const schemeSeparatorIndex = trimmedValue.indexOf('://')
  if (schemeSeparatorIndex <= 0) return false

  const authorityAndSuffix = trimmedValue.slice(schemeSeparatorIndex + 3)
  const suffixIndex = authorityAndSuffix.search(/[/?#]/)
  if (suffixIndex >= 0 && authorityAndSuffix.slice(suffixIndex) !== '/') {
    return false
  }

  try {
    const parsedURL = new URL(trimmedValue)
    return (
      SUPPORTED_PROXY_PROTOCOLS.has(parsedURL.protocol) &&
      Boolean(parsedURL.hostname) &&
      parsedURL.port !== '0'
    )
  } catch {
    return false
  }
}

export const HTTP_PROTOCOL_AUTO = 'auto'
export const HTTP_PROTOCOL_HTTP1 = 'http1'
export const MAX_HTTP2_CONNECTION_SHARDS = 8

export function normalizeHttpProtocol(
  value: string | undefined | null
): 'auto' | 'http1' {
  const normalized = String(value || '')
    .trim()
    .toLowerCase()
  if (normalized === HTTP_PROTOCOL_HTTP1) {
    return HTTP_PROTOCOL_HTTP1
  }
  return HTTP_PROTOCOL_AUTO
}

export function normalizeHttp2ConnectionShards(
  value: number | undefined | null
): number {
  if (value == null || Number.isNaN(value) || value === 0) {
    return 1
  }
  if (value < 1) {
    return 1
  }
  if (value > MAX_HTTP2_CONNECTION_SHARDS) {
    return MAX_HTTP2_CONNECTION_SHARDS
  }
  return value
}

function parseOptionalJson(value: string | undefined): unknown {
  if (!value?.trim()) return undefined
  return JSON.parse(value)
}

function isJsonObjectValue(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isOptionalJsonObject(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    return parsed === undefined || isJsonObjectValue(parsed)
  } catch {
    return false
  }
}

function isOptionalSensitiveWordsReplace(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!isJsonObjectValue(parsed)) return false
    return Object.entries(parsed).every(
      ([source, replacement]) =>
        source.trim().length > 0 && typeof replacement === 'string'
    )
  } catch {
    return false
  }
}

function isOptionalSensitivePatternsReplace(
  value: string | undefined
): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!Array.isArray(parsed)) return false
    return parsed.every(
      (rule) =>
        isJsonObjectValue(rule) &&
        typeof rule.pattern === 'string' &&
        rule.pattern.trim().length > 0 &&
        typeof rule.replacement === 'string'
    )
  } catch {
    return false
  }
}

function isOptionalModelMapping(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!isJsonObjectValue(parsed)) return false
    return Object.values(parsed).every((item) => typeof item === 'string')
  } catch {
    return false
  }
}

function isOptionalStatusCodeMapping(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (!isJsonObjectValue(parsed)) return false
    return Object.entries(parsed).every(([from, to]) => {
      const fromCode = Number(from)
      const toCode = Number(to)
      return (
        Number.isInteger(fromCode) &&
        Number.isInteger(toCode) &&
        fromCode >= 100 &&
        fromCode <= 599 &&
        toCode >= 100 &&
        toCode <= 599
      )
    })
  } catch {
    return false
  }
}

function isCodexCredential(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    return (
      isJsonObjectValue(parsed) &&
      typeof parsed.access_token === 'string' &&
      parsed.access_token.trim().length > 0 &&
      typeof parsed.account_id === 'string' &&
      parsed.account_id.trim().length > 0
    )
  } catch {
    return false
  }
}

function isVertexJsonKey(value: string | undefined): boolean {
  try {
    const parsed = parseOptionalJson(value)
    if (parsed === undefined) return true
    if (Array.isArray(parsed)) {
      return parsed.every((item) => isJsonObjectValue(item))
    }
    return isJsonObjectValue(parsed)
  } catch {
    return false
  }
}

function addRequiredIssue(
  ctx: z.RefinementCtx,
  path: string,
  message: string
): void {
  ctx.addIssue({
    code: z.ZodIssueCode.custom,
    path: [path],
    message,
  })
}

const channelFormShape = {
    name: z.string().min(1, ERROR_MESSAGES.REQUIRED_NAME),
    type: z.number().min(0, ERROR_MESSAGES.REQUIRED_TYPE),
    base_url: z.string().optional(),
    task_plugin_key: z.string().optional(),
    task_extend_plugin_keys: z.array(z.string()).optional(),
    request_plugins: z.array(z.string()).optional(),
    key: z.string(),
    openai_organization: z.string().optional(),
    models: z.string().min(1, ERROR_MESSAGES.REQUIRED_MODELS),
    group: z.array(z.string()).min(1, ERROR_MESSAGES.REQUIRED_GROUP),
    model_mapping: z
      .string()
      .optional()
      .refine(
        isOptionalModelMapping,
        'Model mapping must be a JSON object with string values'
      ),
    priority: z.number().optional(),
    weight: z.number().optional(),
    rpm_limit: z.number().int().min(1).max(2_147_483_647).nullish(),
    concurrency_limit: z.number().int().min(1).max(2_147_483_647).nullish(),
    user_rate_limits: z
      .array(channelUserRateLimitSchema)
      .optional()
      .refine(
        (limits) =>
          (limits ?? []).every(
            (limit) =>
              limit.rpm_limit != null ||
              limit.concurrency_limit != null ||
              (limit.priority != null && limit.priority !== 0)
          ),
        'Each user override needs RPM, concurrency, or a non-zero priority'
      ),
    model_concurrency_limits: z
      .array(
        z.object({
          model_name: z.string().trim().min(1),
          concurrency_limit: z.number().int().min(1).max(2_147_483_647),
        })
      )
      .optional()
      .refine(
        (limits) => (limits ?? []).length <= 500,
        'No more than 500 model concurrency limits'
      )
      .refine(
        (limits) =>
          new Set((limits ?? []).map((limit) => limit.model_name)).size ===
          (limits ?? []).length,
        'Model concurrency limits must not contain duplicate model names'
      ),
    test_model: z.string().optional(),
    auto_ban: z.number().optional(),
    status: z.number(),
    status_code_mapping: z
      .string()
      .optional()
      .refine(
        isOptionalStatusCodeMapping,
        'Status code mapping must use valid HTTP status codes'
      ),
    tag: z.string().optional(),
    remark: z
      .string()
      .max(255, 'Remark must be less than 255 characters')
      .optional(),
    schedule: channelScheduleSchema,
    setting: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    param_override: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    header_override: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    settings: z
      .string()
      .optional()
      .refine(isOptionalJsonObject, ERROR_MESSAGES.INVALID_JSON),
    advanced_custom: z.string().optional(),
    other: z.string().optional(),
    aggregate_id: z.number().int().positive().nullable().optional(),
    inherit_aggregate_base_url: z.boolean().optional(),
    inherit_aggregate_proxy: z.boolean().optional(),
    inherit_aggregate_client_policy: z.boolean().optional(),
    inherit_aggregate_header_override: z.boolean().optional(),
    client_policy_mode: z.enum(['unrestricted', 'allow', 'deny']).optional(),
    client_policy_clients: z.string().optional(),
    protocol_policy_json: z
      .string()
      .refine(
        (value) => parseProtocolPolicy(value) !== null,
        'Invalid protocol policy JSON'
      )
      .optional(),
    protocol_capabilities_enabled: z.boolean().optional(),
    protocol_selection_mode: z.enum(['strict', 'auto']).optional(),
    protocol_upstream_protocols: z
      .array(z.enum(UPSTREAM_PROTOCOLS))
      .refine(
        (protocols) => new Set(protocols).size === protocols.length,
        'Upstream protocols must not contain duplicates'
      )
      .optional(),
    protocol_allow_conversion: z.enum(['inherit', 'allow', 'deny']).optional(),
    protocol_allow_lossy_conversion: z.boolean().optional(),
    protocol_model_overrides: protocolModelOverridesTextSchema.optional(),
    context_limits: contextLimitsTextSchema.optional(),
    sensitive_words_replace: z
      .string()
      .optional()
      .refine(
        isOptionalSensitiveWordsReplace,
        'Sensitive word replacements must be a JSON object with string values'
      ),
    sensitive_patterns_replace: z
      .string()
      .optional()
      .refine(
        isOptionalSensitivePatternsReplace,
        'Sensitive pattern replacements must be a JSON array of pattern/replacement objects'
      ),
    admission_wait_timeout_ms: z.number().int().min(1_000).max(300_000),
    admission_heartbeat_interval_ms: z.number().int().min(1_000).max(30_000),
    admission_max_waiting_total: z.number().int().min(1).max(1_000),
    admission_max_waiting_per_user: z.number().int().min(1).max(1_000),
    admission_soup_mode: z.enum(['interval', 'ratio', 'off']),
    admission_soup_after_ms: z.number().int().min(0).max(300_000),
    admission_soup_interval_ms: z.number().int().min(1_000).max(600_000),
    admission_soup_ratio_percent: z.number().int().min(1).max(50),
    admission_retry_after_seconds: z.number().int().min(1).max(300),
    quota_cooldown_enabled: z.boolean(),
    quota_cooldown_mode: z.enum(['fixed', 'daily_reset', 'upstream_reset']),
    quota_cooldown_duration_seconds: z.number().int().min(60).max(2_592_000),
    quota_cooldown_daily_reset_time: z.string(),
    quota_cooldown_timezone: z.string().min(1).max(128),
    quota_cooldown_fallback_duration_seconds: z
      .number()
      .int()
      .min(60)
      .max(2_592_000),
    quota_cooldown_match_phrases: z.string(),
    // Multi-key options (not sent to backend directly)
    multi_key_mode: z.enum(['single', 'batch', 'multi_to_single']).optional(),
    multi_key_type: z.enum(['random', 'polling']).optional(),
    batch_add_set_key_prefix_2_name: z.boolean().optional(),
    key_mode: z.enum(['append', 'replace']).optional(), // For editing multi-key channels
    // Channel extra settings (stored in setting JSON, not sent directly)
    force_format: z.boolean().optional(),
    thinking_to_content: z.boolean().optional(),
    proxy: z
      .string()
      .optional()
      .refine(isOptionalProxyURL, ERROR_MESSAGES.INVALID_PROXY),
    http_protocol: z.enum(['auto', 'http1']).optional(),
    http2_connection_shards: z.number().int().optional(),
    tls_insecure_skip_verify: z.boolean().optional(),
    no_charge_empty_failure: z.boolean().optional(),
    pass_through_body_enabled: z.boolean().optional(),
    responses_websocket_enabled: z.boolean().optional(),
    system_prompt: z.string().optional(),
    system_prompt_override: z.boolean().optional(),
    // Type-specific settings (stored in settings JSON)
    is_enterprise_account: z.boolean().optional(), // OpenRouter specific
    vertex_key_type: z.enum(['json', 'api_key']).optional(), // Vertex AI specific
    vertex_project_id: z.string().optional(), // Vertex AI specific (api_key mode only)
    vertex_api_version: z.enum(['v1', 'v1beta1']).optional(), // Vertex AI Google model (Gemini, Imagen) path version
    aws_key_type: z.enum(['ak_sk', 'api_key']).optional(), // AWS specific
    aws_api_type: z.enum(['invoke_model', 'mantle']).optional(),
    azure_responses_version: z.string().optional(), // Azure specific
    allow_alpha_search: z.boolean().optional(), // OpenAI-compatible /v1/alpha/search endpoint
    // Field passthrough controls (stored in settings JSON)
    allow_service_tier: z.boolean().optional(), // OpenAI/Anthropic
    disable_store: z.boolean().optional(), // OpenAI only
    allow_safety_identifier: z.boolean().optional(), // OpenAI only
    allow_include_obfuscation: z.boolean().optional(), // OpenAI: include usage obfuscation
    allow_inference_geo: z.boolean().optional(), // OpenAI/Anthropic: inference geography
    allow_speed: z.boolean().optional(), // Anthropic: speed mode control
    claude_beta_query: z.boolean().optional(), // Anthropic: beta query passthrough
    ollama_openai_chat: z.boolean().optional(), // Ollama: OpenAI-compatible /v1/chat/completions instead of native /api/chat
    disable_task_polling_sleep: z.boolean().optional(),
    dify_require_successful_workflow: z.boolean().optional(),
    // Upstream model update settings (stored in settings JSON)
    upstream_model_update_check_enabled: z.boolean().optional(),
    upstream_model_update_auto_sync_enabled: z.boolean().optional(),
    upstream_model_update_ignored_models: z.string().optional(),
    disable_model_on_error: z.boolean().optional(),
    prompt_audit_exempt: z.boolean().optional(),
    // The bound plugin's channel settings (type 61, stored in settings JSON)
    plugin_config: z.record(z.string(), z.unknown()).optional(),
    // Switches of the bound plugin's relay routes that differ from their
    // defaults (type 61, stored in settings JSON)
    plugin_routes: z.record(z.string(), z.boolean()).optional(),
    // Their values as typed, null until edited (not sent to backend)
    plugin_config_draft: z
      .record(z.string(), z.unknown())
      .nullable()
      .optional(),
}

const channelFormBaseSchema = z.object(channelFormShape)

function validateChannelFormRules(
  data: z.infer<typeof channelFormBaseSchema>,
  ctx: z.RefinementCtx
) {
    if (data.quota_cooldown_enabled) {
      if (
        data.quota_cooldown_mode === 'daily_reset' &&
        !/^([01]\d|2[0-3]):[0-5]\d$/.test(data.quota_cooldown_daily_reset_time)
      ) {
        addRequiredIssue(
          ctx,
          'quota_cooldown_daily_reset_time',
          'Use HH:mm for the daily reset time'
        )
      }
      if (
        data.quota_cooldown_mode !== 'fixed' &&
        data.quota_cooldown_fallback_duration_seconds < 60
      ) {
        addRequiredIssue(
          ctx,
          'quota_cooldown_fallback_duration_seconds',
          'Fallback duration must be at least 60 seconds'
        )
      }
      const quotaPhrases = data.quota_cooldown_match_phrases
        .split('\n')
        .map((phrase) => phrase.trim())
        .filter(Boolean)
      if (quotaPhrases.length > 50) {
        addRequiredIssue(
          ctx,
          'quota_cooldown_match_phrases',
          'No more than 50 quota phrases'
        )
      }
      if (quotaPhrases.some((phrase) => [...phrase].length > 256)) {
        addRequiredIssue(
          ctx,
          'quota_cooldown_match_phrases',
          'Quota phrases must not exceed 256 characters'
        )
      }
      const normalizedQuotaPhrases = quotaPhrases.map((phrase) =>
        phrase.toLocaleLowerCase()
      )
      if (
        new Set(normalizedQuotaPhrases).size !== normalizedQuotaPhrases.length
      ) {
        addRequiredIssue(
          ctx,
          'quota_cooldown_match_phrases',
          'Quota phrases must be unique'
        )
      }
    }
    if (
      data.admission_max_waiting_per_user > data.admission_max_waiting_total
    ) {
      addRequiredIssue(
        ctx,
        'admission_max_waiting_per_user',
        'Per-user queue limit cannot exceed the channel queue limit'
      )
    }

    if (
      (data.user_rate_limits ?? []).some(
        (limit) => limit.priority != null && limit.priority !== 0
      ) &&
      (data.concurrency_limit ?? 0) <= 0
    ) {
      addRequiredIssue(
        ctx,
        'concurrency_limit',
        'User priorities require a positive channel concurrency limit'
      )
    }

    if (
      data.protocol_policy_json === undefined &&
      data.protocol_capabilities_enabled === true &&
      (data.protocol_selection_mode ?? 'strict') === 'strict' &&
      (!data.protocol_upstream_protocols ||
        data.protocol_upstream_protocols.length === 0)
    ) {
      addRequiredIssue(
        ctx,
        'protocol_upstream_protocols',
        'Select at least one upstream protocol'
      )
    }

    if (
      data.schedule.starts_at &&
      data.schedule.expires_at &&
      data.schedule.starts_at >= data.schedule.expires_at
    ) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['schedule', 'expires_at'],
        message: 'Disable time must be later than enable time',
      })
    }

    if (
      [
        3,
        8,
        36,
        45,
        CHANNEL_TYPE_NEW_API,
        CHANNEL_TYPE_TASK_PLUGIN,
        CHANNEL_TYPE_VLLM,
        CHANNEL_TYPE_SGLANG,
      ].includes(data.type) &&
      !data.base_url?.trim()
    ) {
      addRequiredIssue(
        ctx,
        'base_url',
        'Base URL is required for this channel type'
      )
    }
    if (
      data.type === CHANNEL_TYPE_TASK_PLUGIN &&
      !data.task_plugin_key?.trim()
    ) {
      addRequiredIssue(ctx, 'task_plugin_key', 'Task plugin is required')
    }

    if (data.type === CHANNEL_TYPE_ADVANCED_CUSTOM) {
      const advancedCustomConfig = parseAdvancedCustomConfig(
        data.advanced_custom
      )
      const advancedCustomError =
        validateAdvancedCustomConfig(advancedCustomConfig)
      if (advancedCustomError) {
        addRequiredIssue(ctx, 'advanced_custom', advancedCustomError.message)
      }
      if (
        advancedCustomConfigUsesRelativeUpstreamPath(advancedCustomConfig) &&
        !data.base_url?.trim()
      ) {
        addRequiredIssue(
          ctx,
          'base_url',
          'Base URL is required when an advanced route uses an upstream path'
        )
      }
      if (
        data.upstream_model_update_check_enabled === true &&
        !hasValidAdvancedCustomModelListRoute(advancedCustomConfig)
      ) {
        addRequiredIssue(
          ctx,
          'upstream_model_update_check_enabled',
          'OpenAI Models route is required to enable upstream model checks'
        )
      }
    }

    if ([3, 18, 21, 39, 41, 49].includes(data.type) && !data.other?.trim()) {
      addRequiredIssue(
        ctx,
        'other',
        'This channel type requires additional configuration'
      )
    }

    if (data.type === 57) {
      if (data.multi_key_mode && data.multi_key_mode !== 'single') {
        addRequiredIssue(
          ctx,
          'multi_key_mode',
          'Codex channels do not support batch creation'
        )
      }
      if (data.key?.trim() && !isCodexCredential(data.key)) {
        addRequiredIssue(
          ctx,
          'key',
          'Codex credential must be a JSON object with access_token and account_id'
        )
      }
    }

    if (
      data.type === 41 &&
      data.vertex_key_type === 'json' &&
      data.key?.trim() &&
      !isVertexJsonKey(data.key)
    ) {
      addRequiredIssue(
        ctx,
        'key',
        'Vertex AI service account key must be valid JSON'
      )
    }

    if (
      data.type === 41 &&
      data.vertex_key_type === 'api_key' &&
      data.multi_key_mode &&
      data.multi_key_mode !== 'single'
    ) {
      addRequiredIssue(
        ctx,
        'multi_key_mode',
        'Vertex AI API Key mode does not support batch creation'
      )
    }

    const protocol = normalizeHttpProtocol(data.http_protocol)
    const shards = data.http2_connection_shards ?? 1
    if (shards < 1 || shards > MAX_HTTP2_CONNECTION_SHARDS) {
      addRequiredIssue(
        ctx,
        'http2_connection_shards',
        ERROR_MESSAGES.INVALID_HTTP2_CONNECTION_SHARDS
      )
    }
    if (protocol === HTTP_PROTOCOL_HTTP1 && shards > 1) {
      addRequiredIssue(
        ctx,
        'http2_connection_shards',
        ERROR_MESSAGES.INVALID_HTTP1_WITH_SHARDS
      )
    }
}

export const channelFormSchema = channelFormBaseSchema.superRefine(
  validateChannelFormRules
)

// Login-plugin channels without static models can be created disabled so the
// operator can sign in and fetch account-specific models.
export const channelFormOptionalModelsSchema = z
  .object({ ...channelFormShape, models: z.string() })
  .superRefine(validateChannelFormRules)

// Routing-only edits omit provider configuration. Keep the individual field
// constraints without validating a set of routes the operator cannot read.
export const routingFormSchema = z.object(channelFormShape)

export type ChannelFormInput = z.input<typeof channelFormSchema>
export type ChannelFormValues = z.output<typeof channelFormSchema>

export function allowsEmptyLoginPluginModels(
  values: Pick<ChannelFormInput, 'type' | 'task_plugin_key' | 'status'>,
  pluginIsLogin: boolean,
  isEditing: boolean,
  savedStatus?: number,
  savedModels?: string
): boolean {
  if (values.type !== CHANNEL_TYPE_TASK_PLUGIN || !pluginIsLogin) return false
  if (!isEditing) return true
  return (
    values.status !== CHANNEL_STATUS.ENABLED &&
    savedStatus !== CHANNEL_STATUS.ENABLED &&
    !savedModels?.trim()
  )
}

// ============================================================================
// Default Form Values
// ============================================================================

export const CHANNEL_FORM_DEFAULT_VALUES: ChannelFormValues = {
  name: '',
  type: 1,
  base_url: '',
  task_plugin_key: '',
  task_extend_plugin_keys: [],
  request_plugins: [],
  key: '',
  openai_organization: '',
  models: '',
  group: ['default'],
  model_mapping: '',
  priority: 0,
  weight: 0,
  rpm_limit: null,
  concurrency_limit: null,
  user_rate_limits: [],
  model_concurrency_limits: [],
  test_model: '',
  auto_ban: 1,
  status: CHANNEL_STATUS.ENABLED,
  status_code_mapping: '',
  tag: '',
  remark: '',
  schedule: createEmptyChannelSchedule(),
  setting: '',
  param_override: '',
  header_override: '',
  settings: '{}',
  other: '',
  aggregate_id: null,
  inherit_aggregate_base_url: false,
  inherit_aggregate_proxy: false,
  inherit_aggregate_client_policy: false,
  inherit_aggregate_header_override: false,
  client_policy_mode: 'unrestricted',
  client_policy_clients: '',
  protocol_policy_json: inheritedProtocolPolicy,
  protocol_capabilities_enabled: false,
  protocol_selection_mode: 'strict',
  protocol_upstream_protocols: [],
  protocol_allow_conversion: 'inherit',
  protocol_allow_lossy_conversion: false,
  protocol_model_overrides: '[]',
  context_limits: '[]',
  sensitive_words_replace: '',
  sensitive_patterns_replace: '',
  admission_wait_timeout_ms: 30_000,
  admission_heartbeat_interval_ms: 5_000,
  admission_max_waiting_total: 20,
  admission_max_waiting_per_user: 5,
  admission_soup_mode: 'interval',
  admission_soup_after_ms: 30_000,
  admission_soup_interval_ms: 15_000,
  admission_soup_ratio_percent: 20,
  admission_retry_after_seconds: 30,
  quota_cooldown_enabled: false,
  quota_cooldown_mode: 'upstream_reset',
  quota_cooldown_duration_seconds: 86_400,
  quota_cooldown_daily_reset_time: '00:00',
  quota_cooldown_timezone: 'UTC',
  quota_cooldown_fallback_duration_seconds: 86_400,
  quota_cooldown_match_phrases: '',
  multi_key_mode: 'single',
  multi_key_type: 'random',
  batch_add_set_key_prefix_2_name: false,
  key_mode: 'append',
  // Channel extra settings
  force_format: false,
  thinking_to_content: false,
  proxy: '',
  http_protocol: HTTP_PROTOCOL_AUTO,
  http2_connection_shards: 1,
  tls_insecure_skip_verify: false,
  no_charge_empty_failure: false,
  pass_through_body_enabled: false,
  responses_websocket_enabled: false,
  system_prompt: '',
  system_prompt_override: false,
  // Type-specific settings
  is_enterprise_account: false,
  vertex_key_type: 'json',
  vertex_project_id: '',
  vertex_api_version: 'v1',
  aws_key_type: 'ak_sk',
  aws_api_type: 'invoke_model',
  azure_responses_version: '',
  allow_alpha_search: false,
  // Field passthrough controls
  allow_service_tier: false,
  disable_store: false,
  allow_safety_identifier: false,
  allow_include_obfuscation: false,
  allow_inference_geo: false,
  allow_speed: false,
  claude_beta_query: false,
  ollama_openai_chat: false,
  disable_task_polling_sleep: false,
  dify_require_successful_workflow: false,
  upstream_model_update_check_enabled: false,
  upstream_model_update_auto_sync_enabled: false,
  upstream_model_update_ignored_models: '',
  disable_model_on_error: false,
  prompt_audit_exempt: false,
  advanced_custom: '',
  plugin_config: {},
  plugin_routes: {},
  plugin_config_draft: null,
}

// ============================================================================
// Transform Functions
// ============================================================================

/**
 * Transform Channel from API to Form default values
 */
export function transformChannelToFormDefaults(
  channel: Channel
): ChannelFormValues {
  // Parse channel extra settings from setting field
  let extraSettings = {
    task_plugin_key: '',
    task_extend_plugin_keys: [] as string[],
    request_plugins: [] as string[],
    force_format: false,
    thinking_to_content: false,
    proxy: '',
    http_protocol: HTTP_PROTOCOL_AUTO as 'auto' | 'http1',
    http2_connection_shards: 1,
    tls_insecure_skip_verify: false,
    no_charge_empty_failure: false,
    pass_through_body_enabled: false,
    responses_websocket_enabled: false,
    system_prompt: '',
    system_prompt_override: false,
  }

  if (channel.setting) {
    try {
      const parsed = JSON.parse(channel.setting)
      const protocol = normalizeHttpProtocol(parsed.http_protocol)
      const shards = normalizeHttp2ConnectionShards(
        parsed.http2_connection_shards
      )
      extraSettings = {
        task_plugin_key: parsed.task_plugin_key || '',
        task_extend_plugin_keys: readTaskExtendPluginKeys(channel.type, parsed),
        request_plugins: Array.isArray(parsed.request_plugins)
          ? parsed.request_plugins.filter(
              (id: unknown): id is string => typeof id === 'string'
            )
          : [],
        force_format: parsed.force_format || false,
        thinking_to_content: parsed.thinking_to_content || false,
        proxy: parsed.proxy || '',
        http_protocol: protocol,
        http2_connection_shards: protocol === HTTP_PROTOCOL_HTTP1 ? 1 : shards,
        tls_insecure_skip_verify: parsed.tls_insecure_skip_verify === true,
        no_charge_empty_failure: parsed.no_charge_empty_failure === true,
        pass_through_body_enabled: parsed.pass_through_body_enabled || false,
        responses_websocket_enabled:
          parsed.responses_websocket_enabled === true,
        system_prompt: parsed.system_prompt || '',
        system_prompt_override: parsed.system_prompt_override || false,
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel setting:', error)
    }
  }

  // Parse type-specific settings from settings field
  let vertexKeyType: 'json' | 'api_key' = 'json'
  let vertexProjectId = ''
  let vertexApiVersion: 'v1' | 'v1beta1' = 'v1'
  let azureResponsesVersion = ''
  let isEnterpriseAccount = false
  let awsKeyType: 'ak_sk' | 'api_key' = 'ak_sk'
  let awsApiType: 'invoke_model' | 'mantle' = 'invoke_model'
  let allowAlphaSearch = false
  let allowServiceTier = false
  let disableStore = false
  let allowSafetyIdentifier = false
  let allowIncludeObfuscation = false
  let allowInferenceGeo = false
  let allowSpeed = false
  let claudeBetaQuery = false
  let ollamaOpenAIChat = false
  let disableTaskPollingSleep = false
  let difyRequireSuccessfulWorkflow = false
  let upstreamModelUpdateCheckEnabled = false
  let upstreamModelUpdateAutoSyncEnabled = false
  let upstreamModelUpdateIgnoredModels = ''
  let disableModelOnError = false
  let promptAuditExempt = false
  let advancedCustom = ''
  let clientPolicyMode: 'unrestricted' | 'allow' | 'deny' = 'unrestricted'
  let clientPolicyClients = ''
  let protocolCapabilitiesEnabled = false
  let protocolSelectionModeValue: ProtocolSelectionMode = 'strict'
  let protocolUpstreamProtocols: UpstreamProtocol[] = []
  let protocolAllowConversion: 'inherit' | 'allow' | 'deny' = 'inherit'
  let protocolAllowLossyConversion = false
  let protocolModelOverrides = '[]'
  let protocolPolicyJSON: string | undefined
  let contextLimits = '[]'
  let modelConcurrencyLimits: {
    model_name: string
    concurrency_limit: number
  }[] = []
  let sensitiveWordsReplace = ''
  let sensitivePatternsReplace = ''
  let admissionControl: Record<string, unknown> = {}
  let quotaCooldown: Record<string, unknown> = {}
  let pluginConfig: Record<string, unknown> = {}
  let pluginRoutes: Record<string, boolean> = {}

  if (channel.settings) {
    try {
      const parsed = JSON.parse(channel.settings)
      if (parsed.protocol_policy) {
        protocolPolicyJSON = JSON.stringify(parsed.protocol_policy, null, 2)
      }
      vertexKeyType = parsed.vertex_key_type || 'json'
      vertexProjectId = parsed.vertex_project_id || ''
      vertexApiVersion =
        parsed.vertex_api_version === 'v1beta1' ? 'v1beta1' : 'v1'
      azureResponsesVersion = parsed.azure_responses_version || ''
      isEnterpriseAccount = parsed.openrouter_enterprise === true
      awsKeyType = parsed.aws_key_type || 'ak_sk'
      awsApiType = parsed.aws_api_type === 'mantle' ? 'mantle' : 'invoke_model'
      allowAlphaSearch = parsed.allow_alpha_search === true
      allowServiceTier = parsed.allow_service_tier === true
      disableStore = parsed.disable_store === true
      allowSafetyIdentifier = parsed.allow_safety_identifier === true
      allowIncludeObfuscation = parsed.allow_include_obfuscation === true
      allowInferenceGeo = parsed.allow_inference_geo === true
      allowSpeed = parsed.allow_speed === true
      claudeBetaQuery = parsed.claude_beta_query === true
      ollamaOpenAIChat = parsed.ollama_openai_chat === true
      disableTaskPollingSleep = parsed.disable_task_polling_sleep === true
      difyRequireSuccessfulWorkflow =
        parsed.dify_require_successful_workflow === true
      upstreamModelUpdateCheckEnabled =
        parsed.upstream_model_update_check_enabled === true
      upstreamModelUpdateAutoSyncEnabled =
        parsed.upstream_model_update_auto_sync_enabled === true
      upstreamModelUpdateIgnoredModels = Array.isArray(
        parsed.upstream_model_update_ignored_models
      )
        ? parsed.upstream_model_update_ignored_models.join(',')
        : ''
      disableModelOnError = parsed.disable_model_on_error === true
      promptAuditExempt = parsed.prompt_audit_exempt === true
      if (isJsonObjectValue(parsed.sensitive_words_replace)) {
        sensitiveWordsReplace = JSON.stringify(
          parsed.sensitive_words_replace,
          null,
          2
        )
      }
      if (Array.isArray(parsed.sensitive_patterns_replace)) {
        sensitivePatternsReplace = JSON.stringify(
          parsed.sensitive_patterns_replace,
          null,
          2
        )
      }
      if (parsed.advanced_custom) {
        advancedCustom = stringifyAdvancedCustomConfig(parsed.advanced_custom)
      }
      if (
        parsed.client_policy?.mode === 'allow' ||
        parsed.client_policy?.mode === 'deny'
      ) {
        clientPolicyMode = parsed.client_policy.mode
      }
      if (Array.isArray(parsed.client_policy?.clients)) {
        clientPolicyClients = parsed.client_policy.clients.join(', ')
      }
      contextLimits = formatContextLimits(parsed.context_limits)
      modelConcurrencyLimits = Array.isArray(parsed.model_concurrency_limits)
        ? parsed.model_concurrency_limits.filter(
            (
              limit: unknown
            ): limit is { model_name: string; concurrency_limit: number } =>
              typeof limit === 'object' &&
              limit !== null &&
              'model_name' in limit &&
              typeof limit.model_name === 'string' &&
              'concurrency_limit' in limit &&
              typeof limit.concurrency_limit === 'number'
          )
        : []
      if (
        parsed.admission_control &&
        typeof parsed.admission_control === 'object' &&
        !Array.isArray(parsed.admission_control)
      ) {
        admissionControl = parsed.admission_control
      }
      if (
        parsed.quota_cooldown &&
        typeof parsed.quota_cooldown === 'object' &&
        !Array.isArray(parsed.quota_cooldown)
      ) {
        quotaCooldown = parsed.quota_cooldown
      }
      const protocolCapabilities = parsed.protocol_capabilities
      if (
        protocolCapabilities &&
        typeof protocolCapabilities === 'object' &&
        !Array.isArray(protocolCapabilities)
      ) {
        protocolCapabilitiesEnabled = true
        protocolSelectionModeValue = protocolSelectionMode(
          protocolCapabilities.selection_mode
        )
        protocolUpstreamProtocols = Array.isArray(
          protocolCapabilities.upstream_protocols
        )
          ? protocolCapabilities.upstream_protocols.filter(
              (protocol: unknown): protocol is UpstreamProtocol =>
                UPSTREAM_PROTOCOLS.includes(protocol as UpstreamProtocol)
            )
          : []
        protocolAllowConversion = protocolConversionMode(
          protocolCapabilities.allow_conversion
        )
        protocolAllowLossyConversion =
          protocolCapabilities.allow_lossy_conversion === true
        protocolModelOverrides = formatProtocolModelOverrides(
          protocolCapabilities.model_overrides
        )
      }
      if (isJsonObjectValue(parsed.plugin_config)) {
        pluginConfig = parsed.plugin_config
      }
      if (isJsonObjectValue(parsed.plugin_routes)) {
        pluginRoutes = Object.fromEntries(
          Object.entries(parsed.plugin_routes).filter(
            (entry): entry is [string, boolean] => typeof entry[1] === 'boolean'
          )
        )
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse channel settings:', error)
    }
  }

  return {
    name: channel.name || '',
    type: channel.type,
    base_url: channel.base_url || '',
    key: '', // Never populate key from backend for security
    openai_organization: channel.openai_organization || '',
    models: channel.models || '',
    group: parseGroups(channel.group || 'default'),
    model_mapping: channel.model_mapping || '',
    priority: channel.priority || 0,
    weight: channel.weight || 0,
    rpm_limit: channel.rpm_limit ?? null,
    concurrency_limit: channel.concurrency_limit ?? null,
    user_rate_limits: channel.user_rate_limits ?? [],
    model_concurrency_limits: modelConcurrencyLimits,
    test_model: channel.test_model || '',
    auto_ban: channel.auto_ban ?? 1,
    status: channel.status,
    status_code_mapping: channel.status_code_mapping || '',
    tag: channel.tag || '',
    remark: channel.remark || '',
    schedule: normalizeChannelSchedule(channel.schedule),
    setting: channel.setting || '',
    param_override: channel.param_override || '',
    header_override: channel.header_override || '',
    settings: channel.settings || '{}',
    other: channel.other || '',
    aggregate_id: channel.aggregate_id ?? null,
    inherit_aggregate_base_url: channel.inherit_aggregate_base_url === true,
    inherit_aggregate_proxy: channel.inherit_aggregate_proxy === true,
    inherit_aggregate_client_policy:
      channel.inherit_aggregate_client_policy === true,
    inherit_aggregate_header_override:
      channel.inherit_aggregate_header_override === true,
    multi_key_mode: 'single',
    multi_key_type: channel.channel_info.multi_key_mode || 'random',
    batch_add_set_key_prefix_2_name: false,
    key_mode: 'append', // Default to append mode for editing multi-key channels
    // Channel extra settings
    ...extraSettings,
    // Type-specific settings
    is_enterprise_account: isEnterpriseAccount,
    vertex_key_type: vertexKeyType,
    vertex_project_id: vertexProjectId,
    vertex_api_version: vertexApiVersion,
    azure_responses_version: azureResponsesVersion,
    aws_key_type: awsKeyType,
    aws_api_type: awsApiType,
    allow_alpha_search: allowAlphaSearch,
    allow_service_tier: allowServiceTier,
    disable_store: disableStore,
    allow_include_obfuscation: allowIncludeObfuscation,
    allow_inference_geo: allowInferenceGeo,
    allow_speed: allowSpeed,
    claude_beta_query: claudeBetaQuery,
    ollama_openai_chat: ollamaOpenAIChat,
    disable_task_polling_sleep: disableTaskPollingSleep,
    dify_require_successful_workflow: difyRequireSuccessfulWorkflow,
    allow_safety_identifier: allowSafetyIdentifier,
    upstream_model_update_check_enabled: upstreamModelUpdateCheckEnabled,
    upstream_model_update_auto_sync_enabled: upstreamModelUpdateAutoSyncEnabled,
    upstream_model_update_ignored_models: upstreamModelUpdateIgnoredModels,
    disable_model_on_error: disableModelOnError,
    prompt_audit_exempt: promptAuditExempt,
    advanced_custom: advancedCustom,
    client_policy_mode: clientPolicyMode,
    client_policy_clients: clientPolicyClients,
    protocol_policy_json: protocolPolicyJSON,
    protocol_capabilities_enabled: protocolCapabilitiesEnabled,
    protocol_selection_mode: protocolSelectionModeValue,
    protocol_upstream_protocols: protocolUpstreamProtocols,
    protocol_allow_conversion: protocolAllowConversion,
    protocol_allow_lossy_conversion: protocolAllowLossyConversion,
    protocol_model_overrides: protocolModelOverrides,
    context_limits: contextLimits,
    sensitive_words_replace: sensitiveWordsReplace,
    sensitive_patterns_replace: sensitivePatternsReplace,
    admission_wait_timeout_ms:
      typeof admissionControl.wait_timeout_ms === 'number'
        ? admissionControl.wait_timeout_ms
        : 30_000,
    admission_heartbeat_interval_ms:
      typeof admissionControl.heartbeat_interval_ms === 'number'
        ? admissionControl.heartbeat_interval_ms
        : 5_000,
    admission_max_waiting_total:
      typeof admissionControl.max_waiting_total === 'number'
        ? admissionControl.max_waiting_total
        : 20,
    admission_max_waiting_per_user:
      typeof admissionControl.max_waiting_per_user === 'number'
        ? admissionControl.max_waiting_per_user
        : 5,
    admission_soup_mode:
      admissionControl.soup_mode === 'ratio' ||
      admissionControl.soup_mode === 'off'
        ? admissionControl.soup_mode
        : 'interval',
    admission_soup_after_ms:
      typeof admissionControl.soup_after_ms === 'number'
        ? admissionControl.soup_after_ms
        : 30_000,
    admission_soup_interval_ms:
      typeof admissionControl.soup_interval_ms === 'number'
        ? admissionControl.soup_interval_ms
        : 15_000,
    admission_soup_ratio_percent:
      typeof admissionControl.soup_ratio_percent === 'number'
        ? admissionControl.soup_ratio_percent
        : 20,
    admission_retry_after_seconds:
      typeof admissionControl.retry_after_seconds === 'number'
        ? admissionControl.retry_after_seconds
        : 30,
    quota_cooldown_enabled: quotaCooldown.enabled === true,
    quota_cooldown_mode:
      quotaCooldown.mode === 'fixed' || quotaCooldown.mode === 'daily_reset'
        ? quotaCooldown.mode
        : 'upstream_reset',
    quota_cooldown_duration_seconds:
      typeof quotaCooldown.duration_seconds === 'number'
        ? quotaCooldown.duration_seconds
        : 86_400,
    quota_cooldown_daily_reset_time:
      typeof quotaCooldown.daily_reset_time === 'string'
        ? quotaCooldown.daily_reset_time
        : '00:00',
    quota_cooldown_timezone:
      typeof quotaCooldown.timezone === 'string'
        ? quotaCooldown.timezone
        : 'UTC',
    quota_cooldown_fallback_duration_seconds:
      typeof quotaCooldown.fallback_duration_seconds === 'number'
        ? quotaCooldown.fallback_duration_seconds
        : 86_400,
    quota_cooldown_match_phrases: Array.isArray(quotaCooldown.match_phrases)
      ? quotaCooldown.match_phrases
          .filter((phrase): phrase is string => typeof phrase === 'string')
          .join('\n')
      : '',
    plugin_config: pluginConfig,
    plugin_routes: pluginRoutes,
    plugin_config_draft: null,
  }
}

/**
 * Build the setting JSON string from form extra settings
 */
export function buildSettingJSON(formData: ChannelFormValues): string {
  const settingObj: Record<string, unknown> = {
    task_plugin_key:
      formData.type === CHANNEL_TYPE_TASK_PLUGIN
        ? formData.task_plugin_key?.trim() || ''
        : undefined,
    task_extend_plugin_keys:
      formData.type === CHANNEL_TYPE_NEW_API &&
      formData.task_extend_plugin_keys?.length
        ? formData.task_extend_plugin_keys
        : undefined,
    request_plugins: formData.request_plugins?.length
      ? formData.request_plugins
      : undefined,
    force_format: formData.force_format || false,
    thinking_to_content: formData.thinking_to_content || false,
    proxy: formData.proxy?.trim() || '',
    pass_through_body_enabled:
      formData.protocol_policy_json === undefined
        ? formData.pass_through_body_enabled
        : undefined,
    // A plugin channel shows the switch only when its plugin can serve it.
    responses_websocket_enabled:
      (supportsResponsesWebSocket(formData.type) ||
        formData.type === CHANNEL_TYPE_TASK_PLUGIN) &&
      formData.responses_websocket_enabled === true,
    system_prompt: formData.system_prompt || '',
    system_prompt_override: formData.system_prompt_override || false,
  }

  const protocol = normalizeHttpProtocol(formData.http_protocol)
  const shards =
    protocol === HTTP_PROTOCOL_HTTP1
      ? 1
      : normalizeHttp2ConnectionShards(formData.http2_connection_shards)

  // Omit defaults so unchanged channels keep equivalent JSON.
  if (protocol === HTTP_PROTOCOL_HTTP1) {
    settingObj.http_protocol = HTTP_PROTOCOL_HTTP1
  } else if (shards > 1) {
    settingObj.http2_connection_shards = shards
  }
  if (formData.tls_insecure_skip_verify === true) {
    settingObj.tls_insecure_skip_verify = true
  }
  if (formData.no_charge_empty_failure === true) {
    settingObj.no_charge_empty_failure = true
  }

  return JSON.stringify(settingObj)
}

/**
 * Build the settings JSON string (for type-specific config like vertex_key_type)
 */
function buildSettingsJSON(formData: ChannelFormValues): string {
  let settingsObj: Record<string, unknown> = {}

  // Try to parse existing settings first
  if (formData.settings && formData.settings !== '{}') {
    try {
      settingsObj = JSON.parse(formData.settings)
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error('Failed to parse existing settings:', error)
    }
  }

  // Add vertex_key_type for Vertex AI channels (type 41)
  if (formData.type === 41) {
    settingsObj.vertex_key_type = formData.vertex_key_type || 'json'
    const vertexProjectId = formData.vertex_project_id?.trim()
    if (settingsObj.vertex_key_type === 'api_key' && vertexProjectId) {
      settingsObj.vertex_project_id = vertexProjectId
    } else {
      delete settingsObj.vertex_project_id
    }
    settingsObj.vertex_api_version = formData.vertex_api_version || 'v1'
  } else {
    delete settingsObj.vertex_key_type
    delete settingsObj.vertex_project_id
    delete settingsObj.vertex_api_version
  }

  // Add azure_responses_version for Azure channels (type 3)
  if (formData.type === 3 && formData.azure_responses_version) {
    settingsObj.azure_responses_version = formData.azure_responses_version
  } else if ('azure_responses_version' in settingsObj) {
    delete settingsObj.azure_responses_version
  }

  // Add enterprise account setting for OpenRouter (type 20)
  if (formData.type === 20) {
    settingsObj.openrouter_enterprise = formData.is_enterprise_account === true
  } else if ('openrouter_enterprise' in settingsObj) {
    delete settingsObj.openrouter_enterprise
  }

  // AWS interface selection is opt-in; existing channels retain InvokeModel.
  if (formData.type === 33) {
    settingsObj.aws_key_type = formData.aws_key_type || 'ak_sk'
    settingsObj.aws_api_type = formData.aws_api_type || 'invoke_model'
  } else {
    delete settingsObj.aws_key_type
    delete settingsObj.aws_api_type
  }

  if (formData.type === 1) {
    settingsObj.allow_alpha_search = formData.allow_alpha_search === true
  } else if ('allow_alpha_search' in settingsObj) {
    delete settingsObj.allow_alpha_search
  }

  if (formData.type === 37) {
    settingsObj.dify_require_successful_workflow =
      formData.dify_require_successful_workflow === true
  } else if ('dify_require_successful_workflow' in settingsObj) {
    delete settingsObj.dify_require_successful_workflow
  }

  // Field passthrough controls:
  // - OpenAI, Anthropic, Codex, and New API: allow_service_tier
  // - OpenAI request fields: OpenAI, Codex, and New API
  // - Claude request fields: Anthropic and New API
  if (FIELD_PASSTHROUGH_TYPES.has(formData.type)) {
    settingsObj.allow_service_tier = formData.allow_service_tier === true
  } else if ('allow_service_tier' in settingsObj) {
    delete settingsObj.allow_service_tier
  }

  if (OPENAI_FIELD_PASSTHROUGH_TYPES.has(formData.type)) {
    settingsObj.disable_store = formData.disable_store === true
    settingsObj.allow_safety_identifier =
      formData.allow_safety_identifier === true
    settingsObj.allow_include_obfuscation =
      formData.allow_include_obfuscation === true
  } else {
    if ('disable_store' in settingsObj) {
      delete settingsObj.disable_store
    }
    if ('allow_safety_identifier' in settingsObj) {
      delete settingsObj.allow_safety_identifier
    }
    if ('allow_include_obfuscation' in settingsObj) {
      delete settingsObj.allow_include_obfuscation
    }
  }

  if (
    OPENAI_FIELD_PASSTHROUGH_TYPES.has(formData.type) ||
    CLAUDE_FIELD_PASSTHROUGH_TYPES.has(formData.type)
  ) {
    settingsObj.allow_inference_geo = formData.allow_inference_geo === true
  } else if ('allow_inference_geo' in settingsObj) {
    delete settingsObj.allow_inference_geo
  }

  if (CLAUDE_FIELD_PASSTHROUGH_TYPES.has(formData.type)) {
    settingsObj.allow_speed = formData.allow_speed === true
  } else if ('allow_speed' in settingsObj) {
    delete settingsObj.allow_speed
  }

  // Only the Anthropic adaptor supports forcing the Claude beta query.
  if (formData.type === 14) {
    settingsObj.claude_beta_query = formData.claude_beta_query === true
  } else if ('claude_beta_query' in settingsObj) {
    delete settingsObj.claude_beta_query
  }

  // Only the Ollama adaptor can switch chat completions to the OpenAI-compatible endpoint.
  if (formData.type === CHANNEL_TYPE_OLLAMA) {
    settingsObj.ollama_openai_chat = formData.ollama_openai_chat === true
  } else if ('ollama_openai_chat' in settingsObj) {
    delete settingsObj.ollama_openai_chat
  }

  settingsObj.disable_task_polling_sleep =
    formData.disable_task_polling_sleep === true

  // Narrow automatic channel disabling to the failing (group, model).
  if (formData.disable_model_on_error === true) {
    settingsObj.disable_model_on_error = true
  } else if ('disable_model_on_error' in settingsObj) {
    delete settingsObj.disable_model_on_error
  }

  // Serve this channel's traffic without prompt inspection.
  if (formData.prompt_audit_exempt === true) {
    settingsObj.prompt_audit_exempt = true
  } else if ('prompt_audit_exempt' in settingsObj) {
    delete settingsObj.prompt_audit_exempt
  }

  // Upstream model update settings (for model-fetchable channel types; a
  // plugin channel shows them when its plugin can list models)
  if (
    MODEL_FETCHABLE_TYPES.has(formData.type) ||
    formData.type === CHANNEL_TYPE_TASK_PLUGIN
  ) {
    settingsObj.upstream_model_update_check_enabled =
      formData.upstream_model_update_check_enabled === true
    settingsObj.upstream_model_update_auto_sync_enabled =
      settingsObj.upstream_model_update_check_enabled === true &&
      formData.upstream_model_update_auto_sync_enabled === true
    settingsObj.upstream_model_update_ignored_models = [
      ...new Set(
        String(formData.upstream_model_update_ignored_models || '')
          .split(',')
          .map((model) => model.trim())
          .filter(Boolean)
      ),
    ]
    if (
      !Array.isArray(settingsObj.upstream_model_update_last_detected_models) ||
      settingsObj.upstream_model_update_check_enabled !== true
    ) {
      settingsObj.upstream_model_update_last_detected_models = []
    }
    if (typeof settingsObj.upstream_model_update_last_check_time !== 'number') {
      settingsObj.upstream_model_update_last_check_time = 0
    }
  }

  if (formData.type === CHANNEL_TYPE_ADVANCED_CUSTOM) {
    const advancedCustomConfig = parseAdvancedCustomConfig(
      formData.advanced_custom
    )
    if (advancedCustomConfig) {
      settingsObj.advanced_custom = advancedCustomConfig
    }
  } else if ('advanced_custom' in settingsObj) {
    delete settingsObj.advanced_custom
  }

  const modelConcurrencyLimits = (formData.model_concurrency_limits ?? [])
    .map((limit) => ({
      model_name: limit.model_name.trim(),
      concurrency_limit: limit.concurrency_limit,
    }))
    .filter((limit) => limit.model_name !== '')
  if (modelConcurrencyLimits.length > 0) {
    settingsObj.model_concurrency_limits = modelConcurrencyLimits
  } else {
    delete settingsObj.model_concurrency_limits
  }

  if (
    formData.client_policy_mode === 'allow' ||
    formData.client_policy_mode === 'deny'
  ) {
    settingsObj.client_policy = {
      mode: formData.client_policy_mode,
      clients: [
        ...new Set(
          String(formData.client_policy_clients || '')
            .split(',')
            .map((client) => client.trim().toLowerCase())
            .filter(Boolean)
        ),
      ],
    }
  } else if ('client_policy' in settingsObj) {
    delete settingsObj.client_policy
  }

  if (formData.protocol_policy_json !== undefined) {
    const policy = parseProtocolPolicy(formData.protocol_policy_json)
    if (!policy) throw new Error('Invalid protocol policy JSON')
    settingsObj.protocol_policy = policy
    delete settingsObj.protocol_capabilities
    delete settingsObj.tool_loss_policy
  } else if (formData.protocol_capabilities_enabled === true) {
    const protocolCapabilities: ProtocolCapabilities = {
      selection_mode: formData.protocol_selection_mode || 'strict',
      upstream_protocols: [...(formData.protocol_upstream_protocols || [])],
    }
    if (formData.protocol_allow_conversion === 'allow') {
      protocolCapabilities.allow_conversion = true
    } else if (formData.protocol_allow_conversion === 'deny') {
      protocolCapabilities.allow_conversion = false
    }
    if (formData.protocol_allow_lossy_conversion === true) {
      protocolCapabilities.allow_lossy_conversion = true
    }
    const modelOverrides = parseProtocolModelOverrides(
      formData.protocol_model_overrides
    )
    if (modelOverrides.length > 0) {
      protocolCapabilities.model_overrides = modelOverrides
    }
    settingsObj.protocol_capabilities = protocolCapabilities
  } else if ('protocol_capabilities' in settingsObj) {
    delete settingsObj.protocol_capabilities
  }

  const contextLimitRules = parseContextLimits(formData.context_limits)
  if (contextLimitRules.length > 0) {
    settingsObj.context_limits = contextLimitRules
  } else if ('context_limits' in settingsObj) {
    delete settingsObj.context_limits
  }

  const sensitiveWordsReplace = parseOptionalJson(
    formData.sensitive_words_replace
  )
  if (
    isJsonObjectValue(sensitiveWordsReplace) &&
    Object.keys(sensitiveWordsReplace).length > 0
  ) {
    settingsObj.sensitive_words_replace = sensitiveWordsReplace
  } else {
    delete settingsObj.sensitive_words_replace
  }

  const sensitivePatternsReplace = parseOptionalJson(
    formData.sensitive_patterns_replace
  )
  if (
    Array.isArray(sensitivePatternsReplace) &&
    sensitivePatternsReplace.length > 0
  ) {
    settingsObj.sensitive_patterns_replace = sensitivePatternsReplace
  } else {
    delete settingsObj.sensitive_patterns_replace
  }

  settingsObj.admission_control = {
    wait_timeout_ms: formData.admission_wait_timeout_ms,
    heartbeat_interval_ms: formData.admission_heartbeat_interval_ms,
    max_waiting_total: formData.admission_max_waiting_total,
    max_waiting_per_user: formData.admission_max_waiting_per_user,
    soup_mode: formData.admission_soup_mode,
    soup_after_ms: formData.admission_soup_after_ms,
    soup_interval_ms: formData.admission_soup_interval_ms,
    soup_ratio_percent: formData.admission_soup_ratio_percent,
    retry_after_seconds: formData.admission_retry_after_seconds,
  }
  if (formData.quota_cooldown_enabled) {
    const seenQuotaPhrases = new Set<string>()
    const quotaPhrases = formData.quota_cooldown_match_phrases
      .split('\n')
      .map((phrase) => phrase.trim())
      .filter((phrase) => {
        if (!phrase) return false
        const normalized = phrase.toLowerCase()
        if (seenQuotaPhrases.has(normalized)) return false
        seenQuotaPhrases.add(normalized)
        return true
      })
    const quotaCooldown: Record<string, unknown> = {
      enabled: true,
      mode: formData.quota_cooldown_mode,
      match_phrases: quotaPhrases,
    }
    if (formData.quota_cooldown_mode === 'fixed') {
      quotaCooldown.duration_seconds = formData.quota_cooldown_duration_seconds
    } else {
      quotaCooldown.fallback_duration_seconds =
        formData.quota_cooldown_fallback_duration_seconds
    }
    if (formData.quota_cooldown_mode === 'daily_reset') {
      quotaCooldown.daily_reset_time = formData.quota_cooldown_daily_reset_time
      quotaCooldown.timezone = formData.quota_cooldown_timezone.trim()
    }
    settingsObj.quota_cooldown = quotaCooldown
  } else {
    delete settingsObj.quota_cooldown
  }
  // Only set values are kept; the plugin's defaults apply to the rest.
  if (
    formData.type === CHANNEL_TYPE_TASK_PLUGIN &&
    Object.keys(formData.plugin_config ?? {}).length > 0
  ) {
    settingsObj.plugin_config = formData.plugin_config
  } else {
    delete settingsObj.plugin_config
  }
  if (
    formData.type === CHANNEL_TYPE_TASK_PLUGIN &&
    Object.keys(formData.plugin_routes ?? {}).length > 0
  ) {
    settingsObj.plugin_routes = formData.plugin_routes
  } else {
    delete settingsObj.plugin_routes
  }

  return JSON.stringify(settingsObj)
}

function normalizeBaseUrl(value: string | undefined): string {
  return String(value || '')
    .trim()
    .replace(/\/+$/, '')
}

/**
 * Transform form data to API payload for creating channel
 */
export function transformFormDataToCreatePayload(formData: ChannelFormValues): {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
} {
  const mode = formData.multi_key_mode || 'single'

  const channel: Partial<Channel> = {
    name: formData.name,
    type: formData.type,
    base_url: normalizeBaseUrl(formData.base_url) || null,
    key: formData.key,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority || null,
    weight: formData.weight || null,
    rpm_limit: formData.rpm_limit ?? null,
    concurrency_limit: formData.concurrency_limit ?? null,
    user_rate_limits: formData.user_rate_limits ?? [],
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status: formData.status,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    schedule: normalizeChannelSchedule(formData.schedule),
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
    aggregate_id: formData.aggregate_id ?? null,
    inherit_aggregate_base_url: formData.inherit_aggregate_base_url === true,
    inherit_aggregate_proxy: formData.inherit_aggregate_proxy === true,
    inherit_aggregate_client_policy:
      formData.inherit_aggregate_client_policy === true,
    inherit_aggregate_header_override:
      formData.inherit_aggregate_header_override === true,
  }

  // Clean up empty strings to null for optional fields
  Object.keys(channel).forEach((key) => {
    if (channel[key as keyof typeof channel] === '') {
      ;(channel as Record<string, unknown>)[key] = null
    }
  })

  return {
    mode,
    multi_key_mode:
      mode === 'multi_to_single' ? formData.multi_key_type : undefined,
    batch_add_set_key_prefix_2_name:
      mode === 'batch' ? formData.batch_add_set_key_prefix_2_name : undefined,
    channel,
  }
}

/**
 * Transform form data to API payload for updating channel
 */
export function transformFormDataToUpdatePayload(
  formData: ChannelFormValues,
  channelId: number
): Partial<Channel> {
  const payload: Partial<Channel> = {
    id: channelId,
    name: formData.name,
    type: formData.type,
    base_url: normalizeBaseUrl(formData.base_url) || null,
    openai_organization: formData.openai_organization || null,
    models: formData.models,
    group: formatGroups(formData.group),
    model_mapping: formData.model_mapping || null,
    priority: formData.priority ?? 0,
    weight: formData.weight ?? 0,
    rpm_limit: formData.rpm_limit ?? null,
    concurrency_limit: formData.concurrency_limit ?? null,
    user_rate_limits: formData.user_rate_limits ?? [],
    test_model: formData.test_model || null,
    auto_ban: formData.auto_ban ?? 1,
    status_code_mapping: formData.status_code_mapping || null,
    tag: formData.tag || null,
    remark: formData.remark || '',
    schedule: normalizeChannelSchedule(formData.schedule),
    setting: buildSettingJSON(formData),
    param_override: formData.param_override || null,
    header_override: formData.header_override || null,
    settings: buildSettingsJSON(formData),
    other: formData.other || '',
    aggregate_id: formData.aggregate_id ?? null,
    inherit_aggregate_base_url: formData.inherit_aggregate_base_url === true,
    inherit_aggregate_proxy: formData.inherit_aggregate_proxy === true,
    inherit_aggregate_client_policy:
      formData.inherit_aggregate_client_policy === true,
    inherit_aggregate_header_override:
      formData.inherit_aggregate_header_override === true,
  }

  // Only include key if it was changed (not empty)
  if (formData.key && formData.key.trim()) {
    payload.key = formData.key
  }

  // Clean up empty strings to null for optional fields
  Object.keys(payload).forEach((key) => {
    if (payload[key as keyof typeof payload] === '') {
      ;(payload as Record<string, unknown>)[key] = null
    }
  })

  // Send explicit empty strings for nullable fields so GORM updates can clear them.
  payload.base_url = normalizeBaseUrl(formData.base_url) || ''
  payload.openai_organization = formData.openai_organization || ''
  payload.test_model = formData.test_model || ''
  payload.tag = formData.tag || ''
  payload.remark = formData.remark || ''
  payload.model_mapping = formData.model_mapping || ''
  payload.status_code_mapping = formData.status_code_mapping || ''
  payload.param_override = formData.param_override || ''
  payload.header_override = formData.header_override || ''

  return payload
}

// ============================================================================
// Validation Helpers
// ============================================================================

/**
 * Validate JSON string
 */
export function validateJSON(value: string): boolean {
  if (!value || value.trim() === '') return true
  try {
    JSON.parse(value)
    return true
  } catch {
    return false
  }
}

/**
 * Validate model mapping format
 */
export function validateModelMapping(value: string): boolean {
  if (!value || value.trim() === '') return true
  return validateJSON(value)
}

/**
 * Parse models string to array
 */
export function parseModels(models: string): string[] {
  if (!models) return []
  return models
    .split(',')
    .map((m) => m.trim())
    .filter((m) => m.length > 0)
}

/**
 * Parse groups string to array
 */
export function parseGroups(groups: string): string[] {
  if (!groups) return []
  return groups
    .split(',')
    .map((g) => g.trim())
    .filter((g) => g.length > 0)
}

/**
 * Format models array to string
 */
export function formatModels(models: string[]): string {
  return models.join(',')
}

/**
 * Format groups array to string
 */
export function formatGroups(groups: string[]): string {
  return groups.join(',')
}
