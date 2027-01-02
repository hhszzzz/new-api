import type { TFunction } from 'i18next'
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
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import {
  BILLING_PRICING_VARS,
  localizedTierLabel,
} from '@/features/pricing/lib/billing-expr'
import { compileBillingExpression } from '@/features/pricing/lib/billing-expression/parser'
import {
  getCachePriceLabels,
  getCachePricingMode,
} from '@/features/pricing/lib/cache-pricing'
import { formatBillingCurrencyFromUSD } from '@/lib/currency'
import { formatLogQuota } from '@/lib/format'

import type { UsageLog } from '../../data/schema'
import {
  decodeBillingExprB64,
  formatClockMultiplier,
  getTieredBillingSummary,
  getTieredClockMultiplier,
  hasAnyCacheTokens,
  uncachedInputTokens,
} from '../../lib/format'
import { isPerCallBilling } from '../../lib/utils'
import { USAGE_BILLING_PATH, type LogOtherData } from '../../types'
import { DetailRow, DetailSection } from './log-detail-layout'

function formatRatio(ratio: number | undefined): string {
  if (ratio == null) return '-'
  return ratio.toFixed(4)
}

function getUsageBillingPathLabel(
  t: TFunction,
  adminInfo: LogOtherData['admin_info']
): string {
  switch (adminInfo?.usage_billing_path) {
    case USAGE_BILLING_PATH.LOCAL:
      return t('Local Billing')
    case USAGE_BILLING_PATH.OPENAI:
      return t('Upstream Response (billing-usage-openai)')
    case USAGE_BILLING_PATH.OPENAI_ESTIMATED:
      return t('Upstream Response (billing-usage-openai-estimated)')
    case USAGE_BILLING_PATH.ANTHROPIC:
      return t('Upstream Response (billing-usage-anthropic)')
    case USAGE_BILLING_PATH.ANTHROPIC_ESTIMATED:
      return t('Upstream Response (billing-usage-anthropic-estimated)')
    case USAGE_BILLING_PATH.GEMINI:
      return t('Upstream Response (billing-usage-gemini)')
    case USAGE_BILLING_PATH.GEMINI_ESTIMATED:
      return t('Upstream Response (billing-usage-gemini-estimated)')
    case USAGE_BILLING_PATH.UPSTREAM:
      return t('Upstream Response')
    default:
      return adminInfo?.local_count_tokens
        ? t('Local Billing')
        : t('Upstream Response')
  }
}

