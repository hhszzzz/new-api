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

import type { Channel } from '../../types'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  transformChannelToFormDefaults,
  transformFormDataToUpdatePayload,
} from '../channel-form'

function settingsFrom(payload: Partial<Channel>): Record<string, unknown> {
  return JSON.parse(String(payload.settings)) as Record<string, unknown>
}

describe('channel form disable_model_on_error settings', () => {
  test('writes the toggle into the settings JSON when enabled', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        disable_model_on_error: true,
        settings: '{"other_flag":true}',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      other_flag: true,
      disable_model_on_error: true,
    })
  })

  test('removes a stored toggle when the form value is off', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        disable_model_on_error: false,
        settings: '{"other_flag":true,"disable_model_on_error":true}',
      },
      5
    )

    const settings = settingsFrom(payload)
    expect(settings.other_flag).toBe(true)
    expect(settings).not.toHaveProperty('disable_model_on_error')
  })

  test('hydrates the toggle from channel settings', () => {
    const enabled = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{"disable_model_on_error":true}',
    } as Channel)
    expect(enabled.disable_model_on_error).toBe(true)

    const disabled = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{}',
    } as Channel)
    expect(disabled.disable_model_on_error).toBe(false)
  })
})

describe('channel form prompt_audit_exempt settings', () => {
  test('writes the exemption into the settings JSON when enabled', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        prompt_audit_exempt: true,
        settings: '{"other_flag":true}',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      other_flag: true,
      prompt_audit_exempt: true,
    })
  })

  test('removes a stored exemption when the form value is off', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        prompt_audit_exempt: false,
        settings: '{"other_flag":true,"prompt_audit_exempt":true}',
      },
      5
    )

    const settings = settingsFrom(payload)
    expect(settings.other_flag).toBe(true)
    expect(settings).not.toHaveProperty('prompt_audit_exempt')
  })

  test('hydrates the exemption from channel settings', () => {
    const enabled = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{"prompt_audit_exempt":true}',
    } as Channel)
    expect(enabled.prompt_audit_exempt).toBe(true)

    const disabled = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{}',
    } as Channel)
    expect(disabled.prompt_audit_exempt).toBe(false)
  })
})

describe('channel form sensitive prompt replacement settings', () => {
  test('writes literal and ordered regex replacements into channel settings', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        sensitive_words_replace: '{"Claude Code":"Claude"}',
        sensitive_patterns_replace:
          '[{"pattern":"(?i)\\\\bsecret\\\\b","replacement":"[redacted]"}]',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      sensitive_words_replace: { 'Claude Code': 'Claude' },
      sensitive_patterns_replace: [
        { pattern: '(?i)\\bsecret\\b', replacement: '[redacted]' },
      ],
    })
  })

  test('removes cleared replacement rules while preserving other settings', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        sensitive_words_replace: '',
        sensitive_patterns_replace: '[]',
        settings:
          '{"other_flag":true,"sensitive_words_replace":{"old":"new"},"sensitive_patterns_replace":[{"pattern":"old","replacement":"new"}]}',
      },
      5
    )

    const settings = settingsFrom(payload)
    expect(settings.other_flag).toBe(true)
    expect(settings).not.toHaveProperty('sensitive_words_replace')
    expect(settings).not.toHaveProperty('sensitive_patterns_replace')
  })

  test('hydrates replacement rules from channel settings', () => {
    const values = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings:
        '{"sensitive_words_replace":{"Claude Code":"Claude"},"sensitive_patterns_replace":[{"pattern":"secret","replacement":"hidden"}]}',
    } as Channel)

    expect(JSON.parse(values.sensitive_words_replace ?? '')).toEqual({
      'Claude Code': 'Claude',
    })
    expect(JSON.parse(values.sensitive_patterns_replace ?? '')).toEqual([
      { pattern: 'secret', replacement: 'hidden' },
    ])
  })

  test('rejects malformed literal and regex replacement settings', async () => {
    const { channelFormSchema } = await import('../channel-form')
    const base = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'channel',
      models: 'model-a',
    }

    expect(
      channelFormSchema.safeParse({
        ...base,
        sensitive_words_replace: '{"word":"replacement"}',
        sensitive_patterns_replace:
          '[{"pattern":"(?i)\\\\bsecret\\\\b","replacement":""}]',
      }).success
    ).toBe(true)
    expect(
      channelFormSchema.safeParse({
        ...base,
        sensitive_words_replace: '["word"]',
      }).success
    ).toBe(false)
    expect(
      channelFormSchema.safeParse({
        ...base,
        sensitive_patterns_replace: '{"pattern":"secret"}',
      }).success
    ).toBe(false)
  })
})

