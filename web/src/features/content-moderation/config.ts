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
  PromptAuditConfigUpdate,
  PromptAuditEndpoint,
  PromptAuditEndpointUpdate,
} from './types'

/**
 * Values mirror setting/prompt_audit_setting/config.go; keep both sides in step.
 * The thresholds come from the TypeSafe Guardrails cookbook "strict" policy.
 */
export const TYPESAFE_DEFAULT_MODEL = 'jev-latest'
export const TYPESAFE_BASE_URL = 'https://api.typesafe.ai'
export const MODERATION_DEFAULT_MODEL = 'omni-moderation-latest'
export const MODERATION_BASE_URL = 'https://api.openai.com/v1'
export const QWEN3GUARD_DEFAULT_MODEL = 'sileader/qwen3guard:0.6b'
export const TYPESAFE_MAX_INPUT_LIMIT = 16000
export const DEFAULT_BLOCK_THRESHOLD = 0.7
export const DEFAULT_REVIEW_THRESHOLD = 0.35
export const DEFAULT_PROBE_SEMANTIC_THRESHOLD = 0.85
export const CORPUS_DEFAULT_MEDIA_MAX_MB = 10
export const CORPUS_DEFAULT_PACK_MAX_MB = 256
export const CORPUS_DEFAULT_PACK_MAX_HOURS = 6
export const CORPUS_DEFAULT_MAX_LOCAL_GB = 3
export const CORPUS_DEFAULT_HOT_RETENTION_HOURS = 48
export const CORPUS_DEFAULT_DIR = '/data/prompt-audit-corpus'

/**
 * The four choices the audit model form offers. Purpose and protocol are two
 * server fields, but an operator picks one thing: a Qwen3Guard classifier, a
 * TypeSafe classifier, an OpenAI Moderation classifier, or the gray-area reviewer.
 */
export type PromptAuditNodeKind =
  | 'qwen3guard'
  | 'typesafe'
  | 'moderation'
  | 'review'

export function promptAuditNodeKind(
  endpoint: Pick<PromptAuditEndpoint, 'purpose' | 'protocol'>
): PromptAuditNodeKind {
  if (endpoint.purpose === 'review') return 'review'
  if (endpoint.protocol === 'typesafe') return 'typesafe'
  if (endpoint.protocol === 'moderation') return 'moderation'
  return 'qwen3guard'
}

/** A zero threshold means "use the protocol default", on both sides. */
export function promptAuditEndpointThresholds(
  endpoint: Pick<PromptAuditEndpoint, 'block_threshold' | 'review_threshold'>
): { block: number; review: number } {
  return {
    block:
      endpoint.block_threshold > 0
        ? endpoint.block_threshold
        : DEFAULT_BLOCK_THRESHOLD,
    review:
      endpoint.review_threshold > 0
        ? endpoint.review_threshold
        : DEFAULT_REVIEW_THRESHOLD,
  }
}

/**
 * The field changes one kind selection implies. Switching to TypeSafe or
 * Moderation fills their defaults the way the server would, so the form never
 * shows a mismatched default model or an empty base URL. A custom base URL the
 * operator typed is left alone; replacing a default goes through
 * promptAuditEndpointBaseURLUpdate so a saved token is still cleared when the
 * destination changes.
 */
