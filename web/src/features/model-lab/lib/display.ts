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
type Translate = (key: string) => string

const RUN_STATUS_LABELS: Readonly<Record<string, string>> = {
  pending: 'Pending',
  queued: 'Queued',
  running: 'Running',
  succeeded: 'Succeeded',
  partial: 'Partial',
  failed: 'Failed',
  canceled: 'Canceled',
  complete: 'Completed',
  completed: 'Completed',
  error: 'Error',
}

const SAMPLE_STATE_LABELS: Readonly<Record<string, string>> = {
  queued: 'Queued',
  waiting: 'Waiting',
  complete: 'Completed',
  truncated: 'Truncated',
  failed: 'Failed',
  canceled: 'Canceled',
}

const CATEGORY_LABELS: Readonly<Record<string, string>> = {
  svg: 'SVG',
  reasoning: 'Reasoning',
  logic: 'Logic',
  coding: 'Coding',
  custom: 'Custom',
}

const EVALUATOR_LABELS: Readonly<Record<string, string>> = {
  rule_match: 'Rule Match',
  svg_structure: 'SVG Structure',
  llm_judge: 'LLM Judge',
}

export function modelLabRunStatusLabel(
  status: string,
  translate: Translate
): string {
  return translate(RUN_STATUS_LABELS[status] ?? status)
}

export function modelLabSampleStateLabel(
  state: string,
  translate: Translate
): string {
  return translate(SAMPLE_STATE_LABELS[state] ?? state)
}

export function modelLabCategoryLabel(
  category: string,
  translate: Translate
): string {
  return translate(CATEGORY_LABELS[category] ?? category)
}

export function modelLabEvaluatorLabel(
  evaluator: string,
  translate: Translate
): string {
  return translate(EVALUATOR_LABELS[evaluator] ?? evaluator)
}
