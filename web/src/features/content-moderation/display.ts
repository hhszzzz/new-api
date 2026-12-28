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

import { getProtocolName } from '@/features/usage-logs/lib/protocol-conversion'

export function promptAuditDetectorLabel(
  type: string | undefined,
  t: TFunction
): string {
  if (type === 'stored') return t('No review needed')
  if (type === 'wordlist') return t('Sensitive word source')
  // The two probe gates are named for their judge: the phrase list blocks
  // locally, the semantic gate is a TypeSafe call. Legacy rows written before
  // the split carry the undifferentiated probe_block value.
  if (type === 'probe_phrase') return t('Sensitive-word probe blocked')
  if (type === 'probe_semantic') return t('JEV probe blocked')
  if (type === 'probe_block') return t('Probe blocked')
  if (type === 'probe_fast_pass') return t('Probe allowed')
  return t('Model audit')
}

/** The Badge variants the shared component defines, named for this use. */
export type PromptAuditOutcomeVariant =
  | 'destructive'
  | 'warning'
  | 'secondary'
  | 'outline'

export interface PromptAuditOutcome {
  /** A translation key that already exists in every locale. */
  key: string
  variant: PromptAuditOutcomeVariant
}

/**
 * What one audit row came to, as a single reading. A finished request is read by
 * its decision, which is the verdict an operator acts on; one still in flight is
 * read by its status, because it has no verdict yet. Rendering the two apart made
 * a row carry two badges whose combination was not itself a state — a "done"
 * paired with a "block" only restated the second one — while still hiding the
 * pending states behind a decision slot that was empty for them.
 */
export function promptAuditOutcome(event: {
  status: string
  decision: string
}): PromptAuditOutcome {
  switch (event.status) {
    case 'queued':
      return { key: 'queued', variant: 'outline' }
    case 'processing':
      return { key: 'processing', variant: 'warning' }
    case 'retry':
      return { key: 'retry', variant: 'warning' }
    case 'failed':
      // A failed request may still carry the decision reached before it failed;
      // when it does, that verdict is the more useful reading, and it keeps its
      // own severity: an unreachable audit node is not a content violation.
      if (event.decision) {
        return {
          key: event.decision,
          variant: decisionOutcomeVariant(event.decision),
        }
      }
      return { key: 'failed', variant: 'destructive' }
    case 'stored':
      // Terminal without ever being inspected, so the status itself is the
      // whole reading: nothing needed review, so there is no decision to
      // prefer over it.
      return { key: 'No review needed', variant: 'outline' }
    default:
      if (event.decision) {
        return {
          key: event.decision,
          variant: decisionOutcomeVariant(event.decision),
        }
      }
      return { key: 'pending', variant: 'outline' }
  }
}

function decisionOutcomeVariant(decision: string): PromptAuditOutcomeVariant {
  // Unavailable means the audit never reached a verdict, so it shares the
  // warning tone with a flag rather than the red a real violation carries.
  if (decision === 'block') return 'destructive'
  if (decision === 'flag' || decision === 'unavailable') return 'warning'
  if (decision === 'pass') return 'secondary'
  return 'outline'
}

export function isPromptAuditContinuation(kind: string | undefined): boolean {
  return kind === 'continuation' || kind === 'continuation:unresolved'
}

export function promptAuditRequestKindLabel(
  kind: string | undefined,
  t: TFunction
): string {
  switch (kind) {
    case 'step':
      return t('Conversation step')
    case 'continuation':
      return t('Summary continuation')
    case 'continuation:unresolved':
      return t('Continuation linkage unresolved')
    case 'subagent':
      return t('Subagent')
    case 'side:safety':
      return t('Background: safety check')
    case 'side:web_search':
      return t('Background: web search')
    case 'side:web_fetch':
      return t('Background: web fetch')
    case 'side:web_summary':
      return t('Background: web summary')
    case 'side:status':
      return t('Background: status')
    case 'side:recap':
      return t('Background: recap')
    case 'side:summary':
      return t('Background: summary')
    case 'side:title':
      return t('Background: title')
    case 'side:memory':
      return t('Background: memory')
    default:
      return t('User question')
  }
}

export function promptAuditContentKindLabel(
  kind: string,
  t: TFunction
): string {
  if (kind === 'main') return t('Main requests')
  if (
    kind === 'prompt' ||
    kind === 'step' ||
    kind === 'subagent' ||
    isPromptAuditContinuation(kind)
  ) {
    return promptAuditRequestKindLabel(kind, t)
  }
  if (kind.startsWith('side:')) {
    if (
      [
        'side:safety',
        'side:web_search',
        'side:web_fetch',
        'side:web_summary',
        'side:status',
        'side:recap',
        'side:summary',
        'side:title',
        'side:memory',
      ].includes(kind)
    ) {
      return promptAuditRequestKindLabel(kind, t)
    }
    return t('Background request: {{kind}}', { kind: kind.slice(5) })
  }
  return t('Unknown request type: {{kind}}', { kind: kind || t('Unknown') })
}

export function promptAuditScoreRows(
  scores?: Record<string, number>
): Array<[string, number]> {
  if (!scores) return []
  return Object.entries(scores)
    .filter(([, score]) => Number.isFinite(score))
    .sort((left, right) => right[1] - left[1])
}

/**
 * The label key for one score. Category keys are their own translation keys;
 * the liveness probe is not a category and needs its own name.
 */
export function promptAuditScoreLabel(scoreKey: string): string {
  return scoreKey === 'probe' ? 'Liveness probe' : scoreKey
}

/**
 * The protocol values an audit row stores: the relay formats the gateway
 * inspects. The server matches the protocol filter against them exactly, so the
 * filter offers these values rather than free text.
 */
export const PROMPT_AUDIT_PROTOCOLS = [
  'openai',
  'claude',
  'gemini',
  'openai_responses',
  'openai_responses_compaction',
  'openai_alpha_search',
  'openai_audio',
  'openai_image',
  'openai_realtime',
  'rerank',
  'embedding',
  'task',
  'mj_proxy',
] as const

// Protocol formats the shared usage-log map does not name. Kept local rather
// than added to protocol-conversion.ts: that map also decides whether a usage
// log reports a native protocol flow, so extending it would change unrelated
// log badges. Unmapped values fall through to the shared names, and finally to
// the raw format, which is what getProtocolName itself does.
const PROMPT_AUDIT_PROTOCOL_NAMES: Record<string, string> = {
  openai_responses: 'OpenAI Responses',
  // The shared map reads compaction as plain Responses, which would give two
  // filter options the same name.
  openai_responses_compaction: 'OpenAI Responses Compaction',
  openai_alpha_search: 'OpenAI Alpha Search',
  openai_audio: 'OpenAI Audio',
  openai_image: 'OpenAI Images',
  openai_realtime: 'OpenAI Realtime',
  rerank: 'Rerank',
  embedding: 'Embeddings',
  task: 'Async Task',
  mj_proxy: 'Midjourney',
}

/**
 * The label key of a stored protocol value, which callers render through t().
 * Brand names translate to themselves; generic ones such as Async Task do not.
 */
export function getPromptAuditProtocolName(protocol: string): string {
  if (!protocol) return ''
  return PROMPT_AUDIT_PROTOCOL_NAMES[protocol] ?? getProtocolName(protocol)
}