export function BillingBreakdown(props: {
  log: UsageLog
  other: LogOtherData
  isAdmin: boolean
}) {
  const { t } = useTranslation()
  const { log, other, isAdmin } = props
  const isPerCall = isPerCallBilling(other.model_price)
  const isClaude = other.claude === true
  // OpenAI 12-hour cache writes have their own price, listed like Claude's.
  const hasCacheWrite12h = (other.cache_creation_tokens_12h || 0) > 0
  const isTieredExpr = other.billing_mode === 'tiered_expr'
  const tieredSummary = getTieredBillingSummary(other, log.model_name)
  const clockMultiplier = getTieredClockMultiplier(
    other,
    tieredSummary?.priceEntries.map((entry) => entry.field)
  )

  const rows: Array<{ label: string; value: string }> = []
  const priceOpts = { digitsLarge: 4, digitsSmall: 6, abbreviate: false }
  const fmtPrice = (usd: number) => formatBillingCurrencyFromUSD(usd, priceOpts)
  const baseInputUSD = other.model_ratio != null ? other.model_ratio * 2.0 : 0

  if (isTieredExpr) {
    rows.push({
      label: t('Billing Mode'),
      value: t('Per-token dynamic billing'),
    })
    if (tieredSummary) {
      for (const entry of tieredSummary.priceEntries) {
        rows.push({
          label: t(entry.shortLabel),
          value: `${fmtPrice(entry.price)}/${entry.unit ? t(entry.unit) : 'M'}`,
        })
      }
    }
    // The prices above are the matched tier's own, so state the clock markup
    // they were billed at separately rather than folding it into them.
    if (clockMultiplier) {
      rows.push({
        label: t('{{tier}} multiplier', {
          tier: localizedTierLabel(clockMultiplier.label, t),
        }),
        value: formatClockMultiplier(clockMultiplier.entries, t),
      })
    }
  } else if (isPerCall) {
    rows.push({ label: t('Billing Mode'), value: t('Per-call') })
    if (other.model_price != null) {
      rows.push({
        label: t('Model Price'),
        value: fmtPrice(other.model_price),
      })
    }
  } else {
    rows.push({ label: t('Billing Mode'), value: t('Per-token') })
    if (other.model_ratio != null) {
      rows.push({
        label: t('Input'),
        value: `${fmtPrice(baseInputUSD)}/M`,
      })
    }
    if (other.completion_ratio != null && other.model_ratio != null) {
      rows.push({
        label: t('Output'),
        value: `${fmtPrice(baseInputUSD * other.completion_ratio)}/M`,
      })
    }
  }

  const userGR = other.user_group_ratio
  const isUserGR = userGR != null && Number.isFinite(userGR) && userGR !== -1
  const effectiveGR = isUserGR ? userGR : other.group_ratio
  if (effectiveGR != null && Number.isFinite(effectiveGR)) {
    rows.push({
      label: isUserGR ? t('User Exclusive Ratio') : t('Group Ratio'),
      value: `${formatRatio(effectiveGR)}x`,
    })
  }

  if (
    !isTieredExpr &&
    (isClaude || hasCacheWrite12h) &&
    hasAnyCacheTokens(other)
  ) {
    if (other.cache_ratio != null && other.cache_ratio !== 1) {
      rows.push({
        label: t('Cache Read'),
        value: `${fmtPrice(baseInputUSD * other.cache_ratio)}/M`,
      })
    }
    if (
      other.cache_creation_ratio != null &&
      other.cache_creation_ratio !== 1
    ) {
      rows.push({
        label: hasCacheWrite12h ? t('Cache Write (30m)') : t('Cache Write'),
        value: `${fmtPrice(baseInputUSD * other.cache_creation_ratio)}/M`,
      })
    }
    if (
      other.cache_creation_ratio_5m != null &&
      other.cache_creation_ratio_5m !== 0
    ) {
      rows.push({
        label: t('Cache Write (5m)'),
        value: `${fmtPrice(baseInputUSD * other.cache_creation_ratio_5m)}/M`,
      })
    }
    if (
      other.cache_creation_ratio_1h != null &&
      other.cache_creation_ratio_1h !== 0
    ) {
      rows.push({
        label: t('Cache Write (1h)'),
        value: `${fmtPrice(baseInputUSD * other.cache_creation_ratio_1h)}/M`,
      })
    }
    if (
      other.cache_creation_ratio_12h != null &&
      other.cache_creation_ratio_12h !== 0
    ) {
      rows.push({
        label: t('Cache Write (12h)'),
        value: `${fmtPrice(baseInputUSD * other.cache_creation_ratio_12h)}/M`,
      })
    }
  }

  if (!isTieredExpr) {
    if (other.audio_ratio != null && other.audio_ratio !== 1) {
      rows.push({
        label: t('Audio input'),
        value: `${fmtPrice(baseInputUSD * other.audio_ratio)}/M`,
      })
    }

    if (
      other.audio_completion_ratio != null &&
      other.audio_completion_ratio !== 1
    ) {
      rows.push({
        label: t('Audio output'),
        value: `${fmtPrice(baseInputUSD * other.audio_completion_ratio)}/M`,
      })
    }

    if (other.image_ratio != null && other.image_ratio !== 1) {
      rows.push({
        label: t('Image input'),
        value: `${fmtPrice(baseInputUSD * other.image_ratio)}/M`,
      })
    }
  }

  if (other.web_search && other.web_search_call_count) {
    rows.push({
      label: t('Web Search'),
      value: `${other.web_search_call_count}x${other.web_search_price ? ` (${fmtPrice(other.web_search_price)})` : ''}`,
    })
  }

  if (other.file_search && other.file_search_call_count) {
    rows.push({
      label: t('File Search'),
      value: `${other.file_search_call_count}x${other.file_search_price ? ` (${fmtPrice(other.file_search_price)})` : ''}`,
    })
  }

  if (other.image_generation_call && other.image_generation_call_price) {
    rows.push({
      label: t('Image Generation'),
      value: fmtPrice(other.image_generation_call_price),
    })
  }

  if (other.audio_input_seperate_price && other.audio_input_price) {
    rows.push({
      label: t('Audio Input Price'),
      value: fmtPrice(other.audio_input_price),
    })
  }

  if (isAdmin && other.admin_info) {
    const admin = other.admin_info
    if (admin.task_price_source) {
      const sources = {
        plugin: admin.task_plugin?.name || t('Task Plugin'),
        model: t('Shared price'),
        per_call: t('Per request'),
        ratio: t('Ratio'),
      }
      rows.push({
        label: t('Price source'),
        value: [sources[admin.task_price_source], admin.task_price_model]
          .filter(Boolean)
          .join(' · '),
      })
    }
    if (other.is_task && admin.task_plugin) {
      rows.push({ label: t('Usage source'), value: t('Task Plugin') })
    } else if (!other.is_task || admin.usage_billing_path) {
      rows.push({
        label: t('Usage source'),
        value: getUsageBillingPathLabel(t, admin),
      })
    }
  }

  const usageFacts =
    other.usage_facts != null &&
    typeof other.usage_facts === 'object' &&
    !Array.isArray(other.usage_facts)
      ? Object.entries(other.usage_facts)
      : []
  const requestRules = Array.isArray(other.request_rules)
    ? other.request_rules
    : []
  const requestRuleOccurrences = new Map<string, number>()
  const requestRuleRows = requestRules.map((rule) => {
    const baseKey = `${rule.cond}-${rule.multiplier}-${rule.matched}`
    const occurrence = requestRuleOccurrences.get(baseKey) ?? 0
    requestRuleOccurrences.set(baseKey, occurrence + 1)
    return { key: `${baseKey}-${occurrence}`, rule }
  })

  return (
    <DetailSection label={t('Billing Details')}>
      {rows.map((row) => (
        <DetailRow key={row.label} label={row.label} value={row.value} mono />
      ))}
      {usageFacts.length > 0 && (
        <>
          <Label className='text-xs font-semibold'>
            {t('Usage parameters')}
          </Label>
          {usageFacts.map(([key, value]) => (
            <DetailRow
              key={`usage-fact-${key}`}
              label={key}
              value={String(value)}
              mono
            />
          ))}
        </>
      )}
      {requestRules.length > 0 && (
        <div
          role='group'
          aria-label={t('Conditional multipliers')}
          className='space-y-1.5'
        >
          <Label className='text-xs font-semibold'>
            {t('Conditional multipliers')}
          </Label>
          {requestRuleRows.map(({ key, rule }) => (
            <DetailRow
              key={key}
              label={rule.cond}
              value={`${rule.multiplier}x${rule.matched ? ` · ${t('Matched')}` : ''}`}
              mono
            />
          ))}
        </div>
      )}
      <DetailRow
        label={t('Total Cost')}
        value={formatLogQuota(log.quota)}
        mono
      />
    </DetailSection>
  )
}

