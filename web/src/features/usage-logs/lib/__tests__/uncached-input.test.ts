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

import { uncachedInputTokens } from '../format'

describe('usage log uncached input tokens', () => {
  test.each([
    [148896, 147968, 0, 928, 'OpenAI prompt that includes the cache read'],
    [
      16492,
      94592,
      0,
      16492,
      'Anthropic prompt that already excludes the cache',
    ],
    [4000, 2000, 1500, 500, 'prompt that includes both cache reads and writes'],
    [2008, 1906, 0, 102, 'prompt whose cache is a subset'],
  ])(
    'prompt %i with cache read %i and write %i yields %i (%s)',
    (prompt, cacheRead, cacheWrite, expected) => {
      expect(uncachedInputTokens(prompt, cacheRead, cacheWrite)).toBe(expected)
    }
  )

  test('keeps the prompt when the cache components exceed it', () => {
    expect(uncachedInputTokens(1000, 5000, 300)).toBe(1000)
  })

  test('returns zero without a prompt or with invalid counts', () => {
    expect(uncachedInputTokens(0, 100, 0)).toBe(0)
    expect(uncachedInputTokens(Number.NaN, 100, 0)).toBe(0)
    expect(uncachedInputTokens(1000, -5, -5)).toBe(1000)
  })
})
