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

import type { ProtocolCatalog } from '@/features/protocols/types'

import {
  CHANNEL_TYPE_ADVANCED_CUSTOM,
  ADVANCED_CUSTOM_INCOMING_PATH_OPTIONS,
  getAdvancedCustomTarget,
  getAdvancedCustomTargetDefaults,
  getAdvancedCustomTargetOptions,
  getAdvancedCustomIncomingPathLabel,
  validateAdvancedCustomConfig,
} from '../advanced-custom'
import {
  CHANNEL_FORM_DEFAULT_VALUES,
  channelFormSchema,
  routingFormSchema,
} from '../channel-form'

test('routing edits validate visible fields without requiring private routes', () => {
  const redacted = {
    ...CHANNEL_FORM_DEFAULT_VALUES,
    name: 'Gateway',
    type: CHANNEL_TYPE_ADVANCED_CUSTOM,
    models: 'model-a',
    group: ['default'],
    priority: 8,
  }
  expect(channelFormSchema.safeParse(redacted).success).toBe(false)
  expect(routingFormSchema.parse(redacted).priority).toBe(8)
  expect(routingFormSchema.safeParse({ ...redacted, models: '' }).success).toBe(
    false
  )
})

describe('advanced custom incoming path options', () => {
  test('the web search and web fetch paths use native protocol forwarding', () => {
    const values = ADVANCED_CUSTOM_INCOMING_PATH_OPTIONS.map(
      (option) => option.value
    )

    expect(values).toContain('/v1/tools/search')
    expect(values).toContain('/v1/tools/fetch')
    for (const path of ['/v1/tools/search', '/v1/tools/fetch']) {
      const route = {
        incoming_path: path,
        upstream_path: path,
        target_protocol: 'native',
      }
      expect(getAdvancedCustomTarget(route)).toBe('native')
      expect(getAdvancedCustomTargetOptions(path)).toEqual([
        { value: 'native', label: 'Native forwarding' },
      ])
      expect(
        validateAdvancedCustomConfig({ advanced_routes: [route] })
      ).toBeNull()
    }
  })

  test('the web search and web fetch paths are labelled after DeepSeek', () => {
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/search')).toBe(
      'DeepSeek Search'
    )
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/fetch')).toBe(
      'DeepSeek Fetch'
    )
  })

  test('native forwarding keeps each tool path and bearer authentication', () => {
    for (const path of ['/v1/tools/search', '/v1/tools/fetch']) {
      expect(getAdvancedCustomTargetDefaults('native', path)).toEqual({
        upstream_path: path,
        auth: {
          type: 'header',
          name: 'Authorization',
          value: 'Bearer {api_key}',
        },
      })
    }
  })

  test('the tool route labels remain provider-specific', () => {
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/search')).toBe(
      'DeepSeek Search'
    )
    expect(getAdvancedCustomIncomingPathLabel('/v1/tools/fetch')).toBe(
      'DeepSeek Fetch'
    )
  })
})

describe('advanced custom targets from protocol catalog', () => {
  const catalog: ProtocolCatalog = {
    version: 1,
    protocols: [
      { id: 'openai', format: 'openai', name: 'OpenAI' },
      { id: 'anthropic', format: 'anthropic', name: 'Anthropic' },
    ],
    operations: [
      {
        id: 'generate',
        protocol: 'openai',
        path: '/v1/responses',
        transports: ['http'],
        convertible: true,
      },
      {
        id: 'generate',
        protocol: 'anthropic',
        path: '/v1/messages',
        transports: ['http'],
        convertible: true,
      },
    ],
    conversions: [
      {
        id: 'openai_responses_to_anthropic_messages',
        from: 'openai',
        to: 'anthropic',
        request_steps: [],
        response_steps: [],
      },
    ],
  }

  test('offers compatible target protocols for the incoming operation', () => {
    expect(getAdvancedCustomTargetOptions('/v1/responses', catalog)).toEqual([
      { value: 'native', label: 'Native forwarding' },
      { value: 'openai', label: 'OpenAI' },
      { value: 'anthropic', label: 'Anthropic' },
    ])
  })

  test('defaults the upstream path and authentication for the selected protocol', () => {
    const route = {
      incoming_path: '/v1/responses',
      upstream_path: '/v1/messages',
      target_protocol: 'anthropic',
    }
    expect(getAdvancedCustomTarget(route, catalog)).toBe('anthropic')
    expect(
      getAdvancedCustomTargetDefaults('anthropic', '/v1/responses', catalog)
    ).toEqual({
      upstream_path: '/v1/messages',
      auth: { type: 'header', name: 'x-api-key', value: '{api_key}' },
    })
  })
})
