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
import { Brain, Timeline } from 'lucide-react'
import type { ElementType } from 'react'

import type { AuthUser } from '@/stores/auth-store'

export type ResourceModuleDefinition = {
  /** Key stored under sidebar_modules.resources.<id> */
  id: string
  /** Key evaluated in user.permissions.resources[permissionKey] */
  permissionKey: string
  /** Additional capability keys accepted for grouped resources. */
  permissionKeys?: readonly string[]
  /** Legacy top-level boolean key on user.permissions, if any */
  legacyPermissionKey?: 'account_pool'
  /** Legacy top-level boolean keys accepted for grouped resources. */
  legacyPermissionKeys?: readonly string[]
  /** Legacy section/module location in historical SidebarModulesAdmin JSON */
  legacyConfigAlias?: { section: string; module: string }
  /** Legacy section/module locations in historical SidebarModules JSON */
  legacyConfigAliases?: readonly { section: string; module: string }[]
  url: string
  activeUrls?: string[]
  icon: ElementType
  titleKey: string
  descriptionKey: string
  /** Whether users may hide this item in their personal sidebar preferences */
  userConfigurable: boolean
}

/**
 * Single source of truth for flat entries in the sidebar "Resources" group.
 * Adding a new sidebar resource module only requires appending an entry here
 * (plus registering its backend capability via setting/resource_modules).
 */
export const RESOURCE_MODULES: readonly ResourceModuleDefinition[] = [
  {
    id: 'accountPool',
    permissionKey: 'account_pool',
    legacyPermissionKey: 'account_pool',
    legacyConfigAlias: { section: 'console', module: 'accountPool' },
    url: '/account-pool',
    icon: Timeline,
    titleKey: 'Account Pool',
    descriptionKey:
      'Read-only Codex, Claude, and Antigravity account pool visibility for allowed groups.',
    userConfigurable: false,
  },
  {
    id: 'modelLab',
    permissionKey: 'degradation_test',
    permissionKeys: ['degradation_test', 'fingerprint_test'],
    legacyPermissionKeys: ['degradation_test', 'fingerprint_test'],
    legacyConfigAliases: [
      { section: 'resources', module: 'degradationTest' },
      { section: 'resources', module: 'fingerprintTest' },
    ],
    url: '/model-lab',
    activeUrls: ['/model-lab', '/degradation-test', '/fingerprint-test'],
    icon: Brain,
    titleKey: 'Model Lab',
    descriptionKey: 'Account pool, model diagnostics, and extension tools.',
    userConfigurable: true,
  },
] as const

export function canAccessResourceModule(
  user: AuthUser | null | undefined,
  permissionKey: string
): boolean {
  const requestedResourceEntry = user?.permissions?.resources?.[permissionKey]
  if (requestedResourceEntry !== undefined) {
    return requestedResourceEntry.enabled === true
  }
  const requestedLegacyPermission = (
    user?.permissions as Record<string, unknown> | undefined
  )?.[permissionKey]
  if (typeof requestedLegacyPermission === 'boolean') {
    return requestedLegacyPermission
  }
  return false
}

export function canAccessAnyResourceModule(
  user: AuthUser | null | undefined,
  permissionKeys: readonly string[]
): boolean {
  return permissionKeys.some((permissionKey) =>
    canAccessResourceModule(user, permissionKey)
  )
}

export function getResourceCapability(
  user: AuthUser | null | undefined,
  permissionKey: string,
  capability: string
): boolean {
  return (
    user?.permissions?.resources?.[permissionKey]?.capabilities?.[
      capability
    ] === true
  )
}
