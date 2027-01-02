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

import type { ProtocolPolicy } from '@/features/protocols/types'

// ============================================================================
// Channel Schema & Types
// ============================================================================

export const channelInfoSchema = z.object({
  is_multi_key: z.boolean().default(false),
  multi_key_size: z.number().default(0),
  multi_key_status_list: z.record(z.string(), z.number()).optional(),
  multi_key_disabled_reason: z.record(z.string(), z.string()).optional(),
  multi_key_disabled_time: z.record(z.string(), z.number()).optional(),
  multi_key_polling_index: z.number().default(0),
  multi_key_mode: z.enum(['random', 'polling']).default('random'),
})

export type ChannelInfo = z.infer<typeof channelInfoSchema>

export const channelScheduleWindowSchema = z
  .object({
    start: z.string().optional(),
    end: z.string().optional(),
    all_day: z.boolean().optional(),
  })
  .superRefine((window, ctx) => {
    if (window.all_day) return
    const clockPattern = /^([01]\d|2[0-3]):[0-5]\d$/
    if (!window.start || !clockPattern.test(window.start)) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['start'],
        message: 'Invalid start time',
      })
    }
    if (!window.end || !clockPattern.test(window.end)) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['end'],
        message: 'Invalid end time',
      })
    }
    if (window.start && window.start === window.end) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['end'],
        message: 'Start and end times must be different',
      })
    }
  })

export const channelScheduleSchema = z.object({
  timezone: z.literal('Asia/Shanghai').default('Asia/Shanghai'),
  starts_at: z.number().int().positive().nullish(),
  expires_at: z.number().int().positive().nullish(),
  paused_until: z.number().int().positive().nullish(),
  weekly_enabled: z.boolean().default(false),
  weekly_windows: z
    .record(z.string(), z.array(channelScheduleWindowSchema).max(24))
    .default({}),
})

export type ChannelScheduleWindow = z.infer<typeof channelScheduleWindowSchema>
export type ChannelSchedule = z.infer<typeof channelScheduleSchema>
export type ChannelScheduleInput = z.input<typeof channelScheduleSchema>

export const channelEffectiveStatusSchema = z.enum([
  'enabled',
  'manual_disabled',
  'auto_disabled',
  'scheduled_disabled',
  'quota_cooldown',
  'partial_quota_cooldown',
  'unknown',
])

export type ChannelEffectiveStatus = z.infer<
  typeof channelEffectiveStatusSchema
>

export const channelScheduleStateSchema = z.object({
  available: z.boolean(),
  reason: z.enum([
    'none',
    'before_start',
    'paused',
    'expired',
    'outside_weekly_window',
  ]),
  next_transition_at: z.number().int().positive().nullish(),
  manual_override: z.boolean().optional(),
})

export const channelDisableReasonSchema = z.object({
  source: z.string(),
  scope: z.string(),
  model: z.string().optional(),
  until: z.number().int().positive().optional(),
  reason: z.string().optional(),
})

export type ChannelScheduleState = z.infer<typeof channelScheduleStateSchema>

export const channelUserRateLimitSchema = z.object({
  user_id: z.number().int().positive(),
  username: z.string().nullish(),
  rpm_limit: z.number().int().positive().nullish(),
  concurrency_limit: z.number().int().positive().nullish(),
  priority: z
    .number()
    .int()
    .min(-2_147_483_647, 'priority must be between -2147483647 and 2147483647')
    .max(2_147_483_647, 'priority must be between -2147483647 and 2147483647')
    .optional(),
})

export type ChannelUserRateLimit = z.infer<typeof channelUserRateLimitSchema>
/** One limit of a balance, such as a usage window that resets. */
const channelBalanceWindowSchema = z.object({
  name: z.union([z.string(), z.record(z.string(), z.string())]),
  used: z.number(),
  limit: z.number(),
  unit: z.string().nullish(),
  /** Unix seconds. */
  resetAt: z.number().nullish(),
})

