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
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { resolveSidebarView } from '@/components/layout/lib/sidebar-view-registry'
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
import { Route as DistributionRiskRoute } from '@/routes/_authenticated/distribution-risk'
import { Route as DistributionRiskSettingsRoute } from '@/routes/_authenticated/distribution-risk_.settings'
import { Route as PromptAuditSettingsAliasRoute } from '@/routes/_authenticated/prompt-audit/settings'
import { Route as PromptAuditWordlistsAliasRoute } from '@/routes/_authenticated/prompt-audit/wordlists'
import { Route as RequestProcessingClientPolicyRoute } from '@/routes/_authenticated/request-processing/client-policy'
import { Route as RequestProcessingRoute } from '@/routes/_authenticated/request-processing/index'
import { Route as RequestProcessingPromptAuditRoute } from '@/routes/_authenticated/request-processing/prompt-audit'
import { Route as RequestProcessingProtocolsRoute } from '@/routes/_authenticated/request-processing/protocols'
import { Route as RequestProcessingRiskDetectionRoute } from '@/routes/_authenticated/request-processing/risk-detection'
import { Route as RequestProcessingWordlistsRoute } from '@/routes/_authenticated/request-processing/wordlists'
import { Route as SystemSettingsRoute } from '@/routes/_authenticated/system-settings/route'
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

