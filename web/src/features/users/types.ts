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

import type { AdminPermissionMatrix } from '@/lib/admin-permissions'

// ============================================================================
// User Schema & Types
// ============================================================================

/** User status: 1 = enabled, 2 = disabled, 3+ = other states */
export const userStatusSchema = z.number()
export type UserStatus = z.infer<typeof userStatusSchema>

/** User role: 1 = common user, 10 = admin, 100 = root */
export const userRoleSchema = z.number()
export type UserRole = z.infer<typeof userRoleSchema>

export const userSchema = z.object({
  id: z.number(),
  username: z.string(),
  display_name: z.string(),
  password: z.string().optional(),
  github_id: z.string().optional(),
  oidc_id: z.string().optional(),
  wechat_id: z.string().optional(),
  telegram_id: z.string().optional(),
  email: z.string().optional(),
  quota: z.number(),
  used_quota: z.number(),
  request_count: z.number(),
  group: z.string(),
  groups: z.array(z.string()).optional(),
  topup_group: z.string().optional(),
  model_limits_enabled: z.boolean().optional(),
  model_limits: z.array(z.string()).optional(),
  model_blocklist_enabled: z.boolean().optional(),
  model_blocklist: z.array(z.string()).optional(),
  checkin_enabled: z.boolean().nullable().optional(),
  checkin_min_quota: z.number().nullable().optional(),
  checkin_max_quota: z.number().nullable().optional(),
  quota_cap: z.number().nullable().optional(),
  aff_code: z.string().optional(),
  aff_count: z.number().optional(),
  aff_quota: z.number().optional(),
  aff_history_quota: z.number().optional(),
  inviter_id: z.number().optional(),
  linux_do_id: z.string().optional(),
  status: userStatusSchema,
  role: userRoleSchema,
  created_at: z.number().optional(),
  updated_at: z.number().optional(),
  last_login_at: z.number().optional(),
  DeletedAt: z.any().nullable().optional(),
  remark: z.string().optional(),
  admin_permissions: z
    .record(z.string(), z.record(z.string(), z.boolean()))
    .optional(),
})
export type User = z.infer<typeof userSchema>

export const userListSchema = z.array(userSchema)

// ============================================================================
// API Request/Response Types
// ============================================================================

/** Generic API response */
export interface ApiResponse<T = unknown> {
  success: boolean
  message?: string
  data?: T
}

export type UserSortBy =
  | 'id'
  | 'username'
  | 'quota'
  | 'group'
  | 'created_at'
  | 'last_login_at'

export type UserSortOrder = 'asc' | 'desc'

export interface GetUsersParams {
  p?: number
  page_size?: number
  sort_by?: UserSortBy
  sort_order?: UserSortOrder
}

export interface GetUsersResponse {
  success: boolean
  message?: string
  data?: {
    items: User[]
    total: number
    page: number
    page_size: number
  }
}

export interface SearchUsersParams {
  keyword?: string
  group?: string
  role?: string
  status?: string
  p?: number
  page_size?: number
  sort_by?: UserSortBy
  sort_order?: UserSortOrder
}

export interface UserFormData {
  username: string
  display_name: string
  password?: string
  role?: number // Only used when creating user
  quota?: number // Only used when updating user
  group?: string // Only used when updating user
  groups?: string[]
  primary_group?: string
  model_limits_enabled?: boolean
  model_limits?: string[]
  model_blocklist_enabled?: boolean
  model_blocklist?: string[]
  checkin_enabled?: boolean | null
  checkin_min_quota?: number | null
  checkin_max_quota?: number | null
  quota_cap?: number | null
  rpm_limit?: number | null
  concurrency_limit?: number | null
  stream_tps_limit?: number | null
  first_token_delay_ms?: number | null
  remark?: string // Only used when updating user
  admin_permissions?: AdminPermissionMatrix
}

export interface UserPolicy {
  groups: string[]
  primary_group: string
  topup_group: string
  model_limits_enabled: boolean
  model_limits: string[]
  model_blocklist_enabled: boolean
  model_blocklist: string[]
  checkin_enabled?: boolean | null
  checkin_min_quota?: number | null
  checkin_max_quota?: number | null
  quota_cap?: number | null
  rpm_limit?: number | null
  concurrency_limit?: number | null
  stream_tps_limit?: number | null
  first_token_delay_ms?: number | null
}

export type UserBatchListMode = 'append' | 'remove' | 'replace'

export interface UserBatchListOp {
  mode: UserBatchListMode
  models: string[]
  enabled?: boolean | null
}

export interface UserBatchCheckinOp {
  mode: 'keep' | 'global' | 'allow' | 'deny'
  quota_mode: 'keep' | 'global' | 'custom'
  min_quota?: number
  max_quota?: number
}

export interface UserBatchQuotaCapOp {
  mode: 'unlimited' | 'custom'
  value?: number
}

export type UserBatchRateLimitMode = 'keep' | 'clear' | 'custom'

export interface UserBatchRateLimitOp {
  mode: UserBatchRateLimitMode
  value?: number
}

export interface UserBatchRateLimitsOp {
  rpm_limit?: UserBatchRateLimitOp
  concurrency_limit?: UserBatchRateLimitOp
  stream_tps_limit?: UserBatchRateLimitOp
  first_token_delay_ms?: UserBatchRateLimitOp
}

export interface UserBatchPolicyPayload {
  user_ids: number[]
  model_limits?: UserBatchListOp
  model_blocklist?: UserBatchListOp
  checkin?: UserBatchCheckinOp
  quota_cap?: UserBatchQuotaCapOp
  rate_limits?: UserBatchRateLimitsOp
}

export interface UserBatchSkip {
  id: number
  username?: string
  reason: string
}

export interface UserBatchPolicyResult {
  updated: number
  skipped: UserBatchSkip[]
}

export interface UserBatchModelRoutesResult {
  created: number
  skipped: UserBatchSkip[]
}

export interface UserModelRoute {
  id: number
  user_id: number
  source_model: string
  target_model: string
  pool_name: string
  inject_prompt?: string
  all_groups: boolean
  execution_group: string
  execution_groups?: string[]
  enabled: boolean
  created_at?: number
  updated_at?: number
  groups: string[]
  channel_ids: number[]
  aggregate_ids?: number[]
}

export interface UserModelRouteCandidateChannel {
  id: number
  name: string
  type: number
  priority: number | null
  weight: number
  execution_groups?: string[]
  aggregate_id?: number
  aggregate_name?: string
  protocol_compatibility?: Partial<
    Record<'chat' | 'messages' | 'responses' | 'gemini', ProtocolCompatibility>
  >
}

export type ProtocolCompatibility = 'native' | 'convertible' | 'incompatible'

export interface UserModelRouteCandidates {
  source_models: string[]
  target_models: string[]
  applicable_groups: string[]
  execution_groups: string[]
  execution_group_channel_counts: Record<string, number>
  recommended_execution_group: string
  channels: UserModelRouteCandidateChannel[]
}

export type ManageUserAction =
  | 'promote'
  | 'demote'
  | 'enable'
  | 'disable'
  | 'delete'
  | 'add_quota'

export type QuotaAdjustMode = 'add' | 'subtract' | 'override'

export interface ManageUserQuotaPayload {
  id: number
  action: 'add_quota'
  mode: QuotaAdjustMode
  value: number
}

// ============================================================================
// Dialog Types
// ============================================================================

export type UsersDialogType = 'create' | 'update' | 'delete'