const channelBalanceResultSchema = z.object({
  /** In `currency`; null when the upstream reports only windows. */
  amount: z.number().nullish(),
  currency: z.string().nullish(),
  unlimited: z.boolean().nullish(),
  windows: z.array(channelBalanceWindowSchema).nullish(),
  /** The last failed query, kept beside the last good result. */
  error: z.string().nullish(),
})

export const channelBalanceDetailSchema = channelBalanceResultSchema.extend({
  /** The balance of each key of a multi-key channel, by key index. */
  keys: z.record(z.string(), channelBalanceResultSchema).nullish(),
})

export type ChannelBalanceWindow = z.infer<typeof channelBalanceWindowSchema>
export type ChannelBalanceResult = z.infer<typeof channelBalanceResultSchema>
export type ChannelBalanceDetail = z.infer<typeof channelBalanceDetailSchema>

export const channelSchema = z.object({
  id: z.number(),
  type: z.number(),
  key: z.string(),
  openai_organization: z.string().nullish(),
  test_model: z.string().nullish(),
  status: z.number(), // 1: enabled, 0: manual disabled, 2: auto disabled
  name: z.string(),
  weight: z.number().nullish(),
  created_time: z.number(),
  test_time: z.number(),
  response_time: z.number(), // in milliseconds
  base_url: z.string().nullish(),
  other: z.string().default(''),
  balance: z.number().default(0), // in USD
  balance_updated_time: z.number(),
  balance_detail: channelBalanceDetailSchema.nullish(),
  models: z.string().default(''),
  group: z.string().default('default'),
  used_quota: z.number().default(0),
  model_mapping: z.string().nullish(),
  status_code_mapping: z.string().nullish(),
  priority: z.number().nullish(),
  rpm_limit: z.number().nullish(),
  concurrency_limit: z.number().nullish(),
  user_rate_limits: z.array(channelUserRateLimitSchema).nullish(),
  auto_ban: z.number().nullish(),
  other_info: z.string().default(''),
  tag: z.string().nullish(),
  setting: z.string().nullish(),
  param_override: z.string().nullish(),
  has_param_override: z.boolean().optional(),
  header_override: z.string().nullish(),
  remark: z.string().default(''),
  schedule: channelScheduleSchema.default({
    timezone: 'Asia/Shanghai',
    weekly_enabled: false,
    weekly_windows: {},
  }),
  effective_status: channelEffectiveStatusSchema.optional(),
  schedule_state: channelScheduleStateSchema.optional(),
  disable_reasons: z.array(channelDisableReasonSchema).optional(),
  aggregate_id: z.number().nullish(),
  inherit_aggregate_base_url: z.boolean().default(false),
  inherit_aggregate_proxy: z.boolean().default(false).optional(),
  inherit_aggregate_client_policy: z.boolean().default(false).optional(),
  inherit_aggregate_header_override: z.boolean().default(false).optional(),
  aggregate_name: z.string().optional(),
  aggregate_base_url: z.string().optional(),
  aggregate_remark: z.string().optional(),
  aggregate_balance_mode: z.enum(['sum', 'shared']).optional(),
  aggregate_rpm_limit: z.number().nullish(),
  aggregate_concurrency_limit: z.number().nullish(),
  aggregate_user_rate_limits: z.array(channelUserRateLimitSchema).nullish(),
  aggregate_proxy: z.string().optional(),
  aggregate_client_policy: z.string().optional(),
  aggregate_header_override: z.string().optional(),
  max_input_tokens: z.number().default(0),
  channel_info: channelInfoSchema.default({
    is_multi_key: false,
    multi_key_size: 0,
    multi_key_polling_index: 0,
    multi_key_mode: 'random',
  }),
  settings: z.string().default('{}'), // other_settings JSON
})

export type Channel = z.infer<typeof channelSchema>

export interface ChannelAdmissionMetricPoint {
  timestamp_ms: number
  grants: number
  waited: number
  soup_grants: number
  priority_grants: number
  queue_full: number
  timeouts: number
  wait_p50_ms: number
  wait_p95_ms: number
}

export interface ChannelAdmissionActiveUser {
  user_id: number
  username?: string
  priority: number
  count: number
}

