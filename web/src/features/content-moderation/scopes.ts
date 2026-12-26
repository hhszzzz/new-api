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

import type { PromptAuditScope, PromptScopePolicies } from './types'

export const PROMPT_AUDIT_SCOPES: PromptAuditScope[] = [
  'system',
  'developer',
  'user',
  'assistant',
  'tool_call',
  'tool_result',
  'task',
  'agent_context',
  'skill',
  'mcp',
]

export function promptAuditScopeLabel(
  scope: PromptAuditScope,
  t: TFunction
): string {
  switch (scope) {
    case 'system':
      return t('System instructions')
    case 'developer':
      return t('Developer instructions')
    case 'user':
      return t('User messages')
    case 'assistant':
      return t('Historical assistant messages')
    case 'tool_call':
      return t('Tool call arguments')
    case 'tool_result':
      return t('Tool results')
    case 'task':
      return t('Task and standalone input')
    case 'agent_context':
      // Not conversation history: these are the wrapper blocks a client injects
      // into the user turn, such as <system-reminder> or environment context.
      return t('Agent context')
    case 'skill':
      return t('Skills')
    case 'mcp':
      return t('MCP tools')
  }
}

export function defaultPromptScopePolicies(): PromptScopePolicies {
  return Object.fromEntries(
    PROMPT_AUDIT_SCOPES.map((scope) => [
      scope,
      {
        library_ids: ['user', 'task', 'agent_context', 'skill'].includes(scope)
          ? ['manual']
          : [],
        model_audit: true,
      },
    ])
  ) as PromptScopePolicies
}

export function normalizePromptScopePolicies(
  policies?: Partial<PromptScopePolicies>
): PromptScopePolicies {
  const result = { ...defaultPromptScopePolicies(), ...policies }
  for (const scope of ['agent_context', 'skill', 'mcp'] as const) {
    if (!policies?.[scope]) {
      const inherited = result[scope === 'mcp' ? 'tool_result' : 'user']
      result[scope] = { ...inherited, library_ids: [...inherited.library_ids] }
    }
  }
  return result
}

export function promptWordlistError(code: string, t: TFunction): string {
  if (code.startsWith('download_http_')) {
    return t('Source returned HTTP {{status}}', {
      status: code.slice('download_http_'.length),
    })
  }
  switch (code) {
    case 'source_rate_limited':
      return t('Source rate limit reached. Try again later.')
    case 'empty_wordlist':
    case 'no_wordlist_files':
      return t('No supported sensitive-word entries were found.')
    case 'invalid_encoding':
      return t('The sensitive-word source must use UTF-8 encoding.')
    case 'unsupported_format':
    case 'invalid_word':
      return t('Unsupported sensitive-word source format or invalid entry.')
    case 'file_too_large':
      return t('Each sensitive-word source file must not exceed 10 MiB.')
    case 'source_too_large':
      return t('All data downloaded from one source must not exceed 30 MiB.')
    case 'too_many_words':
      return t(
        'A sensitive-word source can contain at most 500,000 unique entries.'
      )
    case 'too_many_files':
      return t(
        'A GitHub source can contain at most 100 supported sensitive-word files.'
      )
    case 'github_tree_too_large':
      return t(
        'The GitHub directory is too large to scan. Select a smaller directory or a single file.'
      )
    default:
      return t('The source could not be downloaded or processed.')
  }
}

export function promptWordlistStatus(status: string, t: TFunction): string {
  switch (status) {
    case 'ready':
      return t('Ready')
    case 'failed':
      return t('Failed')
    case 'updating':
      return t('Updating...')
    default:
      return t('Queued')
  }
}