describe('request processing sidebar entry', () => {
  it('keeps request plugins in a dedicated navigation entry', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.SUPER_ADMIN,
    })
    const admin = result.current.find((group) => group.id === 'admin')
    const item = admin?.items.find(
      (navItem) => navItem.title === 'Request plugins'
    )
    expect(item).toMatchObject({
      title: 'Request plugins',
      url: '/request-processing',
    })
    expect(item && 'items' in item).toBe(false)
    expect(admin?.items.map((navItem) => navItem.title)).toContain(
      'Content moderation'
    )
    expect(admin?.items.map((navItem) => navItem.title)).toContain(
      'Sensitive words'
    )
    expect(admin?.items.map((navItem) => navItem.title)).toContain(
      'Distribution risk'
    )
  })

  it('hides request plugins without hiding prompt audit or distribution risk', () => {
    const { result } = sidebarFor(
      { admin: { enabled: true, requestProcessing: false } },
      undefined,
      true,
      { role: ROLE.SUPER_ADMIN }
    )
    const titles = result.current
      .find((group) => group.id === 'admin')
      ?.items.map((item) => item.title)

    expect(titles).not.toContain('Request plugins')
    expect(titles).toContain('Content moderation')
    expect(titles).toContain('Distribution risk')
  })

  it('shows prompt settings to an administrator with prompt manage permission', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT]: {
            [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
          },
        },
      },
    })
    const item = result.current
      .find((group) => group.id === 'admin')
      ?.items.find((navItem) => navItem.title === 'Content moderation')
    expect(item).toMatchObject({
      title: 'Content moderation',
      url: '/content-moderation/settings',
    })
  })

  it('hides request plugins from administrators below the root role', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
    })
    const item = result.current
      .find((group) => group.id === 'admin')
      ?.items.find((navItem) => navItem.title === 'Request plugins')
    expect(item).toBeUndefined()
  })

  it('shows the risk log link to an administrator with risk-read permission', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: {
            [ADMIN_PERMISSION_ACTIONS.READ]: true,
          },
        },
      },
    })
    const item = result.current
      .find((group) => group.id === 'admin')
      ?.items.find((navItem) => navItem.title === 'Distribution risk')
    expect(item).toMatchObject({
      title: 'Distribution risk',
      url: '/distribution-risk',
      activeUrls: expect.arrayContaining(['/distribution-risk']),
    })
  })

  it('shows risk settings, but not risk logs, to an administrator with manage-only permission', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: {
            [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
          },
        },
      },
    })
    const item = result.current
      .find((group) => group.id === 'admin')
      ?.items.find((navItem) => navItem.title === 'Distribution risk')
    expect(item).toMatchObject({
      title: 'Distribution risk',
      url: '/distribution-risk/settings',
    })
  })

  it('places request plugins, prompt audit, and distribution risk in one workspace', () => {
    for (const path of ['/request-processing']) {
      expect(resolveSidebarView(path)).toBeNull()
    }

    for (const path of [
      '/content-moderation',
      '/content-moderation/storage',
      '/content-moderation/settings',
      '/distribution-risk',
      '/distribution-risk/settings',
    ]) {
      expect(resolveSidebarView(path)).toBeNull()
    }

    for (const path of [
      '/system-settings/security/client-policy',
      '/system-settings/request-policies/routing',
      '/system-settings/request-policies/health',
    ]) {
      expect(resolveSidebarView(path)?.id).toBe('system-settings')
    }
  })

  it('forwards former built-in processor links to their owning feature pages', () => {
    const redirects = [
      [RequestProcessingProtocolsRoute, '/system-settings/models/$section'],
      [
        RequestProcessingClientPolicyRoute,
        '/system-settings/security/$section',
      ],
      [RequestProcessingRiskDetectionRoute, '/distribution-risk/settings'],
    ] as const

    for (const [route, target] of redirects) {
      expect(() => route.options.beforeLoad?.({} as never)).toThrow(
        expect.objectContaining({
          options: expect.objectContaining({ to: target }),
        })
      )
    }

    for (const [route, target] of [
      [RequestProcessingPromptAuditRoute, '/content-moderation/settings'],
      [RequestProcessingWordlistsRoute, '/sensitive-words'],
    ] as const) {
      expect(() => route.options.beforeLoad?.({} as never)).toThrow(
        expect.objectContaining({
          options: expect.objectContaining({ to: target }),
        })
      )
    }

    for (const [route, target] of [
      [PromptAuditSettingsAliasRoute, '/content-moderation/settings'],
      [PromptAuditWordlistsAliasRoute, '/sensitive-words'],
    ] as const) {
      expect(() => route.options.beforeLoad?.({} as never)).toThrow(
        expect.objectContaining({
          options: expect.objectContaining({ to: target }),
        })
      )
    }
  })

  it('sends a non-root user entering the old workspace to an accessible feature', () => {
    useAuthStore.getState().auth.setUser({
      id: 6,
      username: 'prompt-manager',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT]: {
            [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
          },
        },
      },
    })
    expect(() =>
      RequestProcessingRoute.options.beforeLoad?.({} as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({
          to: '/content-moderation/settings',
        }),
      })
    )

    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'risk-manager',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: {
            [ADMIN_PERMISSION_ACTIONS.READ]: true,
          },
        },
      },
    })
    expect(() =>
      RequestProcessingRoute.options.beforeLoad?.({} as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/distribution-risk' }),
      })
    )

    useAuthStore.getState().auth.setUser({
      id: 8,
      username: 'admin',
      role: ROLE.ADMIN,
    })
    expect(() =>
      RequestProcessingRoute.options.beforeLoad?.({} as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })

  it('keeps request plugin management available to superadmins', () => {
    useAuthStore.getState().auth.setUser({
      id: 9,
      username: 'root',
      role: ROLE.SUPER_ADMIN,
    })
    expect(() =>
      RequestProcessingRoute.options.beforeLoad?.({} as never)
    ).not.toThrow()
  })

  it('allows a risk manager to open settings without access to the log or root settings', () => {
    useAuthStore.getState().auth.setUser({
      id: 4,
      username: 'risk-manager',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: {
            [ADMIN_PERMISSION_ACTIONS.MANAGE]: true,
          },
        },
      },
    })
    expect(() =>
      DistributionRiskRoute.options.beforeLoad?.({} as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
    expect(() =>
      DistributionRiskSettingsRoute.options.beforeLoad?.({} as never)
    ).not.toThrow()
    expect(() =>
      SystemSettingsRoute.options.beforeLoad?.({
        location: { pathname: '/system-settings/security/distribution-risk' },
      } as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/distribution-risk/settings' }),
      })
    )
    expect(() =>
      SystemSettingsRoute.options.beforeLoad?.({
        location: { pathname: '/system-settings/security/ssrf' },
      } as never)
    ).toThrow(
      expect.objectContaining({
        options: expect.objectContaining({ to: '/403' }),
      })
    )
  })

  it('keeps risk settings unavailable for a read-only administrator', () => {
    useAuthStore.getState().auth.setUser({
      id: 5,
      username: 'risk-reader',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: {
          [ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK]: { read: true },
        },
      },
    })
    expect(() =>
      DistributionRiskSettingsRoute.options.beforeLoad?.({} as never)
    ).toThrow(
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

  it('migrates the legacy prompt audit switch to both new policy modules', () => {
    const config = parseSidebarModulesAdmin(
      JSON.stringify({ admin: { enabled: true, promptAudit: false } })
    )

    expect(config.admin.contentModeration).toBe(false)
    expect(config.admin.sensitiveWords).toBe(false)
    expect(config.admin).not.toHaveProperty('promptAudit')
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

  function SidebarEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
    return (
      <ul aria-label='Sidebar entries'>
        {entries.map((item) => (
          <li key={item.title}>{item.title}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[],
    adminConfig?: object,
    Sidebar = BadgedEntries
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
    client.setQueryData(['status'], {
      SidebarModulesAdmin: adminConfig ? JSON.stringify(adminConfig) : '',
    })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: Sidebar }),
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

  it('shows all available policy features in the request-processing workspace', async () => {
    await renderSidebar(
      '/request-processing',
      ROLE.SUPER_ADMIN,
      () => [],
      undefined,
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(
      within(entries)
        .getAllByRole('listitem')
        .map((item) => item.textContent)
    ).toEqual(
      expect.arrayContaining([
        'Request plugins',
        'Content moderation',
        'Distribution risk',
      ])
    )
  })

  it('honors prompt audit module visibility in the shared workspace', async () => {
    await renderSidebar(
      '/request-processing',
      ROLE.SUPER_ADMIN,
      () => [],
      { admin: { enabled: true, promptAudit: false } },
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(
      within(entries).queryByText('Content moderation')
    ).not.toBeInTheDocument()
    expect(within(entries).getByText('Request plugins')).toBeInTheDocument()
  })

  it('honors distribution risk module visibility in the shared workspace', async () => {
    await renderSidebar(
      '/request-processing',
      ROLE.SUPER_ADMIN,
      () => [],
      { admin: { enabled: true, distributionRisk: false } },
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(
      within(entries).queryByText('Risk detection settings')
    ).not.toBeInTheDocument()
    expect(within(entries).queryByText('Risk logs')).not.toBeInTheDocument()
    expect(within(entries).getByText('Request plugins')).toBeInTheDocument()
  })

  it('honors the request plugin toggle without hiding prompt audit or risk', async () => {
    await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => [],
      { admin: { enabled: true, requestProcessing: false } },
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(
      within(entries).queryByText('Request plugins')
    ).not.toBeInTheDocument()
    expect(within(entries).getByText('Content moderation')).toBeInTheDocument()
    expect(within(entries).getByText('Distribution risk')).toBeInTheDocument()
  })

  it('honors system settings visibility for client and request policies', async () => {
    await renderSidebar(
      '/system-settings/security/client-policy',
      ROLE.SUPER_ADMIN,
      () => [],
      { admin: { enabled: true, setting: false } },
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(
      within(entries).queryByText('Client policies')
    ).not.toBeInTheDocument()
    expect(
      within(entries).queryByText('Request policies')
    ).not.toBeInTheDocument()
  })

  it('opens request policy sections in the system settings workspace', async () => {
    await renderSidebar(
      '/system-settings/request-policies/routing',
      ROLE.SUPER_ADMIN,
      () => [],
      undefined,
      SidebarEntries
    )

    const entries = screen.getByRole('list', { name: 'Sidebar entries' })
    expect(within(entries).getByText('Request policies')).toBeInTheDocument()
    expect(
      within(entries).getByText('Sessions and retries')
    ).toBeInTheDocument()
    expect(within(entries).getByText('Channel health')).toBeInTheDocument()
  })
})
