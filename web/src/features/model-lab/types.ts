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
export type ModelLabSuite = 'degradation' | 'fingerprint'
export type ModelLabTab = ModelLabSuite

export type ModelLabVisibility =
  | 'all_authenticated'
  | 'allowed_groups'
  | 'admin_only'
  | 'disabled'

export type ModelLabCase = {
  id: number
  case_key: string
  source: 'builtin' | 'custom' | 'plugin' | string
  category: string
  title: string
  description: string
  system_prompt: string
  prompt: string
  renderer: 'svg_sandbox' | 'markdown' | 'code' | string
  evaluator_type: 'svg_structure' | 'rule_match' | 'llm_judge' | string
  evaluator_config: string
  max_tokens: number
  temperature?: number | null
  weight: number
  enabled: boolean
  include_in_board: boolean
  allow_self_test: boolean
  sort_order: number
  created_at: number
  updated_at: number
}

export type ModelLabSelfTestCase = Pick<
  ModelLabCase,
  | 'case_key'
  | 'category'
  | 'title'
  | 'description'
  | 'weight'
  | 'enabled'
  | 'include_in_board'
  | 'allow_self_test'
  | 'sort_order'
> & {
  prompt?: string
  renderer?: string
  expected_answer?: string
}

export type ModelLabTimelineRun = {
  run_id: string
  status: string
  started_at: number
  finished_at: number
}

export type ModelLabTimelinePoint = {
  run_id: string
  target_public_id: string
  display_name: string
  model_name: string
  group_name?: string
  probe_key: string
  status: 'passed' | 'failed' | 'inconclusive' | 'error' | 'unscored' | string
  score?: number | null
  verdict?: string
  detected_model?: string
  confidence?: number | null
  latency_ms: number
  created_at: number
}

export type ModelLabScheduleInfo = {
  enabled: boolean
  interval_minutes: number
  next_run_at: number
}

export type ModelLabRunSummary = {
  total_probes: number
  passed: number
  failed: number
  inconclusive: number
  error: number
  unscored: number
  average_score?: number | null
  total_quota: number
  total_latency_ms: number
}

export type ModelLabRun = {
  run_id: string
  mode: 'board' | 'self_test' | string
  suite: string
  trigger_type: string
  status: 'running' | 'succeeded' | 'partial' | 'failed' | 'canceled' | string
  bank_built_at?: string
  total_targets: number
  completed_targets: number
  summary?: ModelLabRunSummary | null
  error_message?: string
  started_at: number
  finished_at: number
}

export type FingerprintSampleRecord = {
  index: number
  challenge_id: string
  expected_count: number
  parsed_count: number
  state: 'queued' | 'waiting' | 'complete' | 'truncated' | 'failed' | 'canceled'
  latency_ms: number
  first_byte_ms: number
  prompt_tokens: number
  completion_tokens: number
  quota_used: number
  upstream_model?: string
  error_code?: string
  error_message?: string
}

export type FingerprintCandidate = {
  model: string
  display_name: string
  family: string
  family_name: string
  score: number
  probability?: number | null
}

export type TokenizerCandidate = {
  family: string
  distance: number
  score: number
}

export type TokenizerProbeResult = {
  enabled: boolean
  completed_probes: number
  total_probes: number
  top_family?: string
  candidates?: TokenizerCandidate[]
  observed_deltas?: number[]
  prompt_tokens?: number[]
  prompt_tokens_used?: number
  completion_tokens_used?: number
  quota_used?: number
  latency_ms?: number
  note?: string
}

export type FingerprintDetails = {
  bank_built_at?: string
  claimed_model: string
  decision: string
  prediction?: string
  prediction_name?: string
  family?: string
  family_name?: string
  probability?: number | null
  ranking_score?: number | null
  used_outputs: number
  candidates?: FingerprintCandidate[]
  samples?: FingerprintSampleRecord[]
  tokenizer_probe?: TokenizerProbeResult | null
  disclaimer?: string
}

