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
  modelLabCategoryLabel,
  modelLabEvaluatorLabel,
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

  test('translates standard case categories and evaluator types', () => {
    expect(modelLabCategoryLabel('coding', translate)).toBe('translated:Coding')
    expect(modelLabEvaluatorLabel('svg_structure', translate)).toBe(
      'translated:SVG Structure'
    )
  })
})