describe('channel form context_limits settings', () => {
  test('writes matching rules into the settings JSON', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        context_limits: '[{"model_pattern":"^kimi-","context_limit":262144}]',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      context_limits: [{ model_pattern: '^kimi-', context_limit: 262144 }],
    })
  })

  test('rejects invalid rules through the form schema', async () => {
    const { channelFormSchema } = await import('../channel-form')
    const base = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'channel',
      models: 'kimi-k3',
    }

    expect(
      channelFormSchema.safeParse({
        ...base,
        context_limits: '[{"model_pattern":"^kimi-","context_limit":262144}]',
      }).success
    ).toBe(true)

    expect(
      channelFormSchema.safeParse({
        ...base,
        context_limits: '[{"model_pattern":"(","context_limit":1}]',
      }).success
    ).toBe(false)

    expect(
      channelFormSchema.safeParse({
        ...base,
        context_limits: '[{"model_pattern":"^a$","context_limit":0}]',
      }).success
    ).toBe(false)
  })

  test('removes stored rules when the form value is an empty array', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        context_limits: '[]',
        settings:
          '{"other_flag":true,"context_limits":[{"model_pattern":"^kimi-","context_limit":262144}]}',
      },
      5
    )

    const settings = settingsFrom(payload)
    expect(settings.other_flag).toBe(true)
    expect(settings).not.toHaveProperty('context_limits')
  })

  test('hydrates rules from channel settings as formatted JSON', () => {
    const values = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings:
        '{"context_limits":[{"model_pattern":"^kimi-","context_limit":262144}]}',
    } as Channel)
    expect(JSON.parse(values.context_limits || '[]')).toEqual([
      { model_pattern: '^kimi-', context_limit: 262144 },
    ])

    const empty = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{}',
    } as Channel)
    expect(empty.context_limits).toBe('[]')
  })
})

describe('channel admission control settings', () => {
  test('writes queue policy settings while preserving unrelated settings', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        admission_wait_timeout_ms: 45_000,
        admission_max_waiting_total: 30,
        admission_max_waiting_per_user: 6,
        admission_soup_mode: 'ratio',
        admission_soup_ratio_percent: 25,
        settings: '{"other_flag":true}',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      other_flag: true,
      admission_control: {
        wait_timeout_ms: 45_000,
        max_waiting_total: 30,
        max_waiting_per_user: 6,
        soup_mode: 'ratio',
        soup_ratio_percent: 25,
      },
    })
  })

  test('hydrates existing queue policy and falls back to defaults', () => {
    const configured = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings:
        '{"admission_control":{"wait_timeout_ms":45000,"max_waiting_total":30,"max_waiting_per_user":6,"soup_mode":"ratio","soup_ratio_percent":25}}',
    } as Channel)
    expect(configured.admission_wait_timeout_ms).toBe(45_000)
    expect(configured.admission_max_waiting_total).toBe(30)
    expect(configured.admission_max_waiting_per_user).toBe(6)
    expect(configured.admission_soup_mode).toBe('ratio')
    expect(configured.admission_soup_ratio_percent).toBe(25)

    const defaults = transformChannelToFormDefaults({
      id: 2,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{}',
    } as Channel)
    expect(defaults.admission_wait_timeout_ms).toBe(30_000)
    expect(defaults.admission_max_waiting_total).toBe(20)
  })
})