export function promptAuditNodeKindUpdate(
  endpoint: PromptAuditEndpointDraft,
  kind: PromptAuditNodeKind
): Partial<PromptAuditEndpointDraft> {
  if (kind === 'review') {
    return { purpose: 'review' }
  }
  const trimmedModel = endpoint.model.trim()
  const trimmedURL = endpoint.base_url.trim()
  if (kind === 'qwen3guard') {
    const update: Partial<PromptAuditEndpointDraft> = {
      purpose: 'classify',
      protocol: 'qwen3guard',
    }
    if (
      trimmedModel === '' ||
      trimmedModel === TYPESAFE_DEFAULT_MODEL ||
      trimmedModel === MODERATION_DEFAULT_MODEL
    ) {
      update.model = QWEN3GUARD_DEFAULT_MODEL
    }
    return update
  }
  if (kind === 'moderation') {
    const update: Partial<PromptAuditEndpointDraft> = {
      purpose: 'classify',
      protocol: 'moderation',
      block_threshold: 0,
      review_threshold: 0,
    }
    if (
      trimmedModel === '' ||
      trimmedModel === QWEN3GUARD_DEFAULT_MODEL ||
      trimmedModel === TYPESAFE_DEFAULT_MODEL
    ) {
      update.model = MODERATION_DEFAULT_MODEL
    }
    if (trimmedURL === '' || trimmedURL === TYPESAFE_BASE_URL) {
      Object.assign(
        update,
        promptAuditEndpointBaseURLUpdate(endpoint, MODERATION_BASE_URL)
      )
    }
    return update
  }
  const thresholds = promptAuditEndpointThresholds(endpoint)
  const update: Partial<PromptAuditEndpointDraft> = {
    purpose: 'classify',
    protocol: 'typesafe',
    block_threshold: thresholds.block,
    review_threshold: thresholds.review,
  }
  if (
    trimmedModel === '' ||
    trimmedModel === QWEN3GUARD_DEFAULT_MODEL ||
    trimmedModel === MODERATION_DEFAULT_MODEL
  ) {
    update.model = TYPESAFE_DEFAULT_MODEL
  }
  if (trimmedURL === '' || trimmedURL === MODERATION_BASE_URL) {
    Object.assign(
      update,
      promptAuditEndpointBaseURLUpdate(endpoint, TYPESAFE_BASE_URL)
    )
  }
  return update
}

export type PromptAuditEndpointDraft = PromptAuditEndpoint & {
  client_key: string
  original_id: string
  original_base_url: string
  token: string
  token_changed: boolean
}

export function promptAuditEndpointDrafts(
  endpoints: PromptAuditEndpoint[]
): PromptAuditEndpointDraft[] {
  return endpoints.map((endpoint) => ({
    ...endpoint,
    client_key: endpoint.id,
    original_id: endpoint.id,
    original_base_url: endpoint.base_url,
    token: '',
    token_changed: false,
  }))
}

export function promptAuditEndpointBaseURLUpdate(
  endpoint: PromptAuditEndpointDraft,
  baseURL: string
): Partial<PromptAuditEndpointDraft> {
  const update: Partial<PromptAuditEndpointDraft> = { base_url: baseURL }
  const normalize = (value: string) => value.trim().replace(/\/+$/, '')
  if (
    endpoint.has_token &&
    !endpoint.token_changed &&
    normalize(baseURL) !== normalize(endpoint.original_base_url)
  ) {
    update.token = ''
    update.token_changed = true
  }
  return update
}

export function promptAuditEndpointUpdate(
  endpoint: PromptAuditEndpointDraft
): PromptAuditEndpointUpdate {
  const update: PromptAuditEndpointUpdate = {
    id: endpoint.id.trim(),
    name: endpoint.name.trim(),
    base_url: endpoint.base_url.trim(),
    model: endpoint.model.trim(),
    timeout_ms: endpoint.timeout_ms,
    input_limit: endpoint.input_limit,
    concurrency: endpoint.concurrency,
    enabled: endpoint.enabled,
    purpose: endpoint.purpose,
    protocol: endpoint.protocol,
    directions: [...endpoint.directions],
    block_threshold: endpoint.block_threshold,
    review_threshold: endpoint.review_threshold,
  }
  if (endpoint.original_id) update.original_id = endpoint.original_id
  if (endpoint.token_changed) update.token = endpoint.token
  return update
}

const BYTES_PER_MB = 1024 * 1024

// Display helpers for the two byte-valued output limits: the settings UI edits
// them in whole megabytes. Both clamp at 1 MB so a persisted value always
// satisfies the numeric ranges enforced in validatePromptAuditConfig() below.
export function bytesToMB(bytes: number): number {
  return Math.max(1, Math.round(bytes / BYTES_PER_MB))
}

export function mbToBytes(mb: number): number {
  return Math.max(BYTES_PER_MB, Math.round(mb * BYTES_PER_MB))
}

/**
 * The retention limit on the whole request, in characters. These mirror
 * DefaultFullPromptMaxRunes, MinFullPromptMaxRunes and the unlimited sentinel in
 * setting/prompt_audit_setting/config.go; keep both sides in step.
 */