export interface ChannelAdmissionWaitingUser {
  user_id: number
  username?: string
  priority: number
  position: number
  count: number
  oldest_wait_ms: number
}

export interface ChannelAdmissionWaitingRequest {
  id: string
  user_id: number
  username?: string
  priority: number
  position: number
  wait_ms: number
}

export interface ChannelAdmissionRPMUser {
  user_id: number
  username?: string
  count: number
}

export interface ChannelAdmissionStats {
  channel_id: number
  rate_limit_scope?: 'channel' | 'aggregate'
  rate_limit_scope_id?: number
  rpm_limit?: number
  concurrency_limit?: number
  user_rate_limits?: ChannelUserRateLimit[]
  aggregate_rpm_limit?: number
  aggregate_concurrency_limit?: number
  aggregate_user_rate_limits?: ChannelUserRateLimit[]
  child_tracked?: boolean
  child_active?: number
  child_rpm?: number
  child_rpm_users?: ChannelAdmissionRPMUser[]
  window_start_ms: number
  window_end_ms: number
  bucket_seconds: number
  active: number
  active_users: number
  active_user_list: ChannelAdmissionActiveUser[]
  rpm: number
  rpm_users: ChannelAdmissionRPMUser[]
  waiting: number
  oldest_wait_ms: number
  wait_p50_ms: number
  wait_p95_ms: number
  grants: number
  waited_grants: number
  soup_grants: number
  priority_grants: number
  queue_full: number
  timeouts: number
  waiting_users: ChannelAdmissionWaitingUser[]
  waiting_requests: ChannelAdmissionWaitingRequest[]
  minute_series: ChannelAdmissionMetricPoint[]
}

export type ChannelAggregateBalanceMode = 'sum' | 'shared'

export type ChannelAggregate = {
  id: number
  name: string
  base_url: string
  remark: string
  balance_mode: ChannelAggregateBalanceMode
  rpm_limit: number | null
  concurrency_limit: number | null
  user_rate_limits: ChannelUserRateLimit[]
  proxy: string
  client_policy: string
  header_override: string
  created_at: number
  updated_at: number
  child_count: number
  active_count: number
  auto_disabled_count: number
  manual_disabled_count: number
}

export type ChannelAggregateInput = Pick<
  ChannelAggregate,
  | 'name'
  | 'base_url'
  | 'remark'
  | 'balance_mode'
  | 'proxy'
  | 'client_policy'
  | 'header_override'
> &
  Partial<
    Pick<
      ChannelAggregate,
      'rpm_limit' | 'concurrency_limit' | 'user_rate_limits'
    >
  >

export type ChannelAggregateResponse = {
  success: boolean
  message?: string
  data?: ChannelAggregate
}

export type ChannelAggregatesResponse = {
  success: boolean
  message?: string
  data?: ChannelAggregate[]
}

export type ChannelAggregateMergeParams = {
  ids: number[]
  aggregate_id?: number
  new_aggregate?: ChannelAggregateInput
  inherit_aggregate_base_url: boolean
  inherit_aggregate_proxy?: boolean
  inherit_aggregate_client_policy?: boolean
  inherit_aggregate_header_override?: boolean
}

export type ChannelAggregateMergeResponse = {
  success: boolean
  message?: string
  data?: {
    aggregate: ChannelAggregate
    updated: number
  }
}

export type ChannelAggregateDetachParams = {
  ids: number[]
}

export type ChannelAggregateDetachResponse = {
  success: boolean
  message?: string
  data?: {
    updated: number
  }
}

// ============================================================================
// Channel Settings Types
// ============================================================================

export interface ChannelSettings {
  task_plugin_key?: string
  task_extend_plugin_keys?: string[]
  /** Request processing instance ids, in the order they run. */
  request_plugins?: string[]
  force_format?: boolean
  thinking_to_content?: boolean
  proxy?: string
  pass_through_body_enabled?: boolean
  responses_websocket_enabled?: boolean
  system_prompt?: string
  system_prompt_override?: boolean
  http_protocol?: 'auto' | 'http1' | string
  http2_connection_shards?: number
  tls_insecure_skip_verify?: boolean
  no_charge_empty_failure?: boolean
}

