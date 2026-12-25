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
import { afterEach, describe, expect, test, vi } from 'vitest'

import {
  parseSidebarModulesAdmin,
  parseSidebarModulesUser,
  SIDEBAR_MODULES_DEFAULT,
  SIDEBAR_URL_TO_CONFIG_MAP,
} from '@/lib/sidebar-modules-schema'
import {
  canAccessResourceModule,
  getResourceCapability,
  RESOURCE_MODULES,
} from '@/lib/sidebar-resources-registry'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { parseModelLabSSEChunk, streamModelLabSelfTest } from '../api'
import type { ModelLabProgressEvent } from '../types'

afterEach(() => {
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset('idle')
})

describe('parseModelLabSSEChunk', () => {
  test('parses complete SSE events and returns trailing incomplete fragment', () => {
    const events: ModelLabProgressEvent[] = []
    const chunk1 =
      'event: run_started\r\ndata: {"type":"run_started","run_id":"r1"}\r\n\r\n' +
      'event: probe_started\ndata: {"type":"probe_started","key":"builtin:pelican_svg"}'
    const rem1 = parseModelLabSSEChunk(chunk1, (e) => events.push(e))
    expect(events).toHaveLength(1)
    expect(events[0]).toEqual({ type: 'run_started', run_id: 'r1' })
    expect(rem1).toContain('probe_started')

    const rem2 = parseModelLabSSEChunk(
      `${rem1}\n\ndata: {invalid json}\n\ndata: {"type":"run_done","run_id":"r1"}\n\n`,
      (e) => events.push(e)
    )
    expect(rem2).toBe('')
    expect(events).toHaveLength(3)
    expect(events[1]).toEqual({
      type: 'probe_started',
      key: 'builtin:pelican_svg',
    })
    expect(events[2]).toEqual({ type: 'run_done', run_id: 'r1' })
  })
})

describe('streamModelLabSelfTest', () => {
  test('sends the fresh dashboard access token with the SSE request', async () => {
    useAuthStore.getState().auth.setBundle({
      access_token: 'dashboard-access-token',
      token_type: 'Bearer',
      access_expires_at: Math.floor(Date.now() / 1000) + 600,
      user: { id: 42, username: 'test-user', role: 1 },
      session: {
        sid: 'session-a',
        current: true,
        login_method: 'password',
        ip: '127.0.0.1',
        user_agent: 'test',
        created_at: 100,
        last_active_at: 100,
        expires_at: 1000,
      },
    })
    const fetchMock = vi.fn().mockResolvedValue(
      new Response('data: {"type":"run_done"}\n\n', {
        headers: { 'Content-Type': 'text/event-stream' },
      })
    )
    vi.stubGlobal('fetch', fetchMock)

    await streamModelLabSelfTest({
      suite: 'degradation',
      body: { model: 'test-model' },
      onEvent: () => undefined,
    })

    expect(fetchMock).toHaveBeenCalledOnce()
    const [, request] = fetchMock.mock.calls[0] as [string, RequestInit]
    expect(new Headers(request.headers).get('Authorization')).toBe(
      'Bearer dashboard-access-token'
    )
    expect(new Headers(request.headers).get('Content-Type')).toBe(
      'application/json'
    )
    expect(request.credentials).toBe('include')
  })
})

describe('Unified Sidebar Resources Registry', () => {
  test('registers accountPool and one Model Lab entry in schema & URL map', () => {
    const ids = RESOURCE_MODULES.map((m) => m.id)
    expect(ids).toEqual(['accountPool', 'modelLab'])
    expect(RESOURCE_MODULES[0]?.descriptionKey).toBe(
      'Read-only Codex, Claude, and Antigravity account pool visibility for allowed groups.'
    )

    expect(SIDEBAR_MODULES_DEFAULT.resources.accountPool).toBe(true)
    expect(SIDEBAR_MODULES_DEFAULT.resources.modelLab).toBe(true)

    expect(SIDEBAR_URL_TO_CONFIG_MAP['/account-pool']).toEqual({
      section: 'resources',
      module: 'accountPool',
    })
    expect(SIDEBAR_URL_TO_CONFIG_MAP['/degradation-test']).toEqual({
      section: 'resources',
      module: 'modelLab',
    })
    expect(SIDEBAR_URL_TO_CONFIG_MAP['/fingerprint-test']).toEqual({
      section: 'resources',
      module: 'modelLab',
    })
    expect(SIDEBAR_URL_TO_CONFIG_MAP['/model-lab']).toEqual({
      section: 'resources',
      module: 'modelLab',
    })
  })

  test('migrates legacy console.accountPool to resources.accountPool without clobbering explicit value', () => {
    const migrated = parseSidebarModulesAdmin(
      JSON.stringify({ console: { enabled: true, accountPool: false } })
    )
    expect(migrated.resources.accountPool).toBe(false)
    expect(migrated.console.accountPool).toBeUndefined()

    const preserved = parseSidebarModulesAdmin(
      JSON.stringify({
        console: { enabled: true, accountPool: false },
        resources: { enabled: true, accountPool: true },
      })
    )
    expect(preserved.resources.accountPool).toBe(true)

    const migratedUser = parseSidebarModulesUser(
      JSON.stringify({ console: { enabled: true, accountPool: false } })
    )
    expect(migratedUser?.resources.accountPool).toBe(false)
  })

  test('merges legacy Model Lab sidebar toggles into one resource entry', () => {
    const migrated = parseSidebarModulesAdmin(
      JSON.stringify({
        resources: { enabled: true, degradationTest: false },
      })
    )
    expect(migrated.resources.modelLab).toBe(false)
    expect(migrated.resources.degradationTest).toBeUndefined()

    const enabled = parseSidebarModulesUser(
      JSON.stringify({
        resources: { enabled: true, fingerprintTest: true },
      })
    )
    expect(enabled?.resources.modelLab).toBe(true)
  })

  test('canAccessResourceModule supports new resources permissions and legacy account_pool fallback', () => {
    const newUser = {
      id: 1,
      username: 'u1',
      role: 1,
      permissions: {
        resources: {
          degradation_test: {
            enabled: true,
            capabilities: { board: true, self_test: false },
          },
          fingerprint_test: {
            enabled: false,
            capabilities: {},
          },
        },
      },
    } as unknown as AuthUser

    expect(canAccessResourceModule(newUser, 'degradation_test')).toBe(true)
    expect(canAccessResourceModule(newUser, 'fingerprint_test')).toBe(false)
    expect(getResourceCapability(newUser, 'degradation_test', 'board')).toBe(
      true
    )
    expect(
      getResourceCapability(newUser, 'degradation_test', 'self_test')
    ).toBe(false)

    const legacyModelLabUser = {
      id: 3,
      username: 'legacy-model-lab',
      role: 1,
      permissions: { degradation_test: true, fingerprint_test: false },
    } as unknown as AuthUser
    expect(
      canAccessResourceModule(legacyModelLabUser, 'degradation_test')
    ).toBe(true)
    expect(
      canAccessResourceModule(legacyModelLabUser, 'fingerprint_test')
    ).toBe(false)

    const legacyUser = {
      id: 2,
      username: 'u2',
      role: 1,
      permissions: {
        account_pool: true,
      },
    } as unknown as AuthUser

    expect(canAccessResourceModule(legacyUser, 'account_pool')).toBe(true)
    expect(canAccessResourceModule(legacyUser, 'degradation_test')).toBe(false)
  })
})
