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
import { RESOURCE_MODULES } from './sidebar-resources-registry'

export type SidebarSectionConfig = {
  enabled: boolean
  [key: string]: boolean
}

export type SidebarModulesAdminConfig = Record<string, SidebarSectionConfig>

// User-layer config is shape-identical to admin, but may be null
// to signal "no narrowing" (empty/invalid/legacy users).
export type SidebarModulesUserConfig = SidebarModulesAdminConfig | null

function buildDefaultResourcesSection(): SidebarSectionConfig {
  const section: SidebarSectionConfig = { enabled: true }
  for (const mod of RESOURCE_MODULES) {
    section[mod.id] = true
  }
  return section
}

export const SIDEBAR_MODULES_DEFAULT: SidebarModulesAdminConfig = {
  chat: {
    enabled: true,
    playground: true,
    chat: true,
  },
  console: {
    enabled: true,
    detail: true,
    token: true,
    log: true,
    audit: true,
    midjourney: true,
    task: true,
  },
  personal: {
    enabled: true,
    topup: true,
    personal: true,
    security: true,
  },
  resources: buildDefaultResourcesSection(),
  admin: {
    enabled: true,
    channel: true,
    models: true,
    redemption: true,
    user: true,
    setting: true,
    subscription: true,
    requestProcessing: true,
    contentModeration: true,
    sensitiveWords: true,
    distributionRisk: true,
  },
}

function buildUrlToConfigMap(): Record<
  string,
  { section: string; module: string }
> {
  const map: Record<string, { section: string; module: string }> = {
    '/playground': { section: 'chat', module: 'playground' },
    '/dashboard': { section: 'console', module: 'detail' },
    '/dashboard/overview': { section: 'console', module: 'detail' },
    '/dashboard/models': { section: 'console', module: 'detail' },
    '/dashboard/users': { section: 'console', module: 'detail' },
    '/keys': { section: 'console', module: 'token' },
    '/usage-logs': { section: 'console', module: 'log' },
    '/usage-logs/common': { section: 'console', module: 'log' },
    '/usage-logs/audit': { section: 'console', module: 'audit' },
    '/usage-logs/drawing': { section: 'console', module: 'midjourney' },
    '/usage-logs/task': { section: 'console', module: 'task' },
    '/wallet': { section: 'personal', module: 'topup' },
    '/profile': { section: 'personal', module: 'personal' },
    '/security': { section: 'personal', module: 'security' },
    '/channels': { section: 'admin', module: 'channel' },
    '/models': { section: 'admin', module: 'models' },
    '/models/metadata': { section: 'admin', module: 'models' },
    '/models/deployments': { section: 'admin', module: 'models' },
    '/users': { section: 'admin', module: 'user' },
    '/redemption-codes': { section: 'admin', module: 'redemption' },
    '/subscriptions': { section: 'admin', module: 'subscription' },
    '/request-processing': { section: 'admin', module: 'requestProcessing' },
    '/system-settings/models/protocols': {
      section: 'admin',
      module: 'models',
    },
    '/system-settings/security/client-policy': {
      section: 'admin',
      module: 'setting',
    },
    '/content-moderation/settings': {
      section: 'admin',
      module: 'contentModeration',
    },
    '/sensitive-words': {
      section: 'admin',
      module: 'sensitiveWords',
    },
    '/distribution-risk': { section: 'admin', module: 'distributionRisk' },
    '/distribution-risk/settings': {
      section: 'admin',
      module: 'distributionRisk',
    },
    '/system-settings/security/distribution-risk': {
      section: 'admin',
      module: 'distributionRisk',
    },
    '/system-settings/request-policies': {
      section: 'admin',
      module: 'setting',
    },
    '/system-settings/request-policies/routing': {
      section: 'admin',
      module: 'setting',
    },
    '/system-settings/request-policies/health': {
      section: 'admin',
      module: 'setting',
    },
    '/content-moderation': { section: 'admin', module: 'contentModeration' },
    '/content-moderation/storage': {
      section: 'admin',
      module: 'contentModeration',
    },
    // Legacy bookmarks resolve through redirect routes, but keep their module
    // mapping so saved sidebar visibility remains stable during navigation.
    '/prompt-audit': { section: 'admin', module: 'contentModeration' },
    '/prompt-audit/settings': {
      section: 'admin',
      module: 'contentModeration',
    },
    '/prompt-audit/storage': {
      section: 'admin',
      module: 'contentModeration',
    },
    '/prompt-audit/wordlists': {
      section: 'admin',
      module: 'sensitiveWords',
    },
    '/request-processing/prompt-audit': {
      section: 'admin',
      module: 'contentModeration',
    },
    '/request-processing/wordlists': {
      section: 'admin',
      module: 'sensitiveWords',
    },
    '/system-settings': { section: 'admin', module: 'setting' },
    '/system-settings/site': { section: 'admin', module: 'setting' },
  }

  for (const mod of RESOURCE_MODULES) {
    map[mod.url] = { section: 'resources', module: mod.id }
    for (const activeUrl of mod.activeUrls ?? []) {
      map[activeUrl] = { section: 'resources', module: mod.id }
    }
  }

  return map
}

