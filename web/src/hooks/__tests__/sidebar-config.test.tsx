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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { checkIsActive } from '@/components/layout/lib/url-utils'
import { invalidateModelPricing } from '@/features/model-pricing/api'
import {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/features/system-settings/maintenance/config'
import {
  MODEL_PRICING_ISSUES_QUERY_KEY,
  type ModelPricingIssue,
} from '@/features/system-settings/models/pricing-issues'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
} from '@/lib/admin-permissions'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { parseSidebarModulesUser } from '@/lib/sidebar-modules-schema'
import { Route as AuditLogsRoute } from '@/routes/_authenticated/usage-logs/audit'
import { useAuthStore, type AuthUser } from '@/stores/auth-store'

import { useSidebarConfig } from '../use-sidebar-config'
import { useSidebarData } from '../use-sidebar-data'
import { useSidebarView } from '../use-sidebar-view'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function sidebarFor(
  admin?: object,
  user?: object,
  canConfigure = true,
  authOverrides: Partial<AuthUser> = {}
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    SidebarModulesAdmin: admin ? JSON.stringify(admin) : '',
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    ...authOverrides,
    permissions: {
      sidebar_settings: canConfigure,
      ...authOverrides.permissions,
    },
    sidebar_modules: user
      ? JSON.stringify(user)
      : (authOverrides.sidebar_modules ?? ''),
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const result = renderHook(
    () => useSidebarConfig(useSidebarData().navGroups),
    { wrapper: Wrapper }
  )
  return result
}

describe('security sidebar visibility', () => {
  it('old configurations show Security & Access immediately after Profile and keep API Keys', () => {
    const { result } = sidebarFor(
      { personal: { enabled: true, personal: true, topup: true } },
      { personal: { enabled: true, personal: true } }
    )
    expect(
      result.current
        .find((group) => group.id === 'personal')
        ?.items.map((item) => item.title)
    ).toEqual(['Wallet', 'Profile', 'Security & Access'])
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'API Keys')
    ).toBe(true)
  })
  it.each([
    [{ personal: { enabled: true, security: false } }, undefined],
    [{ personal: { enabled: false } }, { personal: { security: true } }],
    [undefined, { personal: { enabled: true, security: false } }],
    [undefined, { personal: { enabled: false } }],
  ])(
    'admin or user disablement hides Security & Access (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Security & Access')
      ).toBe(false)
    }
  )
  it('users without sidebar configuration permission retain the admin view', () => {
    const { result } = sidebarFor(
      undefined,
      { personal: { security: false } },
      false
    )
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Security & Access')
    ).toBe(true)
  })
})

describe('audit log sidebar entry', () => {
  it('admin settings default Audit Logs to visible and preserve its independent toggle when saved', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":true}}'
    )
    expect(config.console.audit).toBe(true)
    config.console.audit = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    expect(titles).not.toContain('Audit Logs')
    expect(titles).toContain('Logs')
  })

  it('legacy configurations show a separate Audit Logs link immediately after Logs', () => {
    const { result } = sidebarFor(
      { console: { enabled: true, log: true } },
      { console: { enabled: true, log: true } }
    )
    const items =
      result.current.find((group) => group.id === 'general')?.items ?? []
    const usageIndex = items.findIndex((item) => item.title === 'Logs')
    expect(items[usageIndex + 1]).toMatchObject({
      title: 'Audit Logs',
      url: '/usage-logs/audit',
    })
    const selected = items.filter((item) =>
      checkIsActive('/usage-logs/audit', item)
    )
    expect(selected.map((item) => item.title)).toEqual(['Audit Logs'])
  })

  it.each([
    [{ console: { enabled: true, audit: false } }, undefined],
    [{ console: { enabled: false } }, { console: { audit: true } }],
    [undefined, { console: { enabled: true, audit: false } }],
    [undefined, { console: { enabled: false } }],
  ])(
    'admin and personal visibility rules can hide Audit Logs (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Audit Logs')
      ).toBe(false)
    }
  )

  it('hiding Logs does not hide the independently configured Audit Logs entry', () => {
    const { result } = sidebarFor({ console: { enabled: true, log: false } })
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    expect(titles).not.toContain('Logs')
    expect(titles).toContain('Audit Logs')
  })

  it('marks the audit console as administrator-only', () => {
    const { result } = sidebarFor()
    const audit = result.current
      .flatMap((group) => group.items)
      .find((item) => item.title === 'Audit Logs')
    expect(audit).toMatchObject({
      requiredRole: ROLE.ADMIN,
      requiredPermission: {
        resource: ADMIN_PERMISSION_RESOURCES.AUDIT,
        action: ADMIN_PERMISSION_ACTIONS.READ,
      },
    })
  })
})

describe('prompt audit sidebar entry', () => {
  it('places the entry between risk logs and audit logs', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.SUPER_ADMIN,
    })
    const general = result.current.find((group) => group.id === 'general')
    const titles = general?.items.map((item) => item.title) ?? []
    const logsIndex = titles.indexOf('Logs')

    expect(logsIndex).toBeGreaterThanOrEqual(0)
    expect(titles.slice(logsIndex, logsIndex + 4)).toEqual([
      'Logs',
      'Risk logs',
      'Prompt audit',
      'Audit Logs',
    ])
  })

  it.each([
    [ADMIN_PERMISSION_ACTIONS.READ, '/prompt-audit'],
    [ADMIN_PERMISSION_ACTIONS.MANAGE, '/prompt-audit/settings'],
  ])(
    'uses one entry for an administrator with %s permission',
    (action, url) => {
      const { result } = sidebarFor(undefined, undefined, true, {
        role: ROLE.ADMIN,
        permissions: {
          admin_permissions: {
            [ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT]: { [action]: true },
          },
        },
      })
      const promptItems = result.current
        .flatMap((group) => group.items)
        .filter((item) => item.title === 'Prompt audit')
      expect(promptItems).toHaveLength(1)
      expect(promptItems[0]).toMatchObject({ url })
    }
  )

  it('hides the entry without prompt-audit read or manage permission', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
    })
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Prompt audit')
    ).toBe(false)
  })
})

