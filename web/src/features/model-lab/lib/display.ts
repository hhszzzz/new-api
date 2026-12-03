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

const RESULT_STATUS_LABELS: Readonly<Record<string, string>> = {
  passed: 'Test Passed',
  failed: 'Failed',
  inconclusive: 'Inconclusive',
  error: 'Error',
  canceled: 'Canceled',
}

const CATEGORY_LABELS: Readonly<Record<string, string>> = {
  svg: 'SVG',
  math: 'Math',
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

const RENDERER_LABELS: Readonly<Record<string, string>> = {
  markdown: 'Markdown',
  svg_sandbox: 'SVG Sandbox',
  code: 'Code Block',
}

const PROBE_KEY_LABELS: Readonly<Record<string, string>> = {
  'lmfp:number_distribution': 'Number Distribution Probe',
  'builtin:pelican_svg': 'Pelican Riding a Bicycle (SVG)',
  'builtin:candy_reasoning': 'Candy Distribution Trap',
  'builtin:logic_letter_count': 'Letter Counting Precision',
  'builtin:logic_constraint': 'Constraint Deduction Twist',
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

export function modelLabResultStatusLabel(
  status: string,
  translate: Translate
): string {
  return translate(RESULT_STATUS_LABELS[status] ?? 'Unscored')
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

export function modelLabRendererLabel(
  renderer: string,
  translate: Translate
): string {
  return translate(RENDERER_LABELS[renderer] ?? renderer)
}

export function modelLabProbeLabel(
  probeKey: string,
  probeLabel: string | undefined,
  translate: Translate
): string {
  if (probeLabel) {
    return translate(probeLabel)
  }
  return translate(PROBE_KEY_LABELS[probeKey] ?? probeKey)
}

export function modelLabCaseTitle(
  title: string,
  translate: Translate
): string {
  return translate(title)
}

export function modelLabCaseDescription(
  description: string | undefined,
  translate: Translate
): string {
  if (!description) return ''
  return translate(description)
}
