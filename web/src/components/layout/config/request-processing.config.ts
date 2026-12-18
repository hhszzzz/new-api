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
import { ScanSearch, ShieldAlert, ShieldCheck, Workflow } from 'lucide-react'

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
  const items: NavItem[] = []

  if (isRoot) {
    items.push({
      title: t('Request plugins'),
      url: '/request-processing',
      configUrls: ['/request-processing'],
      icon: Workflow,
    })
  }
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
  if (canReadPromptAudit || canManagePromptAudit) {
    items.push({
      title: t('Prompt audit'),
      url: canReadPromptAudit ? '/prompt-audit' : '/prompt-audit/settings',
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
      icon: ScanSearch,
    })
  }
  if (
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
      ADMIN_PERMISSION_ACTIONS.READ
    )
  ) {
    items.push({
      title: t('Risk logs'),
      url: '/distribution-risk',
      configUrls: ['/distribution-risk'],
      icon: ShieldAlert,
    })
  }
  if (
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
      ADMIN_PERMISSION_ACTIONS.MANAGE
    )
  ) {
    items.push({
      title: t('Risk detection settings'),
      url: '/distribution-risk/settings',
      configUrls: ['/distribution-risk/settings'],
      icon: ShieldCheck,
    })
  }
  return [{ id: 'request-processing', title: t('Request processing'), items }]
}

/** Request plugins and their retained policy settings share a workspace. */
export const REQUEST_PROCESSING_VIEW: SidebarView = {
  id: 'request-processing',
  pathPattern:
    /^(?:\/request-processing|\/prompt-audit|\/distribution-risk)(?:\/|$)/,
  parent: {
    to: '/dashboard/overview',
    label: 'Back to Dashboard',
  },
  getNavGroups: getRequestProcessingNavGroups,
}
