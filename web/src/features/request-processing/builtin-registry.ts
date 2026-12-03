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
  ArrowLeftRight,
  BookText,
  ScanSearch,
  ShieldAlert,
  ShieldCheck,
  type LucideIcon,
} from 'lucide-react'

import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

export type BuiltinRequestProcessingId =
  | 'protocols'
  | 'client-policy'
  | 'prompt-audit'
  | 'wordlists'
  | 'risk-detection'

export type BuiltinRequestProcessingRoute =
  | '/request-processing/protocols'
  | '/request-processing/client-policy'
  | '/request-processing/prompt-audit'
  | '/request-processing/wordlists'
  | '/request-processing/risk-detection'

export type BuiltinRequestProcessingItem = {
  id: BuiltinRequestProcessingId
  titleKey: string
  descriptionKey: string
  to: BuiltinRequestProcessingRoute
  icon: LucideIcon
  iconClassName: string
  stages: readonly string[]
  access: 'super-admin' | 'prompt-audit' | 'distribution-risk'
  saveMode: 'form' | 'immediate'
  dialogClassName: string
  dialogHeight: string
}

export const BUILTIN_REQUEST_PROCESSING_ITEMS: readonly BuiltinRequestProcessingItem[] =
  [
    {
      id: 'protocols',
      titleKey: 'Protocol conversion',
      descriptionKey:
        'Manage global protocol conversion, upstream selection, and conversation continuity.',
      to: '/request-processing/protocols',
      icon: ArrowLeftRight,
      iconClassName: 'text-violet-600 dark:text-violet-400',
      stages: ['request'],
      access: 'super-admin',
      saveMode: 'form',
      dialogClassName: 'sm:max-w-3xl',
      dialogHeight: 'auto',
    },
    {
      id: 'client-policy',
      titleKey: 'Client Policies',
      descriptionKey:
        'Identify clients from request headers and allow or deny them per user group.',
      to: '/request-processing/client-policy',
      icon: ShieldCheck,
      iconClassName: 'text-blue-600 dark:text-blue-400',
      stages: ['ingress'],
      access: 'super-admin',
      saveMode: 'form',
      dialogClassName: 'sm:max-w-5xl',
      dialogHeight: 'min(74vh, 680px)',
    },
    {
      id: 'prompt-audit',
      titleKey: 'Prompt audit',
      descriptionKey:
        'Inspect prompts and replies with guard models, risk categories, and blocking modes.',
      to: '/request-processing/prompt-audit',
      icon: ScanSearch,
      iconClassName: 'text-amber-600 dark:text-amber-400',
      stages: ['ingress', 'reply'],
      access: 'prompt-audit',
      saveMode: 'form',
      dialogClassName: 'sm:max-w-5xl',
      dialogHeight: 'min(78vh, 740px)',
    },
    {
      id: 'wordlists',
      titleKey: 'Wordlists',
      descriptionKey:
        'Manage keyword libraries and remote wordlist sources used by prompt auditing.',
      to: '/request-processing/wordlists',
      icon: BookText,
      iconClassName: 'text-indigo-600 dark:text-indigo-400',
      stages: ['ingress'],
      access: 'prompt-audit',
      saveMode: 'immediate',
      dialogClassName: 'sm:max-w-5xl',
      dialogHeight: 'auto',
    },
    {
      id: 'risk-detection',
      titleKey: 'Distribution risk',
      descriptionKey:
        'Detect abnormal multi-IP, multi-client, or high-concurrency token sharing.',
      to: '/request-processing/risk-detection',
      icon: ShieldAlert,
      iconClassName: 'text-rose-600 dark:text-rose-400',
      stages: ['report'],
      access: 'distribution-risk',
      saveMode: 'form',
      dialogClassName: 'sm:max-w-3xl',
      dialogHeight: 'auto',
    },
  ] as const

export const DEFAULT_PROTOCOL_POLICY_SETTINGS = {
  'global.protocol_policy':
    '{"version":1,"conversion":"safe","selection":"declared","request_mode":"structured","state_scope":"bridge"}',
}

export const DEFAULT_CLIENT_POLICY_SETTINGS = {
  'client_policy_setting.enabled': 'true',
  'client_policy_setting.rules': '[]',
  'client_policy_setting.group_policies': '{}',
}

export function canAccessRequestProcessing(user: AuthUser | null): boolean {
  if (!user) return false
  if (user.role === ROLE.SUPER_ADMIN) return true
  if (user.role < ROLE.ADMIN) return false
  return (
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
      ADMIN_PERMISSION_ACTIONS.MANAGE
    ) ||
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
      ADMIN_PERMISSION_ACTIONS.MANAGE
    )
  )
}

export function getAccessibleBuiltinItems(
  user: AuthUser | null
): BuiltinRequestProcessingItem[] {
  if (!user) return []
  const isSuperAdmin = user.role === ROLE.SUPER_ADMIN
  const canManagePromptAudit =
    user.role >= ROLE.ADMIN &&
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.PROMPT_AUDIT,
      ADMIN_PERMISSION_ACTIONS.MANAGE
    )
  const canManageDistributionRisk =
    user.role >= ROLE.ADMIN &&
    hasPermission(
      user,
      ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
      ADMIN_PERMISSION_ACTIONS.MANAGE
    )

  return BUILTIN_REQUEST_PROCESSING_ITEMS.filter((item) => {
    if (item.access === 'super-admin') return isSuperAdmin
    if (item.access === 'prompt-audit') return canManagePromptAudit
    return canManageDistributionRisk
  })
}
