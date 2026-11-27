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
import {
  Activity,
  Box,
  ClipboardList,
  CreditCard,
  FileText,
  FlaskConical,
  Key,
  LayoutDashboard,
  ListTodo,
  MessageSquare,
  PlugZap,
  Radio,
  Route,
  ServerCog,
  Settings,
  ShieldCheck,
  Ticket,
  User,
  Users,
  Wallet,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { SidebarBadges, SidebarData } from '@/components/layout/types'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import {
  RESOURCE_MODULES,
  canAccessResourceModule,
} from '@/lib/sidebar-resources-registry'
import { useAuthStore } from '@/stores/auth-store'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const resourceItems = RESOURCE_MODULES.filter((mod) =>
    canAccessResourceModule(user, mod.permissionKey)
  ).map((mod) => ({
    title: t(mod.titleKey),
    url: mod.url,
    activeUrls: mod.activeUrls,
    icon: mod.icon,
  }))
  const canReadPromptAudit = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canManagePromptAudit = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const canReadDistributionRisk = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canManageDistributionRisk = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const canManageRequestPlugins = user?.role === ROLE.SUPER_ADMIN
  const requestProcessingItems = [
    ...(canManageRequestPlugins
      ? [{ title: t('Request plugins'), url: '/request-processing' }]
      : []),
    ...(canManageRequestPlugins
      ? [
          {
            title: t('Request policies'),
            url: '/system-settings/request-policies',
            icon: Route,
            configUrls: ['/system-settings/request-policies'],
          },
        ]
      : []),
    ...(canManageRequestPlugins
      ? [
          {
            title: t('Client policies'),
            url: '/system-settings/security/client-policy',
            configUrls: ['/system-settings/security/client-policy'],
          },
        ]
      : []),
    ...(canReadPromptAudit || canManagePromptAudit
      ? [
          {
            title: t('Prompt logs'),
            url: canReadPromptAudit
              ? '/prompt-audit'
              : '/prompt-audit/settings',
            activeUrls: [
              '/prompt-audit',
              '/prompt-audit/settings',
              '/prompt-audit/wordlists',
              '/prompt-audit/storage',
            ],
            configUrls: [
              '/prompt-audit',
              '/prompt-audit/settings',
              '/prompt-audit/wordlists',
              '/prompt-audit/storage',
            ],
          },
        ]
      : []),
    ...(canReadDistributionRisk
      ? [
          {
            title: t('Risk logs'),
            url: '/distribution-risk',
            configUrls: ['/distribution-risk'],
          },
        ]
      : []),
    ...(canManageDistributionRisk
      ? [
          {
            title: t('Risk detection settings'),
            url: '/distribution-risk/settings',
            configUrls: [
              '/distribution-risk/settings',
              '/system-settings/security/distribution-risk',
            ],
          },
        ]
      : []),
  ]

  return {
    navGroups: [
      {
        id: 'chat',
        title: t('Chat'),
        items: [
          {
            title: t('Playground'),
            url: '/playground',
            icon: FlaskConical,
          },
          {
            title: t('Chat'),
            icon: MessageSquare,
            type: 'chat-presets',
          },
        ],
      },
      {
        id: 'general',
        title: t('General'),
        items: [
          {
            title: t('Overview'),
            url: '/dashboard/overview',
            icon: Activity,
          },
          {
            title: t('Dashboard'),
            url: '/dashboard/models',
            icon: LayoutDashboard,
          },
          {
            title: t('API Keys'),
            url: '/keys',
            icon: Key,
          },
          {
            title: t('Logs'),
            url: '/usage-logs/common',
            icon: FileText,
          },
          {
            title: t('Audit Logs'),
            url: '/usage-logs/audit',
            icon: ClipboardList,
            requiredRole: ROLE.ADMIN,
            requiredPermission: {
              resource: ADMIN_PERMISSION_RESOURCES.AUDIT,
              action: ADMIN_PERMISSION_ACTIONS.READ,
            },
          },
          {
            title: t('Task Logs'),
            url: '/usage-logs/task',
            activeUrls: ['/usage-logs/drawing'],
            configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
            icon: ListTodo,
          },
        ],
      },
      {
        id: 'personal',
        title: t('Personal'),
        items: [
          {
            title: t('Wallet'),
            url: '/wallet',
            icon: Wallet,
          },
          {
            title: t('Profile'),
            url: '/profile',
            icon: User,
          },
          {
            title: t('Security & Access'),
            url: '/security',
            icon: ShieldCheck,
          },
        ],
      },
      ...(resourceItems.length > 0
        ? [
            {
              id: 'resources',
              title: t('Resources'),
              items: resourceItems,
            },
          ]
        : []),
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          {
            title: t('System Info'),
            url: '/system-info',
            icon: ServerCog,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          ...(requestProcessingItems.length > 0
            ? [
                {
                  title: t('Request processing'),
                  icon: Workflow,
                  activeUrls: [
                    '/request-processing',
                    '/prompt-audit',
                    '/distribution-risk',
                    '/system-settings/security/distribution-risk',
                    '/system-settings/security/client-policy',
                  ],
                  items: requestProcessingItems,
                },
              ]
            : []),
          {
            title: t('System Settings'),
            url: '/system-settings/site',
            activeUrls: ['/system-settings'],
            icon: Settings,
            requiredRole: ROLE.SUPER_ADMIN,
            // Model pricing lives in System Settings.
            badge: badges.modelPricing,
          },
        ],
      },
    ],
  }
}