export const FULL_PROMPT_DEFAULT_RUNES = 65536
export const FULL_PROMPT_MIN_RUNES = 1024
export const FULL_PROMPT_MAX_RUNES = 1048576
/** Keeping the entire request. The backend reads 0 as "no truncation". */
export const FULL_PROMPT_NO_LIMIT = 0

export function validatePromptAuditConfig(
  config: PromptAuditConfigUpdate
): string | null {
  if (
    config.mode !== 'off' &&
    !config.endpoints.some(
      (model) =>
        model.enabled &&
        model.purpose === 'classify' &&
        model.directions.includes('input')
    )
  ) {
    return 'At least one enabled audit node is required.'
  }
  if (
    config.output_mode !== 'off' &&
    !config.endpoints.some(
      (model) =>
        model.enabled &&
        model.purpose === 'classify' &&
        model.directions.includes('output')
    )
  ) {
    return 'At least one enabled output audit node is required.'
  }
  if (
    !config.all_groups &&
    config.groups.length === 0 &&
    (config.mode !== 'off' || config.output_mode !== 'off')
  ) {
    return 'Select at least one group or enable all groups.'
  }
  if (
    config.review_enabled &&
    !config.endpoints.some(
      (model) => model.enabled && model.purpose === 'review'
    )
  ) {
    return 'At least one enabled gray-area reviewer node is required.'
  }
  if (
    config.probe_semantic_enabled &&
    !config.endpoints.some(
      (model) =>
        model.enabled &&
        model.protocol === 'typesafe' &&
        model.purpose === 'classify'
    )
  ) {
    return 'Semantic probe detection requires an enabled TypeSafe classification node.'
  }
  if (
    config.probe_semantic_threshold !== undefined &&
    (!(config.probe_semantic_threshold > 0) ||
      config.probe_semantic_threshold > 1)
  ) {
    return 'The semantic probe threshold must be greater than 0 and at most 1.'
  }
  const numericRanges: Array<[number, number, number]> = [
    [config.total_timeout_ms, 100, 120000],
    [config.chunk_overlap, 0, 512],
    [config.chunk_concurrency, 1, 16],
    [config.cache_ttl_seconds, 0, 86400],
    [config.worker_count, 1, 64],
    [config.max_attempts, 1, 4],
    [config.retention_days, 0, 3650],
    [config.global_concurrency, 1, 1024],
    [config.endpoint_concurrency, 1, 256],
    [config.output_max_bytes, 1024, 64 * 1024 * 1024],
    [config.output_memory_bytes, 1024, config.output_max_bytes],
    [config.corpus_media_max_mb ?? CORPUS_DEFAULT_MEDIA_MAX_MB, 1, 64],
    [config.corpus_pack_max_mb ?? CORPUS_DEFAULT_PACK_MAX_MB, 1, 4096],
    [config.corpus_pack_max_hours ?? CORPUS_DEFAULT_PACK_MAX_HOURS, 1, 168],
    [config.corpus_max_local_gb ?? CORPUS_DEFAULT_MAX_LOCAL_GB, 1, 1024],
    [
      config.corpus_hot_retention_hours ?? CORPUS_DEFAULT_HOT_RETENTION_HOURS,
      1,
      8760,
    ],
  ]
  if (
    numericRanges.some(
      ([value, minimum, maximum]) =>
        !Number.isInteger(value) || value < minimum || value > maximum
    )
  ) {
    return 'Numeric settings must be whole numbers within the displayed ranges.'
  }
  const corpusDirectory = config.corpus_dir?.trim()
  if (
    corpusDirectory &&
    (!corpusDirectory.startsWith('/') ||
      corpusDirectory === '/' ||
      corpusDirectory.includes('\0'))
  ) {
    return 'Corpus directory must be an absolute local path other than the filesystem root.'
  }
  // 0 is the explicit "keep the whole request" choice, so it is valid on its own
  // rather than part of a range. Anything between it and the floor is a typo that
  // would drop nearly all of the stored text. The number field turns a cleared
  // input into 0, which is why the unlimited mode is a separate switch instead of
  // being the value 0 typed into that field.
  if (
    config.full_prompt_max_runes !== undefined &&
    !(
      config.full_prompt_max_runes === FULL_PROMPT_NO_LIMIT ||
      (config.full_prompt_max_runes >= FULL_PROMPT_MIN_RUNES &&
        config.full_prompt_max_runes <= FULL_PROMPT_MAX_RUNES)
    )
  ) {
    return 'The stored prompt limit must be 0 or at least 1024 characters.'
  }
  const ids = new Set<string>()
  let minimumInputLimit = Number.POSITIVE_INFINITY
  for (const endpoint of config.endpoints) {
    // Empty IDs are generated server-side from the model name; only
    // duplicates among explicitly provided IDs matter here.
    if (endpoint.id) {
      if (ids.has(endpoint.id)) {
        return 'Audit model IDs must be unique.'
      }
      ids.add(endpoint.id)
    }
    if (!endpoint.model) return 'Audit node models are required.'
    if (endpoint.purpose !== 'classify' && endpoint.purpose !== 'review') {
      return 'Select a valid audit node purpose.'
    }
    if (
      endpoint.protocol !== 'qwen3guard' &&
      endpoint.protocol !== 'typesafe' &&
      endpoint.protocol !== 'moderation'
    ) {
      return 'Select a valid audit node protocol.'
    }
    // A TypeSafe node answers probabilities per question and never returns a
    // review verdict, so it can only classify. The server refuses the pair too.
    if (endpoint.protocol === 'typesafe' && endpoint.purpose !== 'classify') {
      return 'TypeSafe nodes must be classification nodes.'
    }
    if (endpoint.protocol === 'moderation' && endpoint.purpose !== 'classify') {
      return 'Moderation nodes must be classification nodes.'
    }
    if (endpoint.protocol === 'typesafe') {
      const thresholds = promptAuditEndpointThresholds(endpoint)
      if (
        !(thresholds.review > 0) ||
        thresholds.review > thresholds.block ||
        thresholds.block > 1
      ) {
        return 'TypeSafe thresholds must satisfy 0 < review <= block <= 1.'
      }
      if (endpoint.input_limit > TYPESAFE_MAX_INPUT_LIMIT) {
        return 'TypeSafe node input limits must not exceed 16000 characters.'
      }
    }
    if (endpoint.protocol === 'moderation') {
      const review = endpoint.review_threshold
      const block = endpoint.block_threshold
      if (
        (review !== 0 || block !== 0) &&
        (!(review > 0) || review > block || block > 1)
      ) {
        return 'Moderation thresholds must both be 0 or satisfy 0 < review <= block <= 1.'
      }
    }
    if (endpoint.purpose === 'classify' && endpoint.directions.length === 0) {
      return 'Select at least one audit direction for every classification node.'
    }
    if (
      !Number.isInteger(endpoint.timeout_ms) ||
      endpoint.timeout_ms < 100 ||
      endpoint.timeout_ms > 120000 ||
      !Number.isInteger(endpoint.input_limit) ||
      endpoint.input_limit < 256 ||
      endpoint.input_limit > 1048576 ||
      !Number.isInteger(endpoint.concurrency) ||
      endpoint.concurrency < 1 ||
      endpoint.concurrency > 256
    ) {
      return 'Audit node numeric values must be whole numbers within the displayed ranges.'
    }
    try {
      const url = new URL(endpoint.base_url)
      if (
        (url.protocol !== 'http:' && url.protocol !== 'https:') ||
        url.username ||
        url.password ||
        url.search ||
        url.hash
      ) {
        return 'Audit node URLs must be HTTP(S) URLs without credentials, query strings, or fragments.'
      }
    } catch {
      return 'Audit node URLs must be valid absolute HTTP(S) URLs.'
    }
    if (endpoint.enabled && endpoint.purpose === 'classify') {
      minimumInputLimit = Math.min(minimumInputLimit, endpoint.input_limit)
    }
  }
  if (config.chunk_overlap >= minimumInputLimit) {
    return 'Chunk overlap must be smaller than every enabled node input limit.'
  }
  return null
}