export interface ChannelOtherSettings {
  azure_responses_version?: string
  vertex_key_type?: 'json' | 'api_key'
  vertex_project_id?: string
  vertex_api_version?: 'v1' | 'v1beta1'
  openrouter_enterprise?: boolean
  aws_key_type?: 'ak_sk' | 'api_key'
  allow_alpha_search?: boolean
  allow_service_tier?: boolean
  disable_store?: boolean
  allow_safety_identifier?: boolean
  allow_include_obfuscation?: boolean
  allow_inference_geo?: boolean
  allow_speed?: boolean
  claude_beta_query?: boolean
  ollama_openai_chat?: boolean
  disable_task_polling_sleep?: boolean
  dify_require_successful_workflow?: boolean
  upstream_model_update_check_enabled?: boolean
  upstream_model_update_auto_sync_enabled?: boolean
  upstream_model_update_ignored_models?: string[]
  upstream_model_update_last_check_time?: number
  upstream_model_update_last_detected_models?: string[]
  advanced_custom?: AdvancedCustomConfig
  /** The values of the bound plugin's channel settings (type 61). */
  plugin_config?: Record<string, unknown>
  /** Per-channel enablement overrides for the plugin's relay routes. */
  plugin_routes?: Record<string, boolean>
  protocol_capabilities?: ProtocolCapabilities
  protocol_policy?: ProtocolPolicy
  admission_control?: ChannelAdmissionControlSettings
  quota_cooldown?: ChannelQuotaCooldownSettings
  disable_model_on_error?: boolean
  prompt_audit_exempt?: boolean
  sensitive_words_replace?: Record<string, string>
  sensitive_patterns_replace?: SensitivePromptPatternReplacement[]
  context_limits?: ChannelContextLimitRule[]
  model_concurrency_limits?: ChannelModelConcurrencyLimit[]
  client_policy?: {
    mode?: 'unrestricted' | 'allow' | 'deny'
    clients?: string[]
  }
}

export interface ChannelModelConcurrencyLimit {
  model_name: string
  concurrency_limit: number
}

/** Ordered Go RE2 replacement applied to upstream system/developer prompt text. */
export interface SensitivePromptPatternReplacement {
  pattern: string
  replacement: string
}

export interface ChannelAdmissionControlSettings {
  wait_timeout_ms?: number
  heartbeat_interval_ms?: number
  max_waiting_total?: number
  max_waiting_per_user?: number
  soup_mode?: 'interval' | 'ratio' | 'off'
  soup_after_ms?: number
  soup_interval_ms?: number
  soup_ratio_percent?: number
  retry_after_seconds?: number
}

export interface ChannelQuotaCooldownSettings {
  enabled: boolean
  mode: 'fixed' | 'daily_reset' | 'upstream_reset'
  duration_seconds?: number
  daily_reset_time?: string
  timezone?: string
  fallback_duration_seconds?: number
  match_phrases?: string[]
}

export type ChannelDisableReason = z.infer<typeof channelDisableReasonSchema>

/** Per-model context window declaration on a channel. First matching rule wins. */
export interface ChannelContextLimitRule {
  model_pattern: string
  context_limit: number
}

/** One (group, model) disabled on a channel. Stored in the channel other_info. */
export interface DisabledModelEntry {
  group: string
  model: string
  source: 'auto' | 'manual' | string
  reason?: string
  time?: number
}

export type UpstreamProtocol = 'chat' | 'messages' | 'responses' | 'gemini'
export type ProtocolSelectionMode = 'strict' | 'auto'

export interface ProtocolCapabilities {
  upstream_protocols?: UpstreamProtocol[]
  allow_conversion?: boolean
  allow_lossy_conversion?: boolean
  selection_mode?: ProtocolSelectionMode
  model_overrides?: ProtocolCapabilityModelOverride[]
}

export interface ProtocolCapabilityModelOverride {
  model_pattern: string
  upstream_protocols?: UpstreamProtocol[]
  allow_conversion?: boolean
}