describe('distribution risk sidebar entry', () => {
  it.each([ADMIN_PERMISSION_ACTIONS.READ, ADMIN_PERMISSION_ACTIONS.MANAGE])(
    'shows the entry with distribution-risk %s permission',
    (action) => {
      const { result } = sidebarFor(undefined, undefined, true, {
        role: ROLE.ADMIN,
        permissions: {
          admin_permissions: {
            [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: { [action]: true },
          },
        },
      })

      const generalItems =
        result.current.find((group) => group.id === 'general')?.items ?? []
      const adminItems =
        result.current.find((group) => group.id === 'admin')?.items ?? []
      expect(
        generalItems.find((item) => item.title === 'Risk logs')
      ).toMatchObject({ url: '/distribution-risk' })
      expect(adminItems.some((item) => item.url === '/distribution-risk')).toBe(
        false
      )
    }
  )

  it('hides the entry without distribution-risk read or manage permission', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
    })
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Risk logs')
    ).toBe(false)
  })
})

describe('audit log route access', () => {
  it('redirects a regular user to the forbidden page', () => {
    useAuthStore.getState().auth.setUser({
      id: 1,
      username: 'regular-user',
      role: ROLE.USER,
    })
    expect(() => AuditLogsRoute.options.beforeLoad?.({} as never)).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })

  it('allows an administrator to open the audit console', () => {
    useAuthStore.getState().auth.setUser({
      id: 2,
      username: 'administrator',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.AUDIT]: {
            [ADMIN_PERMISSION_ACTIONS.READ]: true,
          },
        },
      },
    })
    expect(() => AuditLogsRoute.options.beforeLoad?.({} as never)).not.toThrow()
  })

  it('redirects an administrator without audit-read permission', () => {
    useAuthStore.getState().auth.setUser({
      id: 3,
      username: 'restricted-administrator',
      role: ROLE.ADMIN,
    })
    expect(() => AuditLogsRoute.options.beforeLoad?.({} as never)).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })
})

describe('legacy resource sidebar settings', () => {
  it('migrates a legacy resource switch without overwriting the section setting', () => {
    const userConfig = parseSidebarModulesUser(
      JSON.stringify({
        console: { enabled: true, accountPool: false },
        resources: { enabled: true },
      })
    )

    expect(userConfig?.resources).toMatchObject({
      enabled: true,
      accountPool: false,
    })
  })
})

describe('model pricing badge', () => {
  function issue(modelName: string, pluginKey: string): ModelPricingIssue {
    return {
      model_name: modelName,
      plugin_key: pluginKey,
      plugin_name: pluginKey,
      reason: 'unconfigured',
    }
  }

  /** Lists the sidebar entries of the current view that carry a badge. */
  function BadgedEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
      .filter((item) => item.badge)
    return (
      <ul aria-label='Badged entries'>
        {entries.map((item) => (
          <li key={item.title}>{`${item.title}: ${item.badge}`}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[]
  ) {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url === '/api/option/model_pricing/issues' ? issues() : {},
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: BadgedEntries }),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return { client, get }
  }

  function badgedEntries() {
    return screen
      .getByRole('list', { name: 'Badged entries' })
      .querySelectorAll('li')
  }

  it('counts each task model once on the System Settings entry of the main sidebar', async () => {
    await renderSidebar('/dashboard/overview', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
      issue('shared-video', 'alpha'),
      issue('shared-video', 'beta'),
    ])

    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(1)
  })

  it('inside System Settings shows the count on Billing & Payment and Model Pricing', async () => {
    await renderSidebar('/system-settings/site', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
    ])

    expect(await screen.findByText('Model Pricing: 1')).toBeInTheDocument()
    expect(screen.getByText('Billing & Payment: 1')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(2)
  })

  it('follows plugin changes and saved prices without a page reload', async () => {
    let issues = [issue('kling-v3', 'kling')]
    const { client } = await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => issues
    )
    await screen.findByText('System Settings: 1')

    // A plugin action refreshes the count it may have changed.
    issues = [issue('kling-v3', 'kling'), issue('vidu-q3', 'vidu')]
    await act(() =>
      client.invalidateQueries({ queryKey: MODEL_PRICING_ISSUES_QUERY_KEY })
    )
    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()

    // Every pricing save runs this invalidation.
    issues = []
    await act(() => invalidateModelPricing(client))
    await waitFor(() => expect(badgedEntries()).toHaveLength(0))
  })

  it('never asks for the count below the super administrator role', async () => {
    const { get } = await renderSidebar(
      '/dashboard/overview',
      ROLE.ADMIN,
      () => [issue('kling-v3', 'kling')]
    )

    expect(
      await screen.findByRole('list', { name: 'Badged entries' })
    ).toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith('/api/option/model_pricing/issues')
    expect(badgedEntries()).toHaveLength(0)
  })
})
