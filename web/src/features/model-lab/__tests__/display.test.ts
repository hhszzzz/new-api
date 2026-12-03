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
import { describe, expect, test } from 'vitest'

import {
  modelLabCaseDescription,
  modelLabCaseTitle,
  modelLabCategoryLabel,
  modelLabEvaluatorLabel,
  modelLabProbeLabel,
  modelLabRendererLabel,
  modelLabResultStatusLabel,
  modelLabRunStatusLabel,
  modelLabSampleStateLabel,
} from '../lib/display'

const translate = (key: string) => `translated:${key}`

describe('Model Lab display labels', () => {
  test('translates known run statuses and preserves unknown statuses', () => {
    expect(modelLabRunStatusLabel('partial', translate)).toBe(
      'translated:Partial'
    )
    expect(modelLabRunStatusLabel('new_status', translate)).toBe(
      'translated:new_status'
    )
  })

  test('translates fingerprint sample states', () => {
    expect(modelLabSampleStateLabel('waiting', translate)).toBe(
      'translated:Waiting'
    )
    expect(modelLabSampleStateLabel('truncated', translate)).toBe(
      'translated:Truncated'
    )
  })

  test('translates result statuses and falls back to unscored', () => {
    expect(modelLabResultStatusLabel('passed', translate)).toBe(
      'translated:Test Passed'
    )
    expect(modelLabResultStatusLabel('failed', translate)).toBe(
      'translated:Failed'
    )
    expect(modelLabResultStatusLabel('unknown', translate)).toBe(
      'translated:Unscored'
    )
  })

  test('translates standard case categories, evaluators, and renderers', () => {
    expect(modelLabCategoryLabel('math', translate)).toBe('translated:Math')
    expect(modelLabCategoryLabel('coding', translate)).toBe('translated:Coding')
    expect(modelLabEvaluatorLabel('svg_structure', translate)).toBe(
      'translated:SVG Structure'
    )
    expect(modelLabRendererLabel('svg_sandbox', translate)).toBe(
      'translated:SVG Sandbox'
    )
    expect(modelLabRendererLabel('code', translate)).toBe(
      'translated:Code Block'
    )
  })

  test('translates builtin probe labels, case titles, and optional descriptions', () => {
    expect(
      modelLabProbeLabel('builtin:pelican_svg', undefined, translate)
    ).toBe('translated:Pelican Riding a Bicycle (SVG)')
    expect(
      modelLabProbeLabel('lmfp:number_distribution', undefined, translate)
    ).toBe('translated:Number Distribution Probe')
    expect(
      modelLabProbeLabel('custom:key', 'Custom Probe Label', translate)
    ).toBe('translated:Custom Probe Label')
    expect(modelLabCaseTitle('Candy Distribution Trap', translate)).toBe(
      'translated:Candy Distribution Trap'
    )
    expect(modelLabCaseDescription(undefined, translate)).toBe('')
    expect(modelLabCaseDescription('Desc text', translate)).toBe(
      'translated:Desc text'
    )
  })
})