export interface AdvancedCustomConfig {
  advanced_routes?: AdvancedCustomRoute[]
}

export interface AdvancedCustomRoute {
  incoming_path?: string
  upstream_path?: string
  converter?: AdvancedCustomConverter
  target_protocol?: string
  models?: string[]
  auth?: AdvancedCustomRouteAuth
  pass_through_body_enabled?: boolean
}

export interface AdvancedCustomRouteAuth {
  type?: AdvancedCustomAuthType
  name?: string
  value?: string
}

// Accepted only when importing legacy configuration; the backend catalog resolves it.
export type AdvancedCustomConverter = string

export type AdvancedCustomAuthType = 'none' | 'header' | 'query'

// ============================================================================
// API Response Types
// ============================================================================

export interface GetChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    page: number
    page_size: number
    type_counts?: Record<string, number>
  }
}

export interface SearchChannelsResponse {
  success: boolean
  message?: string
  data?: {
    items: Channel[]
    total: number
    type_counts?: Record<string, number>
  }
}

export interface GetChannelResponse {
  success: boolean
  message?: string
  data?: Channel
}

export interface ChannelOpsResponse {
  success: boolean
  message?: string
  data?: {
    retry_times: number
    protocol_bridge_enabled?: boolean
    protocol_bridge_default_allow_conversion?: boolean
    request_policy?: {
      automatic_disable: boolean
      source: string
    }
  }
}

export interface ChannelTestResponse {
  success: boolean
  message?: string
  error_code?: string
  time?: number
  data?: {
    response_time?: number
    error?: string
  }
}

export interface ChannelBalanceResponse {
  success: boolean
  message?: string
  balance?: number
  balance_detail?: ChannelBalanceDetail | null
  currency?: string
  raw_response?: string
}

export interface FetchModelsResponse {
  success: boolean
  message?: string
  data?: string[]
}

export interface CopyChannelResponse {
  success: boolean
  message?: string
  data?: {
    id: number
  }
}

// ============================================================================
// Multi-Key Management Types
// ============================================================================

export interface KeyStatus {
  index: number
  status: number // 1: enabled, 2: manual disabled, 3: auto disabled
  disabled_time?: number
  reason?: string
  key_preview?: string
}

export type MultiKeyConfirmAction = {
  type:
    | 'enable'
    | 'disable'
    | 'delete'
    | 'enable-all'
    | 'disable-all'
    | 'delete-disabled'
  keyIndex?: number
}

export interface MultiKeyStatusResponse {
  success: boolean
  message?: string
  data?: {
    keys: KeyStatus[]
    total: number
    page: number
    page_size: number
    total_pages: number
    enabled_count: number
    manual_disabled_count: number
    auto_disabled_count: number
  }
}

// ============================================================================
// API Request Parameters
// ============================================================================

export type ChannelSortBy =
  | 'id'
  | 'name'
  | 'priority'
  | 'balance'
  | 'response_time'
  | 'test_time'

export type ChannelSortOrder = 'asc' | 'desc'

export interface GetChannelsParams {
  p?: number
  page_size?: number
  status?: string // 'enabled', 'disabled', or empty for all
  type?: number
  group?: string
  aggregate_id?: number
  id_sort?: boolean
  tag_mode?: boolean
  aggregate_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
}

export interface SearchChannelsParams {
  keyword?: string
  group?: string
  model?: string
  status?: string
  type?: number
  aggregate_id?: number
  id_sort?: boolean
  tag_mode?: boolean
  aggregate_mode?: boolean
  sort_by?: ChannelSortBy
  sort_order?: ChannelSortOrder
  p?: number
  page_size?: number
}

export interface ChannelTestParams {
  test_model?: string
}

export interface CopyChannelParams {
  suffix?: string
  reset_balance?: boolean
  aggregate_mode?: 'keep' | 'detach' | 'assign'
  aggregate_id?: number | null
  inherit_aggregate_base_url?: boolean
  inherit_aggregate_proxy?: boolean
  inherit_aggregate_client_policy?: boolean
  inherit_aggregate_header_override?: boolean
}