export const SIDEBAR_URL_TO_CONFIG_MAP = buildUrlToConfigMap()

function applyLegacyPromptAuditModuleAlias(
  parsed: Record<string, unknown>,
  result: SidebarModulesAdminConfig
): void {
  const legacy = parsed.admin
  if (!legacy || typeof legacy !== 'object') return
  const legacyConfig = legacy as Record<string, unknown>
  if (!('promptAudit' in legacyConfig)) return
  const enabled = toBoolean(legacyConfig.promptAudit, true)
  if (result.admin && !('contentModeration' in result.admin)) {
    result.admin.contentModeration = enabled
  }
  if (result.admin && !('sensitiveWords' in result.admin)) {
    result.admin.sensitiveWords = enabled
  }
  if (result.admin) delete result.admin.promptAudit
}

const toBoolean = (value: unknown, fallback: boolean): boolean => {
  if (typeof value === 'boolean') return value
  if (typeof value === 'number') {
    if (value === 1) return true
    if (value === 0) return false
    return fallback
  }
  if (typeof value === 'string') {
    const normalized = value.trim().toLowerCase()
    if (normalized === 'true' || normalized === '1') return true
    if (normalized === 'false' || normalized === '0') return false
  }
  return fallback
}

export function cloneSidebarModulesDefault(): SidebarModulesAdminConfig {
  return Object.entries(
    SIDEBAR_MODULES_DEFAULT
  ).reduce<SidebarModulesAdminConfig>((acc, [section, config]) => {
    acc[section] = { ...config }
    return acc
  }, {})
}

/**
 * Migrate legacy alias keys (e.g. console.accountPool -> resources.accountPool)
 * when the canonical resources.<id> key is absent from saved JSON.
 */
function applyLegacyResourceAliases(
  parsed: Record<string, unknown>,
  result: SidebarModulesAdminConfig
): void {
  const rawResources =
    parsed.resources && typeof parsed.resources === 'object'
      ? (parsed.resources as Record<string, unknown>)
      : null

  for (const mod of RESOURCE_MODULES) {
    const aliases = [
      ...(mod.legacyConfigAlias ? [mod.legacyConfigAlias] : []),
      ...(mod.legacyConfigAliases ?? []),
    ]
    if (aliases.length === 0) continue
    const legacyValues = aliases.flatMap(({ section, module }) => {
      const rawLegacySection =
        parsed[section] && typeof parsed[section] === 'object'
          ? (parsed[section] as Record<string, unknown>)
          : null
      if (rawLegacySection && module in rawLegacySection) {
        return [
          toBoolean(rawLegacySection.enabled, true) &&
            toBoolean(rawLegacySection[module], true),
        ]
      }
      return []
    })

    if (
      legacyValues.length > 0 &&
      (!rawResources || !(mod.id in rawResources))
    ) {
      if (!result.resources) {
        result.resources = { ...SIDEBAR_MODULES_DEFAULT.resources }
      }
      result.resources[mod.id] = legacyValues.some(Boolean)
    }

    for (const { section, module } of aliases) {
      if (result[section] && module in result[section]) {
        delete result[section][module]
      }
    }
  }
}

