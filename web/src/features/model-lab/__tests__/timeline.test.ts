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
  buildDegradationTargetRows,
  buildFingerprintTargetRows,
  buildTimelineAxisLabels,
  extractRuleAnswerComparison,
  formatCompactLatency,
  TIMELINE_WINDOW_COUNT,
} from '../lib/timeline'
import type {
  ModelLabBoardData,
  ModelLabLimits,
  ModelLabSelfTestCase,
} from '../types'

const LIMITS: ModelLabLimits = {
  cooldown_seconds: 10,
  max_concurrent_per_user: 1,
  daily_limit_per_user: 30,
  lmfp_samples: 3,
  lmfp_strict: false,
  tokenizer_probe_default: false,
  max_self_test_cases: 5,
}

describe('Model Lab timeline helpers', () => {
  test('builds 48-slot degradation rows separating logic and SVG tracks with group and health stats', () => {
    const caseMap = new Map<string, ModelLabSelfTestCase>([
      [
        'builtin:candy_reasoning',
        {
          case_key: 'builtin:candy_reasoning',
          category: 'math',
          title: 'Candy Distribution Trap',
          description: 'Math trap',
          renderer: 'markdown',
          expected_answer: '11',
          weight: 1,
          enabled: true,
          include_in_board: true,
          allow_self_test: true,
          sort_order: 20,
        },
      ],
      [
        'builtin:pelican_svg',
        {
          case_key: 'builtin:pelican_svg',
          category: 'svg',
          title: 'Pelican Riding a Bicycle (SVG)',
          description: 'SVG test',
          renderer: 'svg_sandbox',
          weight: 1.5,
          enabled: true,
          include_in_board: true,
          allow_self_test: true,
          sort_order: 10,
        },
      ],
    ])

    const board: ModelLabBoardData = {
      suite: 'degradation',
      run: {
        run_id: 'r2',
        mode: 'board',
        suite: 'degradation',
        trigger_type: 'scheduled',
        status: 'succeeded',
        total_targets: 1,
        completed_targets: 1,
        started_at: 1796256000,
        finished_at: 1796256020,
      },
      results: [
        {
          id: 1,
          run_id: 'r2',
          mode: 'board',
          suite: 'degradation',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'claude-official',
          probe_key: 'builtin:candy_reasoning',
          status: 'passed',
          score: 100,
          summary: 'Matched 11',
          latency_ms: 1400,
          first_byte_ms: 200,
          prompt_tokens: 100,
          completion_tokens: 40,
          created_at: 1796256010,
          details: { expected: '11', extracted: '11' },
        },
        {
          id: 2,
          run_id: 'r2',
          mode: 'board',
          suite: 'degradation',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 94,
          summary: 'Valid SVG',
          artifact_type: 'svg',
          artifact_content: '<svg viewBox="0 0 100 100"></svg>',
          latency_ms: 2600,
          first_byte_ms: 300,
          prompt_tokens: 90,
          completion_tokens: 400,
          created_at: 1796256018,
        },
      ],
      timeline_runs: [
        {
          run_id: 'r1',
          status: 'succeeded',
          started_at: 1796254200,
          finished_at: 1796254220,
        },
        {
          run_id: 'r2',
          status: 'succeeded',
          started_at: 1796256000,
          finished_at: 1796256020,
        },
      ],
      timeline_points: [
        {
          run_id: 'r1',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'claude-official',
          probe_key: 'builtin:candy_reasoning',
          status: 'failed',
          score: 0,
          latency_ms: 1600,
          created_at: 1796254210,
        },
        {
          run_id: 'r1',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 92,
          latency_ms: 2400,
          created_at: 1796254218,
        },
        {
          run_id: 'r2',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          group_name: 'claude-official',
          probe_key: 'builtin:candy_reasoning',
          status: 'passed',
          score: 100,
          latency_ms: 1400,
          created_at: 1796256010,
        },
        {
          run_id: 'r2',
          target_public_id: 't1',
          display_name: 'Claude Opus 4.6',
          model_name: 'claude-opus-4-6',
          probe_key: 'builtin:pelican_svg',
          status: 'passed',
          score: 94,
          latency_ms: 2600,
          created_at: 1796256018,
        },
      ],
      capabilities: { board: true, self_test: false, manage: false },
      limits: LIMITS,
    }

    const rows = buildDegradationTargetRows(board, caseMap)
    expect(rows).toHaveLength(1)
    const row = rows[0]
    expect(TIMELINE_WINDOW_COUNT).toBe(48)
    expect(row.groupName).toBe('claude-official')
    expect(row.groupLabel).toBe('claude-official')
    expect(row.logicTrack?.slots).toHaveLength(TIMELINE_WINDOW_COUNT)
    expect(row.svgTrack?.slots).toHaveLength(TIMELINE_WINDOW_COUNT)
    expect(row.logicTrack?.singleCaseKey).toBe('builtin:candy_reasoning')
    expect(row.logicTrack?.passedWindows).toBe(1)
    expect(row.logicTrack?.totalWindows).toBe(2)
    expect(row.svgTrack?.passedWindows).toBe(2)
    expect(row.svgTrack?.totalWindows).toBe(2)
    expect(row.anomalyCount).toBe(1)
    expect(row.successRate).toBe(75)
    expect(row.healthStatus).toBe('fluctuating')
    expect(row.avgLatencyMs).toBe(2000)
    expect(row.latestSvgResult?.artifact_type).toBe('svg')

    const comparison = extractRuleAnswerComparison(
      board.results[0],
      caseMap.get('builtin:candy_reasoning')
    )
    expect(comparison).toEqual({ expected: '11', extracted: '11' })
  })

  test('builds 48-slot fingerprint consistency rows and counts mismatches', () => {
    const board: ModelLabBoardData = {
      suite: 'fingerprint',
      run: {
        run_id: 'fp2',
        mode: 'board',
        suite: 'fingerprint',
        trigger_type: 'scheduled',
        status: 'succeeded',
        total_targets: 1,
        completed_targets: 1,
        started_at: 1796256000,
        finished_at: 1796256020,
      },
      results: [
        {
          id: 9,
          run_id: 'fp2',
          mode: 'board',
          suite: 'fingerprint',
          target_public_id: 't2',
          display_name: 'GPT-5.2',
          model_name: 'gpt-5.2',
          probe_key: 'lmfp:number_distribution',
          status: 'failed',
          verdict: 'tier_downgrade',
          detected_model: 'gpt-5-mini',
          confidence: 0.86,
          summary: 'Downgraded',
          latency_ms: 1900,
          first_byte_ms: 200,
          prompt_tokens: 90,
          completion_tokens: 40,
          created_at: 1796256015,
        },
      ],
      timeline_runs: [
        {
          run_id: 'fp1',
          status: 'succeeded',
          started_at: 1796254200,
          finished_at: 1796254220,
        },
        {
          run_id: 'fp2',
          status: 'succeeded',
          started_at: 1796256000,
          finished_at: 1796256020,
        },
      ],
      timeline_points: [
        {
          run_id: 'fp1',
          target_public_id: 't2',
          display_name: 'GPT-5.2',
          model_name: 'gpt-5.2',
          probe_key: 'lmfp:number_distribution',
          status: 'passed',
          verdict: 'match',
          confidence: 0.94,
          latency_ms: 1500,
          created_at: 1796254215,
        },
        {
          run_id: 'fp2',
          target_public_id: 't2',
          display_name: 'GPT-5.2',
          model_name: 'gpt-5.2',
          probe_key: 'lmfp:number_distribution',
          status: 'failed',
          verdict: 'tier_downgrade',
          confidence: 0.86,
          latency_ms: 1900,
          created_at: 1796256015,
        },
      ],
      capabilities: { board: true, self_test: false, manage: false },
      limits: LIMITS,
    }

    const rows = buildFingerprintTargetRows(board)
    expect(rows).toHaveLength(1)
    expect(rows[0].slots).toHaveLength(TIMELINE_WINDOW_COUNT)
    expect(rows[0].consistentWindows).toBe(1)
    expect(rows[0].totalWindows).toBe(2)
    expect(rows[0].anomalyWindows).toBe(1)
    expect(rows[0].avgLatencyMs).toBe(1700)
  })

  test('formats compact latency and axis labels across multi-hour spans', () => {
    expect(formatCompactLatency(13900, 'en-US')).toBe('13.9s')
    expect(formatCompactLatency(420, 'en-US')).toBe('420ms')
    expect(formatCompactLatency(0, 'en-US')).toBe('—')

    const axis = buildTimelineAxisLabels(
      [
        { runId: 'r1', startedAt: 1796212800 },
        { runId: 'r2', startedAt: 1796256000 }, // 12h span
      ],
      'en-US',
      'Now'
    )
    expect(axis.endLabel).toBe('Now')
    expect(axis.midLabels).toEqual(['-6h', '-3h'])
  })
})
