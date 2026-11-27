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
  settleFingerprintSamples,
  settleLiveCaseProgress,
} from '../lib/live-progress'

describe('settleLiveCaseProgress', () => {
  test('marks only unfinished rows with the stream outcome', () => {
    const progress = {
      queued: { caseKey: 'queued', status: 'pending' as const },
      active: { caseKey: 'active', status: 'running' as const },
      done: { caseKey: 'done', status: 'done' as const },
      failed: { caseKey: 'failed', status: 'error' as const },
    }

    expect(settleLiveCaseProgress(progress, 'canceled')).toEqual({
      queued: { caseKey: 'queued', status: 'canceled' },
      active: { caseKey: 'active', status: 'canceled' },
      done: progress.done,
      failed: progress.failed,
    })
    expect(settleLiveCaseProgress(progress, 'error')).toMatchObject({
      queued: { status: 'error' },
      active: { status: 'error' },
    })
  })
})

describe('settleFingerprintSamples', () => {
  test('marks only unfinished samples with the stream outcome', () => {
    const samples = {
      1: {
        index: 1,
        challenge_id: '',
        expected_count: 0,
        parsed_count: 0,
        state: 'queued' as const,
        latency_ms: 0,
        first_byte_ms: 0,
        prompt_tokens: 0,
        completion_tokens: 0,
        quota_used: 0,
      },
      2: {
        index: 2,
        challenge_id: 'challenge-2',
        expected_count: 20,
        parsed_count: 18,
        state: 'complete' as const,
        latency_ms: 100,
        first_byte_ms: 20,
        prompt_tokens: 1,
        completion_tokens: 1,
        quota_used: 1,
      },
    }

    expect(settleFingerprintSamples(samples, 'canceled')).toMatchObject({
      1: { state: 'canceled' },
      2: { state: 'complete' },
    })
    expect(settleFingerprintSamples(samples, 'failed')).toMatchObject({
      1: { state: 'failed' },
      2: { state: 'complete' },
    })
  })
})