export interface MultiKeyManageParams {
  channel_id: number
  action:
    | 'get_key_status'
    | 'disable_key'
    | 'enable_key'
    | 'enable_all_keys'
    | 'disable_all_keys'
    | 'delete_key'
    | 'delete_disabled_keys'
  key_index?: number
  page?: number
  page_size?: number
  status?: number // 1=enabled, 2=manual_disabled, 3=auto_disabled
}

export interface BatchDeleteParams {
  ids: number[]
}

export interface BatchSetTagParams {
  ids: number[]
  tag: string | null
}

export interface ChannelBatchFilter {
  keyword?: string
  group?: string
  model?: string
  status?: string
  type?: number
  aggregate_id?: number
}

export type ChannelBatchTarget =
  | {
      mode: 'selected'
      ids: number[]
    }
  | {
      mode: 'filtered'
      filter: ChannelBatchFilter
      fingerprint: string
    }

export type ChannelBatchListMode = 'replace' | 'add' | 'remove'
export type ChannelBatchRateLimitMode = 'keep' | 'clear' | 'custom'

export interface ChannelBatchUpdates {
  group?: { mode: ChannelBatchListMode; values: string[] }
  priority?: { value: number }
  weight?: { value: number }
  rpm_limit?: { mode: ChannelBatchRateLimitMode; value?: number }
  concurrency_limit?: { mode: ChannelBatchRateLimitMode; value?: number }
  tag?: { value: string }
  models?: { mode: ChannelBatchListMode; values: string[] }
  model_mapping?: { value: string }
  auto_ban?: { value: number }
  test_model?: { value: string }
  remark?: { value: string }
  starts_at?: { value: number | null }
  expires_at?: { value: number | null }
  paused_until?: { value: number | null }
  weekly_schedule?: {
    enabled: boolean
    windows: Record<string, ChannelScheduleWindow[]>
  }
  client_policy?: {
    mode: 'unrestricted' | 'allow' | 'deny'
    clients: string[]
  }
  upstream_model_update_check_enabled?: { value: boolean }
  upstream_model_update_auto_sync_enabled?: { value: boolean }
  upstream_model_update_ignored_models?: { value: string[] }
  disable_model_on_error?: { value: boolean }
  inherit_aggregate_base_url?: { value: boolean }
  inherit_aggregate_proxy?: { value: boolean }
  inherit_aggregate_client_policy?: { value: boolean }
  inherit_aggregate_header_override?: { value: boolean }
}

export interface ChannelBatchPreviewResponse {
  success: boolean
  message?: string
  data?: {
    count: number
    fingerprint: string
  }
}

export interface ChannelBatchUpdateResponse {
  success: boolean
  message?: string
  data?: {
    updated: number
  }
}

export interface TagOperationParams {
  tag: string
  new_tag?: string
  priority?: number
  weight?: number
  rpm_limit?: number | null
  concurrency_limit?: number | null
  model_mapping?: string
  models?: string
  groups?: string
}

// ============================================================================
// Form Data Types
// ============================================================================

export interface ChannelFormData {
  name: string
  type: number
  base_url: string
  key: string
  openai_organization?: string
  models: string
  group: string
  model_mapping?: string
  priority?: number
  weight?: number
  test_model?: string
  auto_ban?: number
  status: number
  status_code_mapping?: string
  tag?: string
  remark?: string
  setting?: string
  param_override?: string
  header_override?: string
  settings?: string
  other?: string
  aggregate_id?: number | null
  inherit_aggregate_base_url?: boolean
  inherit_aggregate_proxy?: boolean
  inherit_aggregate_client_policy?: boolean
  inherit_aggregate_header_override?: boolean
  // Multi-key specific
  multi_key_mode?: 'single' | 'batch' | 'multi_to_single'
  multi_key_type?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
}

// ============================================================================
// Add Channel Request (special structure)
// ============================================================================

export interface AddChannelRequest {
  mode: 'single' | 'batch' | 'multi_to_single'
  multi_key_mode?: 'random' | 'polling'
  batch_add_set_key_prefix_2_name?: boolean
  channel: Partial<Channel>
}
