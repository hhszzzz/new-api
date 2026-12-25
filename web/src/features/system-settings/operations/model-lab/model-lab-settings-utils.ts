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
import type {
  InspectionTarget,
  ModelLabVisibility,
} from '@/features/model-lab/types'

export const ADMIN_SETTINGS_KEY = ['model-lab', 'admin-settings'] as const
export const ADMIN_CASES_KEY = ['model-lab', 'admin-cases'] as const

export const VISIBILITY_OPTIONS: ModelLabVisibility[] = [
  'all_authenticated',
  'allowed_groups',
  'admin_only',
  'disabled',
]

export const VISIBILITY_LABELS: Record<ModelLabVisibility, string> = {
  all_authenticated: 'All authenticated users',
  allowed_groups: 'Selected groups only',
  admin_only: 'Admin only',
  disabled: 'Disabled',
}

export const ENDPOINT_TYPE_OPTIONS = [
  { value: 'openai', label: 'OpenAI Chat Completions' },
  { value: 'openai-response', label: 'OpenAI Responses' },
  { value: 'anthropic', label: 'Claude Messages' },
  { value: 'gemini', label: 'Gemini GenerateContent' },
] as const

export function splitCSV(value: string): string[] {
  return value
    .split(/[\n,]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

export function readNumberInputValue(value: string): number {
  return value === '' ? Number.NaN : Number(value)
}

export function numberInputValue(value: number): number | '' {
  return Number.isFinite(value) ? value : ''
}

export function boundedSettingValue(
  value: number,
  minimum: number,
  maximum: number,
  fallback: number
): number {
  if (!Number.isFinite(value)) return fallback
  return Math.max(minimum, Math.min(maximum, value))
}

export function createEmptyTarget(publicID: string): InspectionTarget {
  return {
    public_id: publicID,
    display_name: '',
    model: '',
    reasoning_effort: '',
    endpoint_type: 'openai',
    mode: 'group',
    group: 'default',
    channel_id: 0,
    suites: ['degradation', 'fingerprint'],
    visible_groups: [],
    enabled: true,
  }
}