export function TokenBreakdown(props: { log: UsageLog; other: LogOtherData }) {
  const { t } = useTranslation()
  const { log, other } = props

  const promptTokens = log.prompt_tokens || 0
  const completionTokens = log.completion_tokens || 0
  const cacheRead = other.cache_tokens || 0
  const cacheWrite = other.cache_creation_tokens || 0
  const cacheWrite5m = other.cache_creation_tokens_5m || 0
  const cacheWrite1h = other.cache_creation_tokens_1h || 0
  const cacheWrite12h = other.cache_creation_tokens_12h || 0
  // cache_creation_tokens counts OpenAI 30-minute and 12-hour writes together.
  const cacheWrite30m =
    cacheWrite12h > 0 ? Math.max(cacheWrite - cacheWrite12h, 0) : 0
  const hasTokens = promptTokens > 0 || completionTokens > 0

  if (!hasTokens) return null

  const compiled = compileBillingExpression(
    decodeBillingExprB64(other.expr_b64)
  )
  const cacheMode = getCachePricingMode(
    compiled.status === 'ready' ? compiled.variables : [],
    log.model_name
  )

  const rows: Array<{ label: string; value: string }> = []

  // Providers report prompt tokens either including the cache (OpenAI) or
  // excluding it (Anthropic). Show the part that actually missed the cache so
  // the input row never reads as if it contained the cache rows below it.
  const inputTokens = uncachedInputTokens(
    promptTokens,
    cacheRead,
    cacheWrite > 0 ? cacheWrite : cacheWrite5m + cacheWrite1h
  )

  rows.push({ label: t('Input Tokens'), value: inputTokens.toLocaleString() })
  rows.push({
    label: t('Output Tokens'),
    value: completionTokens.toLocaleString(),
  })

  if (cacheRead > 0) {
    rows.push({
      label: t('Cache Read'),
      value: cacheRead.toLocaleString(),
    })
  }

  if (other.image_cache_tokens !== undefined) {
    rows.push({
      label: t('Image Cache'),
      value: other.image_cache_tokens.toLocaleString(),
    })
  }

  if (
    cacheWrite > 0 &&
    cacheWrite5m === 0 &&
    cacheWrite1h === 0 &&
    cacheWrite12h === 0
  ) {
    rows.push({
      label: t('Cache Write'),
      value: cacheWrite.toLocaleString(),
    })
  }

  if (cacheWrite5m > 0) {
    rows.push({
      label: t('Cache Write (5m)'),
      value: cacheWrite5m.toLocaleString(),
    })
  }

  if (cacheWrite1h > 0) {
    rows.push({
      label: t('Cache Write (1h)'),
      value: cacheWrite1h.toLocaleString(),
    })
  }

  if (cacheWrite30m > 0) {
    rows.push({
      label: t('Cache Write (30m)'),
      value: cacheWrite30m.toLocaleString(),
    })
  }

  if (cacheWrite12h > 0) {
    rows.push({
      label: t('Cache Write (12h)'),
      value: cacheWrite12h.toLocaleString(),
    })
  }

  if (other.image && other.image_output) {
    rows.push({
      label: t('Image Tokens'),
      value: other.image_output.toLocaleString(),
    })
  }

  return (
    <DetailSection label={t('Token Breakdown')}>
      {rows.map((row) => (
        <DetailRow key={row.label} label={row.label} value={row.value} mono />
      ))}
      {other.billing_tokens && (
        <div
          role='group'
          aria-label={t('Billable token breakdown')}
          className='space-y-2'
        >
          <Label className='text-xs font-semibold'>
            {t('Billable token breakdown')}
          </Label>
          {BILLING_PRICING_VARS.map((variable) => {
            const count = other.billing_tokens?.[variable.key]
            if (count === undefined || !Number.isFinite(count)) return null
            return (
              <DetailRow
                key={variable.key}
                label={t(getCachePriceLabels(variable, cacheMode).shortLabel)}
                value={count.toLocaleString()}
                mono
              />
            )
          })}
        </div>
      )}
    </DetailSection>
  )
}