export function parseSidebarModulesAdmin(
  value: string | null | undefined
): SidebarModulesAdminConfig {
  const defaults = cloneSidebarModulesDefault()
  if (!value || value.trim() === '') return defaults

  try {
    const parsed = JSON.parse(value) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object') return defaults
    const result: SidebarModulesAdminConfig = {}

    Object.entries(parsed).forEach(([sectionKey, raw]) => {
      if (!raw || typeof raw !== 'object') return

      const defaultSection = defaults[sectionKey] ?? { enabled: true }
      const sectionConfig: SidebarSectionConfig = {
        enabled: toBoolean(
          (raw as Record<string, unknown>).enabled,
          defaultSection.enabled ?? true
        ),
      }

      Object.entries(raw as Record<string, unknown>).forEach(
        ([moduleKey, moduleValue]) => {
          if (moduleKey === 'enabled') return
          sectionConfig[moduleKey] = toBoolean(
            moduleValue,
            defaultSection[moduleKey] ?? true
          )
        }
      )

      result[sectionKey] = sectionConfig
    })

    applyLegacyResourceAliases(parsed, result)
    applyLegacyPromptAuditModuleAlias(parsed, result)

    Object.entries(defaults).forEach(([sectionKey, config]) => {
      if (!result[sectionKey]) {
        result[sectionKey] = { ...config }
        return
      }

      Object.entries(config).forEach(([moduleKey, moduleValue]) => {
        if (!(moduleKey in result[sectionKey])) {
          result[sectionKey][moduleKey] = moduleValue
        }
      })
    })

    return result
  } catch {
    return defaults
  }
}

export function parseSidebarModulesUser(
  value: string | null | undefined
): SidebarModulesUserConfig {
  if (!value || value.trim() === '') {
    return null
  }
  try {
    const parsed = JSON.parse(value) as Record<string, unknown>
    if (!parsed || typeof parsed !== 'object') return null
    const result: SidebarModulesAdminConfig = {}
    Object.entries(parsed).forEach(([sectionKey, raw]) => {
      if (!raw || typeof raw !== 'object') return
      const sectionConfig: SidebarSectionConfig = {
        enabled: toBoolean((raw as Record<string, unknown>).enabled, true),
      }
      Object.entries(raw as Record<string, unknown>).forEach(
        ([moduleKey, moduleValue]) => {
          if (moduleKey === 'enabled') return
          sectionConfig[moduleKey] = toBoolean(moduleValue, true)
        }
      )
      result[sectionKey] = sectionConfig
    })
    // Migrate legacy user aliases without injecting missing defaults
    const rawResources =
      parsed.resources && typeof parsed.resources === 'object'
        ? (parsed.resources as Record<string, unknown>)
        : null
    for (const mod of RESOURCE_MODULES) {
      const aliases = [
        ...(mod.legacyConfigAlias ? [mod.legacyConfigAlias] : []),
        ...(mod.legacyConfigAliases ?? []),
      ]
      const legacyValues = aliases.flatMap(({ section, module }) => {
        const rawLegacy =
          parsed[section] && typeof parsed[section] === 'object'
            ? (parsed[section] as Record<string, unknown>)
            : null
        if (rawLegacy && module in rawLegacy) {
          return [
            toBoolean(rawLegacy.enabled, true) &&
              toBoolean(rawLegacy[module], true),
          ]
        }
        return []
      })
      if (
        legacyValues.length > 0 &&
        (!rawResources || !(mod.id in rawResources))
      ) {
        result.resources = {
          ...result.resources,
          enabled: result.resources?.enabled ?? true,
          [mod.id]: legacyValues.some(Boolean),
        }
      }
    }
    const legacyAdmin = parsed.admin
    if (
      legacyAdmin &&
      typeof legacyAdmin === 'object' &&
      'promptAudit' in legacyAdmin
    ) {
      const legacyConfig = legacyAdmin as Record<string, unknown>
      const enabled = toBoolean(legacyConfig.promptAudit, true)
      if (result.admin && !('contentModeration' in result.admin)) {
        result.admin.contentModeration = enabled
      }
      if (result.admin && !('sensitiveWords' in result.admin)) {
        result.admin.sensitiveWords = enabled
      }
    }
    return result
  } catch {
    return null
  }
}

export function serializeSidebarModulesAdmin(
  config: SidebarModulesAdminConfig
): string {
  return JSON.stringify(config)
}