export type BoardResultDTO = {
  id: number
  run_id: string
  mode: string
  suite: string
  target_public_id: string
  display_name: string
  model_name: string
  reasoning_effort?: string
  endpoint_type?: string
  group_name?: string
  channel_id?: number
  probe_key: string
  probe_label?: string
  status: 'passed' | 'failed' | 'inconclusive' | 'error' | 'unscored' | string
  score?: number | null
  verdict?: string
  detected_model?: string
  confidence?: number | null
  summary: string
  artifact_type?: string
  artifact_content?: string
  details?: Record<string, unknown> | FingerprintDetails | null
  latency_ms: number
  first_byte_ms: number
  prompt_tokens: number
  completion_tokens: number
  quota_used?: number
  error_code?: string
  error_message?: string
  created_at: number
}

export type ModelLabCapabilities = {
  board: boolean
  self_test: boolean
  manage: boolean
}

export type ModelLabLimits = {
  cooldown_seconds: number
  max_concurrent_per_user: number
  daily_limit_per_user: number
  lmfp_samples: number
  lmfp_strict: boolean
  tokenizer_probe_default: boolean
  max_self_test_cases: number
}

export type ModelLabActiveTask = {
  task_id: string
  type: string
  status: string
  processed: number
  total: number
}

export type ModelLabBoardData = {
  suite: ModelLabSuite
  run: ModelLabRun | null
  results: BoardResultDTO[]
  timeline_runs?: ModelLabTimelineRun[]
  timeline_points?: ModelLabTimelinePoint[]
  schedule?: ModelLabScheduleInfo
  cases?: ModelLabSelfTestCase[]
  capabilities: ModelLabCapabilities
  limits: ModelLabLimits
  bank_built_at?: string
  active_task?: ModelLabActiveTask | null
}

export type SelfTestHistoryItem = {
  run: ModelLabRun
  results: BoardResultDTO[]
}

export type ModelLabProgressEvent = {
  type:
    | 'run_started'
    | 'probe_started'
    | 'sample_update'
    | 'probe_done'
    | 'run_done'
    | 'error'
  run_id?: string
  suite?: string
  key?: string
  message?: string
  data?: unknown
}

export type InspectionTarget = {
  public_id: string
  display_name: string
  model: string
  reasoning_effort: string
  endpoint_type: string
  mode: 'group' | 'channel'
  group: string
  channel_id: number
  suites: string[]
  visible_groups: string[]
  enabled: boolean
}

export type ModelLabSetting = {
  degradation_enabled: boolean
  fingerprint_enabled: boolean
  board_visibility: ModelLabVisibility
  board_allowed_groups: string[]
  self_test_visibility: ModelLabVisibility
  self_test_allowed_groups: string[]
  self_test_cooldown_seconds: number
  self_test_max_concurrent_per_user: number
  self_test_daily_limit_per_user: number
  schedule_enabled: boolean
  schedule_interval_minutes: number
  inspection_targets: InspectionTarget[]
  retention_days: number
  judge_model: string
  judge_group: string
  lmfp_samples: number
  lmfp_strict: boolean
  lmfp_bank_urls: string[]
  tokenizer_probe_enabled: boolean
}

export type LmfpBankStatus = {
  loaded: boolean
  built_at: string
  cache_path: string
  cache_exists: boolean
  cache_modified_at: number
  cache_size_bytes: number
  sources: string[]
  last_loaded_at: number
  last_error?: string
}

export type ModelLabAdminSettingsData = {
  settings: ModelLabSetting
  bank_status: LmfpBankStatus
  active_task?: {
    task_id: string
    type: string
    status: string
    processed: number
    total: number
  } | null
}

export type AdminCasePayload = {
  case_key: string
  category: string
  title: string
  description: string
  system_prompt: string
  prompt: string
  renderer: string
  evaluator_type: string
  evaluator_config: string
  max_tokens: number
  temperature?: number | null
  weight: number
  enabled: boolean
  include_in_board: boolean
  allow_self_test: boolean
  sort_order: number
}

export type EvalOutcomePreview = {
  status: string
  score?: number | null
  verdict?: string
  summary: string
  artifact_type?: string
  artifact_content?: string
  details?: Record<string, unknown>
}