describe('channel quota cooldown settings', () => {
  test('writes the upstream reset policy and normalized phrases', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        quota_cooldown_enabled: true,
        quota_cooldown_mode: 'upstream_reset',
        quota_cooldown_fallback_duration_seconds: 900,
        quota_cooldown_match_phrases:
          ' SandBase daily limit reached \n\nSandBase daily limit reached ',
        settings: '{"other_flag":true}',
      },
      5
    )

    expect(settingsFrom(payload)).toMatchObject({
      other_flag: true,
      quota_cooldown: {
        enabled: true,
        mode: 'upstream_reset',
        fallback_duration_seconds: 900,
        match_phrases: ['SandBase daily limit reached'],
      },
    })
  })

  test('writes daily time zone and fixed duration settings', () => {
    const daily = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        quota_cooldown_enabled: true,
        quota_cooldown_mode: 'daily_reset',
        quota_cooldown_daily_reset_time: '08:00',
        quota_cooldown_timezone: 'Asia/Shanghai',
        quota_cooldown_fallback_duration_seconds: 3600,
      },
      5
    )
    expect(settingsFrom(daily).quota_cooldown).toMatchObject({
      mode: 'daily_reset',
      daily_reset_time: '08:00',
      timezone: 'Asia/Shanghai',
      fallback_duration_seconds: 3600,
    })

    const fixed = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        quota_cooldown_enabled: true,
        quota_cooldown_mode: 'fixed',
        quota_cooldown_duration_seconds: 1200,
      },
      5
    )
    expect(settingsFrom(fixed).quota_cooldown).toMatchObject({
      mode: 'fixed',
      duration_seconds: 1200,
    })
    expect(settingsFrom(fixed).quota_cooldown).not.toHaveProperty(
      'fallback_duration_seconds'
    )
  })

  test('removes stored cooldown settings when disabled', () => {
    const payload = transformFormDataToUpdatePayload(
      {
        ...CHANNEL_FORM_DEFAULT_VALUES,
        quota_cooldown_enabled: false,
        settings:
          '{"other_flag":true,"quota_cooldown":{"enabled":true,"mode":"fixed","duration_seconds":600}}',
      },
      5
    )
    const settings = settingsFrom(payload)
    expect(settings.other_flag).toBe(true)
    expect(settings).not.toHaveProperty('quota_cooldown')
  })

  test('hydrates channel cooldown settings and defaults disabled channels', () => {
    const configured = transformChannelToFormDefaults({
      id: 1,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings:
        '{"quota_cooldown":{"enabled":true,"mode":"daily_reset","daily_reset_time":"08:00","timezone":"Asia/Shanghai","fallback_duration_seconds":3600,"match_phrases":["daily cap"]}}',
    } as Channel)
    expect(configured.quota_cooldown_enabled).toBe(true)
    expect(configured.quota_cooldown_mode).toBe('daily_reset')
    expect(configured.quota_cooldown_timezone).toBe('Asia/Shanghai')
    expect(configured.quota_cooldown_match_phrases).toBe('daily cap')

    const defaults = transformChannelToFormDefaults({
      id: 2,
      type: 1,
      name: 'channel',
      channel_info: {},
      settings: '{}',
    } as Channel)
    expect(defaults.quota_cooldown_enabled).toBe(false)
    expect(defaults.quota_cooldown_timezone).toBe('UTC')
  })

  test('rejects invalid daily reset times and short fallback periods', async () => {
    const { channelFormSchema } = await import('../channel-form')
    const base = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'channel',
      models: 'model-a',
      quota_cooldown_enabled: true,
    }
    expect(
      channelFormSchema.safeParse({
        ...base,
        quota_cooldown_mode: 'daily_reset',
        quota_cooldown_daily_reset_time: '24:00',
      }).success
    ).toBe(false)
    expect(
      channelFormSchema.safeParse({
        ...base,
        quota_cooldown_mode: 'upstream_reset',
        quota_cooldown_fallback_duration_seconds: 30,
      }).success
    ).toBe(false)
  })

  test('counts Unicode characters in quota match phrases', async () => {
    const { channelFormSchema } = await import('../channel-form')
    const base = {
      ...CHANNEL_FORM_DEFAULT_VALUES,
      name: 'channel',
      models: 'model-a',
      quota_cooldown_enabled: true,
      quota_cooldown_match_phrases: '配额'.repeat(128),
    }
    expect(channelFormSchema.safeParse(base).success).toBe(true)
    expect(
      channelFormSchema.safeParse({
        ...base,
        quota_cooldown_match_phrases: '配额'.repeat(129),
      }).success
    ).toBe(false)
  })
})
