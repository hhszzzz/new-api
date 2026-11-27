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
import type { TFunction } from 'i18next'
import {
  Route,
  ScanSearch,
  ShieldAlert,
  ShieldCheck,
  Workflow,
} from 'lucide-react'

import { getPolicySectionNavItems } from '@/features/system-settings/request-policies/section-registry'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import type { NavGroup, NavItem, SidebarBadges, SidebarView } from '../types'

function getRequestProcessingNavGroups(
  t: TFunction,
  _badges: SidebarBadges
): NavGroup[] {
  const user = useAuthStore.getState().auth.user
  const isRoot = user?.role === ROLE.SUPER_ADMIN
  const canReadPromptLogs = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canManagePromptAudit = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const canReadRiskLogs = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canManageRisk = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const items: NavItem[] = []

  if (isRoot) {
    items.push({
      title: t('Request plugins'),
      url: '/request-processing',
      icon: Workflow,
    })
  }
  if (isRoot) {
    items.push({
      title: t('Request policies'),
      icon: Route,
      activeUrls: [
        '/system-settings/request-policies',
        '/system-settings/request-policies/routing',
        '/system-settings/request-policies/health',
      ],
      items: getPolicySectionNavItems(t),
    })
  }
  if (canReadPromptLogs || canManagePromptAudit) {
    items.push({
      title: t('Prompt logs'),
      url: canReadPromptLogs ? '/prompt-audit' : '/prompt-audit/settings',
      activeUrls: [
        '/prompt-audit',
        '/prompt-audit/settings',
        '/prompt-audit/wordlists',
        '/prompt-audit/storage',
      ],
      icon: ScanSearch,
    })
  }
  if (canReadRiskLogs) {
    items.push({
      title: t('Risk logs'),
      url: '/distribution-risk',
      icon: ShieldAlert,
    })
  }
  if (canManageRisk) {
    items.push({
      title: t('Risk detection settings'),
      url: '/distribution-risk/settings',
      icon: ShieldCheck,
    })
  }
  if (isRoot) {
    items.push({
      title: t('Client policies'),
      url: '/system-settings/security/client-policy',
      icon: ShieldCheck,
    })
  }

  return [{ id: 'request-processing', title: t('Request processing'), items }]
}

/** Contextual navigation shared by request plugins, prompt logs and risk logs. */
export const REQUEST_PROCESSING_VIEW: SidebarView = {
  id: 'request-processing',
  pathPattern:
    /^\/(?:(?:request-processing|prompt-audit|distribution-risk)(?:\/|$)|system-settings\/(?:request-policies(?:\/|$)|security\/client-policy(?:\/|$)))/,
  parent: {
    to: '/dashboard/overview',
    label: 'Back to Dashboard',
  },
  getNavGroups: getRequestProcessingNavGroups,
}
