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
import type {
  ClientMatchMode,
  ClientMatchSource,
  ClientPolicyMode,
} from '@/lib/client-policy'

type MatchConfig = {
  source: ClientMatchSource
  header?: string
  mode: ClientMatchMode
  value: string
}

export type Match = MatchConfig & { draftId: number }
export type Rule = { draftId: number; name: string; matches: Match[] }
export type StoredRule = { name: string; matches: MatchConfig[] }
export type Policy = { mode: ClientPolicyMode; clients: string[] }
export type RestrictedPolicyMode = Extract<ClientPolicyMode, 'allow' | 'deny'>
export const SAFE_HEADER_OPTIONS = [
  { label: 'Anthropic-Beta', value: 'anthropic-beta' },
  { label: 'Anthropic-Version', value: 'anthropic-version' },
  { label: 'Originator', value: 'originator' },
  { label: 'Client-Metadata', value: 'client-metadata' },
  { label: 'X-App', value: 'x-app' },
  { label: 'X-Codex-Beta-Features', value: 'x-codex-beta-features' },
  { label: 'X-Client-Request-Id', value: 'x-client-request-id' },
  { label: 'X-Goog-Api-Client', value: 'x-goog-api-client' },
  { label: 'X-Msh-Platform', value: 'x-msh-platform' },
  { label: 'X-Stainless-Lang', value: 'x-stainless-lang' },
  { label: 'X-Stainless-Runtime', value: 'x-stainless-runtime' },
  { label: 'X-Title', value: 'x-title' },
]

export type RuleTemplate = {
  id: string
  label: string
  name: string
  match: MatchConfig
}

let nextDraftId = 0

export function createDraftId(): number {
  nextDraftId += 1
  return nextDraftId
}

export const RULE_TEMPLATES: RuleTemplate[] = [
  {
    id: 'stainless-python',
    label: 'Python',
    name: 'python',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'python',
    },
  },
  {
    id: 'stainless-javascript',
    label: 'JavaScript',
    name: 'javascript',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'js',
    },
  },
  {
    id: 'stainless-go',
    label: 'Go',
    name: 'go',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'go',
    },
  },
  {
    id: 'stainless-java',
    label: 'Java',
    name: 'java',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'java',
    },
  },
  {
    id: 'stainless-ruby',
    label: 'Ruby',
    name: 'ruby',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'ruby',
    },
  },
  {
    id: 'stainless-php',
    label: 'PHP',
    name: 'php',
    match: {
      source: 'header',
      header: 'x-stainless-lang',
      mode: 'exact',
      value: 'php',
    },
  },
  {
    id: 'curl',
    label: 'curl',
    name: 'curl',
    match: {
      source: 'user_agent',
      mode: 'prefix',
      value: 'curl/',
    },
  },
  {
    id: 'postman',
    label: 'Postman',
    name: 'postman',
    match: {
      source: 'user_agent',
      mode: 'prefix',
      value: 'PostmanRuntime/',
    },
  },
  {
    id: 'httpie',
    label: 'HTTPie',
    name: 'httpie',
    match: {
      source: 'user_agent',
      mode: 'prefix',
      value: 'HTTPie/',
    },
  },
  {
    id: 'insomnia',
    label: 'Insomnia',
    name: 'insomnia',
    match: {
      source: 'user_agent',
      mode: 'prefix',
      value: 'insomnia/',
    },
  },
]

export const RULE_VALUE_PREFIX = 'rule:'
export const PRESET_VALUE_PREFIX = 'preset:'

export function parseRules(raw: string): Rule[] {
  try {
    const value: unknown = JSON.parse(raw)
    if (!Array.isArray(value)) return []
    return value
      .filter((item): item is StoredRule => {
        if (!item || typeof item !== 'object') return false
        const candidate = item as { name?: unknown; matches?: unknown }
        return (
          typeof candidate.name === 'string' && Array.isArray(candidate.matches)
        )
      })
      .map((rule) => ({
        draftId: createDraftId(),
        name: rule.name.trim(),
        matches: rule.matches
          .filter((item): item is MatchConfig => {
            if (!item || typeof item !== 'object') return false
            const candidate = item as Partial<Match>
            return (
              (candidate.source === 'path' ||
                candidate.source === 'user_agent' ||
                candidate.source === 'header') &&
              (candidate.mode === 'exact' || candidate.mode === 'prefix') &&
              typeof candidate.value === 'string'
            )
          })
          .map((match) => ({
            ...match,
            draftId: createDraftId(),
            header: match.header?.trim().toLowerCase(),
          })),
      }))
  } catch {
    return []
  }
}

export function parsePolicies(raw: string): Record<string, Policy> {
  try {
    const value: unknown = JSON.parse(raw)
    if (!value || typeof value !== 'object' || Array.isArray(value)) return {}
    const result: Record<string, Policy> = {}
    for (const [group, policy] of Object.entries(value)) {
      if (!policy || typeof policy !== 'object') continue
      const candidate = policy as { mode?: unknown; clients?: unknown }
      const mode =
        candidate.mode === 'allow' || candidate.mode === 'deny'
          ? candidate.mode
          : 'unrestricted'
      const clients = Array.isArray(candidate.clients)
        ? candidate.clients
            .filter((client): client is string => typeof client === 'string')
            .map((client) => client.trim().toLowerCase())
            .filter(Boolean)
        : []
      result[group] = { mode, clients }
    }
    return result
  } catch {
    return {}
  }
}

export function uniqueRuleName(base: string, rules: Rule[]): string {
  const normalizedBase = base.trim().toLowerCase() || 'custom_client'
  const names = new Set(rules.map((rule) => rule.name.trim().toLowerCase()))
  if (!names.has(normalizedBase)) return normalizedBase
  let suffix = 2
  while (names.has(`${normalizedBase}_${suffix}`)) suffix += 1
  return `${normalizedBase}_${suffix}`
}
