/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
export type DistributionRiskMode = 'disabled' | 'shadow' | 'enforce'
export type DistributionRiskPreset =
  | 'relaxed'
  | 'standard'
  | 'strict'
  | 'custom'
export type DistributionRiskAction = 'observe' | 'alert' | 'rate_limit' | 'hold'
export type DistributionRiskFalsePositiveAction =
  | 'release_only'
  | 'exempt_temp'
  | 'exempt_permanent'

export type DistributionRiskStatus = 'pending' | 'confirmed' | 'false_positive'
export type DistributionRiskEventQuery = {
  status: DistributionRiskStatus | 'all'
  level: 'medium' | 'high' | 'all'
  username?: string
  start_timestamp?: number
  end_timestamp?: number
}

export interface DistributionRiskToken {
  id: number
  name: string
}

export interface DistributionRiskConfig {
  enabled: boolean
  mode: DistributionRiskMode
  preset: DistributionRiskPreset
  short_window_minutes: number
  ip_prefix_threshold: number
  concurrent_ip_prefix_threshold: number
  client_family_threshold: number
  model_diversity_threshold: number
  rpm_threshold: number
  concurrency_threshold: number
  active_hours_threshold: number
  baseline_min_days: number
  baseline_min_requests: number
  baseline_multiplier: number
  alert_score: number
  rate_limit_score: number
  hold_score: number
  rate_limit_rpm: number
  rate_limit_concurrency: number
  rate_limit_ttl_minutes: number
  cascade_user_tokens: boolean
}

export type DistributionRiskConfigUpdate = Partial<DistributionRiskConfig>

export interface DistributionRiskRuleHit {
  rule: string
  category: string
  label: string
  value: number
  threshold: number
  score: number
  detail?: string
}

export interface DistributionRiskEvidence {
  ips?: string[] | null
  ip_prefixes?: string[] | null
  user_agents?: string[] | null
  client_families?: string[] | null
  models?: string[] | null
  active_hours?: (string | number)[] | null
  session_hashes?: string[] | null
  truncated?: boolean
  sample_limit?: number
  token_ids_truncated?: boolean
}

export interface DistributionRiskEvent {
  id: number
  user_id: number
  username: string
  tokens: DistributionRiskToken[]
  score: number
  level: 'medium' | 'high'
  category_scores: Record<string, number> | null
  status: DistributionRiskStatus
  created_at: number
  reviewed_at: number
  reviewer_id: number
  review_reason: string
  action_taken?: DistributionRiskAction
  window_seconds?: number
  summary?: string
  rule_hits?: DistributionRiskRuleHit[] | null
  evidence?: DistributionRiskEvidence
}

export interface DistributionRiskReviewRequest {
  decision: 'confirmed' | 'false_positive'
  reason: string
  false_positive_action?: DistributionRiskFalsePositiveAction
  exempt_days?: number
}

export interface DistributionRiskExemption {
  id: number
  scope_kind: 'user' | 'group' | 'token'
  scope_id: number
  scope_key: string
  reason: string
  expires_at: number
  created_by: number
  created_at: number
}

export type DistributionRiskExemptionCreate = {
  scope_kind: DistributionRiskExemption['scope_kind']
  scope_id?: number
  scope_key?: string
  reason: string
  expires_at?: number
}

export interface DistributionRiskEventList {
  items: DistributionRiskEvent[]
  total: number
  pending_count: number
  page: number
  page_size: number
}

export interface ApiResponse<T> {
  success: boolean
  message?: string
  data?: T
}
