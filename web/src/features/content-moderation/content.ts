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
import { PROMPT_AUDIT_SCOPES } from './scopes'
import type { PromptAuditEvent, PromptAuditScope } from './types'

export type PromptAuditPayloadSource = {
  /** Stable identity of the tab that reads this source. */
  key: string
  scope?: PromptAuditScope
  /** The generated output of an output-direction record. */
  output?: boolean
  /** The blocks of this source, in wire order. */
  blocks: string[]
}

/**
 * The sources the audit submitted, one entry per source. A source is inspected as
 * whichever content blocks the client sent, so an agent resending its transcript
 * yields several blocks of the same source — reading each block as its own entry
 * made the detail sheet show one tab per block, all carrying the same name. The
 * blocks are kept apart so the sheet can mark where one ends and the next begins.
 */
export function promptAuditPayloadSources(
  payload?: string
): PromptAuditPayloadSource[] {
  const sources = new Map<string, PromptAuditPayloadSource>()
  for (const block of promptAuditPayloadBlocks(payload)) {
    // A block whose scope is not one of the known sources gets a reading of its
    // own; the sheet names it without pretending to know where it came from.
    const key = block.output ? 'output' : (block.scope ?? 'unknown')
    const source = sources.get(key)
    if (source) {
      source.blocks.push(block.text)
      continue
    }
    sources.set(key, {
      key,
      scope: block.scope,
      output: block.output,
      blocks: [block.text],
    })
  }
  return [...sources.values()]
}

export function promptAuditBodyText(event?: PromptAuditEvent): string {
  if (!event) return ''
  if (event.direction !== 'output') return event.full_prompt ?? ''
  if (event.content_state && typeof event.full_prompt === 'string') {
    return event.full_prompt
  }
  const output = promptAuditPayloadSources(event.scan_payload).find(
    (source) => source.output
  )
  if (output) return output.blocks.join('\n\n')
  return event.content_state && !event.legacy_content
    ? (event.full_prompt ?? '')
    : ''
}

export function downloadPromptAuditBody(event: PromptAuditEvent): void {
  const blob = new Blob([promptAuditBodyText(event)], {
    type: 'text/plain;charset=utf-8',
  })
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = `prompt-audit-${event.id}-${event.direction}.txt`
  link.click()
  URL.revokeObjectURL(url)
}

/** The content blocks the stored payload carries, in wire order. */
function promptAuditPayloadBlocks(
  payload?: string
): { scope?: PromptAuditScope; output?: boolean; text: string }[] {
  if (!payload) return []
  try {
    const parsed: unknown = JSON.parse(payload)
    if (!parsed || typeof parsed !== 'object') return [{ text: payload }]
    const envelope = parsed as Record<string, unknown>
    const blocks: {
      scope?: PromptAuditScope
      output?: boolean
      text: string
    }[] = []
    if (Array.isArray(envelope.segments)) {
      for (const segment of envelope.segments) {
        if (!segment || typeof segment !== 'object') continue
        const part = segment as Record<string, unknown>
        if (typeof part.text !== 'string') continue
        const scope = PROMPT_AUDIT_SCOPES.find((scope) => scope === part.scope)
        blocks.push({ scope, text: part.text })
      }
    }
    // The generated output is its own source, after the input it answers. It
    // is never dressed as conversation history: an output record's whole
    // point is the reply, and the reply was not part of the request.
    if (typeof envelope.output === 'string' && envelope.output !== '') {
      blocks.push({ output: true, text: envelope.output })
    }
    if (blocks.length === 0 && envelope.version !== 1) {
      return [{ text: payload }]
    }
    return blocks
  } catch {
    return [{ text: payload }]
  }
}
