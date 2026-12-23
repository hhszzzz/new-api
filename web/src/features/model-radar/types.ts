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
export type ModelRadarSource = {
  name: string
  url: string
  attribution: string
}

export type ModelRadarFiveTaskNailongRubric = {
  scores: Record<string, number>
}

export type ModelRadarFiveTaskCell = {
  model: string
  effort: string
  score: number | null
  graded_tasks: number
  required_tasks: number
  task_scores: Record<string, number>
  cost_usd: number | null
  duration_minutes: number | null
  nailong_rubric: ModelRadarFiveTaskNailongRubric
}

export type ModelRadarFiveTask = {
  round_id: string
  score_max: number
  verified_at: number
  test_started_at: number
  test_completed_at: number
  graded: number
  expected: number
  task_weights: Record<string, number>
  model_names: Record<string, string>
  model_order: string[]
  results_url: string
  cells: ModelRadarFiveTaskCell[]
}

export type ModelRadarData = {
  settings?: ModelRadarSettings
  schema_version: number
  fetched_at: number
  source_updated_at: number
  stale: boolean
  source: ModelRadarSource
  model_count: number
  configuration_count: number
  five_task: ModelRadarFiveTask | null
}

export type ModelRadarModelOverride = {
  display_name?: string
  vendor?: string
  hidden?: boolean
  /** Administrator opt-in for radar auto-effort on this model. */
  auto_effort?: boolean
  /** Extra gateway model names that resolve to this radar model. */
  aliases?: string[]
}

export type ModelRadarSettings = {
  /** Administrator kill switch for radar auto-effort. */
  auto_effort_enabled: boolean
  models: Record<string, ModelRadarModelOverride>
}

export type ModelRadarResponse = {
  success: boolean
  message: string
  code?: string
  data: ModelRadarData
}
