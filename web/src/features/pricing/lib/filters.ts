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
import { STATUS_PRIORITY } from '@/features/performance-metrics/lib/model-status'
import type { ModelStatusModel } from '@/features/performance-metrics/status-types'

import {
  SORT_OPTIONS,
  MODEL_ORDER_SORTS,
  FILTER_ALL,
  QUOTA_TYPES,
  QUOTA_TYPE_VALUES,
  ENDPOINT_TYPES,
  type QuotaTypeOption,
  type SortOption,
} from '../constants'
import type { ModelOrder, PricingModel } from '../types'
import { compileBillingExpression } from './billing-expression/parser'
import { visitExpression } from './billing-expression/types'
import {
  getCardExamplePrice,
  getDynamicPricingSummary,
  hasProviderGroups,
  hasTaskUsageSchema,
  isUnconfiguredTaskUsageModel,
} from './dynamic-price'
import { getDisplayGroupRatio, isTokenBasedModel } from './model-helpers'
import { withBasePricing } from './plugin-pricing'
import { calculateTokenPrice } from './price'

// ----------------------------------------------------------------------------
// Filter Utilities
// ----------------------------------------------------------------------------

/**
 * Filter models by search query
 */
export function filterBySearch(
  models: PricingModel[],
  query: string
): PricingModel[] {
  if (!query) return models

  const lowerQuery = query.toLowerCase()
  return models.filter(
    (m) =>
      m.model_name?.toLowerCase().includes(lowerQuery) ||
      m.description?.toLowerCase().includes(lowerQuery) ||
      m.tags?.toLowerCase().includes(lowerQuery) ||
      m.vendor_name?.toLowerCase().includes(lowerQuery)
  )
}

/**
 * Filter models by vendor
 */
export function filterByVendor(
  models: PricingModel[],
  vendor: string
): PricingModel[] {
  if (vendor === FILTER_ALL) return models
  return models.filter((m) => m.vendor_name === vendor)
}

/**
 * Filter models by group
 */
export function filterByGroup(
  models: PricingModel[],
  group: string
): PricingModel[] {
  if (group === FILTER_ALL) return models
  return models.filter((m) => m.enable_groups?.includes(group))
}

/** Pricing category of the active configuration, shared by filters and counts. */
export function getModelQuotaType(
  listedModel: PricingModel,
  selectedGroup?: string
): Exclude<QuotaTypeOption, 'all'> | undefined {
  const model = withBasePricing(listedModel, selectedGroup)
  // Task-usage models retain their own category.
  if (model.price_unavailable || hasTaskUsageSchema(model)) {
    return QUOTA_TYPES.TASK
  }

  if (model.billing_mode === 'tiered_expr' && model.billing_expr) {
    const compiled = compileBillingExpression(model.billing_expr)
    if (compiled.status === 'ready') {
      let fixedTiers = 0
      let tokenTiers = 0
      visitExpression(compiled.ast, (node) => {
        if (node.kind !== 'call' || node.name !== 'tier') return
        const price = node.args[1]
        if (price.kind === 'call' && price.name === 'fixed') fixedTiers++
        else tokenTiers++
      })
      if (fixedTiers > 0 && tokenTiers === 0) return QUOTA_TYPES.REQUEST
      if (fixedTiers === 0 && tokenTiers > 1) return QUOTA_TYPES.DYNAMIC
      if (tokenTiers > 0) return QUOTA_TYPES.TOKEN
      if (!compiled.functions.has('fixed')) return QUOTA_TYPES.TOKEN
      return QUOTA_TYPES.REQUEST
    }
  }

  // Preserve legacy classification when the expression cannot be parsed.
  if (model.quota_type === QUOTA_TYPE_VALUES.TOKEN) return QUOTA_TYPES.TOKEN
  if (model.quota_type === QUOTA_TYPE_VALUES.REQUEST) {
    return QUOTA_TYPES.REQUEST
  }
  return undefined
}

/**
 * Filter models by quota type. Every model lands in exactly one bucket: the
 * bucket names are the billing badges, so a filtered list never disagrees
 * with the badge shown on each row.
 */
export function filterByQuotaType(
  models: PricingModel[],
  quotaType: string,
  selectedGroup?: string
): PricingModel[] {
  if (quotaType === QUOTA_TYPES.ALL) return models
  return models.filter(
    (model) => getModelQuotaType(model, selectedGroup) === quotaType
  )
}

/**
 * Filter models by endpoint type
 */
export function filterByEndpointType(
  models: PricingModel[],
  endpointType: string
): PricingModel[] {
  if (endpointType === ENDPOINT_TYPES.ALL) return models
  return models.filter((m) =>
    m.supported_endpoint_types?.includes(endpointType)
  )
}

export function filterModelsByStatus(
  models: PricingModel[],
  statuses: ReadonlyMap<string, ModelStatusModel> | undefined,
  health: string,
  sortBy: string
): PricingModel[] {
  if (!statuses) return models
  const filtered =
    health === FILTER_ALL
      ? models
      : models.filter(
          (model) => statuses.get(model.model_name)?.status === health
        )
  if (sortBy !== SORT_OPTIONS.STATUS) return filtered
  return [...filtered].sort((left, right) => {
    const leftStatus = statuses.get(left.model_name)?.status
    const rightStatus = statuses.get(right.model_name)?.status
    return (
      (leftStatus ? STATUS_PRIORITY[leftStatus] : 4) -
        (rightStatus ? STATUS_PRIORITY[rightStatus] : 4) ||
      left.model_name.localeCompare(right.model_name)
    )
  })
}

type SortPriceKind = 'input' | 'output' | 'request' | 'price'

const PRICE_SORTS: Partial<
  Record<SortOption, { kind: SortPriceKind; dir: 1 | -1 }>
> = {
  [SORT_OPTIONS.PRICE_LOW]: { kind: 'price', dir: 1 },
  [SORT_OPTIONS.PRICE_HIGH]: { kind: 'price', dir: -1 },
  [SORT_OPTIONS.INPUT_PRICE_LOW]: { kind: 'input', dir: 1 },
  [SORT_OPTIONS.INPUT_PRICE_HIGH]: { kind: 'input', dir: -1 },
  [SORT_OPTIONS.OUTPUT_PRICE_LOW]: { kind: 'output', dir: 1 },
  [SORT_OPTIONS.OUTPUT_PRICE_HIGH]: { kind: 'output', dir: -1 },
  [SORT_OPTIONS.REQUEST_PRICE_LOW]: { kind: 'request', dir: 1 },
  [SORT_OPTIONS.REQUEST_PRICE_HIGH]: { kind: 'request', dir: -1 },
}

/**
 * USD price shown on the model card: input/output per 1M tokens, request
 * per call (task models use their first usage example). Undefined when the
 * model has no price of that kind.
 */
function getSortPrice(
  listedModel: PricingModel,
  kind: SortPriceKind,
  selectedGroup?: string
): number | undefined {
  const model = withBasePricing(listedModel, selectedGroup)
  if (model.price_unavailable) return undefined
  const allGroups = !selectedGroup || selectedGroup === FILTER_ALL
  const useProviderGroups = allGroups && hasProviderGroups(model)
  // Provider summaries already include each provider's ratio. A selected
  // group has the same multiplier for all models, so keep its base ordering.
  const ratio =
    allGroups && !useProviderGroups ? getDisplayGroupRatio(model) : 1
  const options = { tokenUnit: 'M' as const, useProviderGroups }
  if (kind === 'price') {
    const example = getCardExamplePrice(model, options)
    if (example) return example.total * ratio
    const summary = getDynamicPricingSummary(model, options)
    if (summary) {
      const price = summary.entries.find(
        (entry) =>
          entry.field === 'inputPrice' ||
          entry.field === 'fixedPrice' ||
          entry.field === 'modelPrice'
      )
      return price && price.value * ratio
    }
    if (isTokenBasedModel(model)) return calculateTokenPrice(model, 'input', ratio)
    return model.model_price === undefined ? undefined : model.model_price * ratio
  }
  if (kind === 'request') {
    const example = getCardExamplePrice(model, options)
    if (example) return example.total * ratio
  }
  const summary = getDynamicPricingSummary(model, options)
  if (summary) {
    const field = kind === 'input' ? 'inputPrice' : 'outputPrice'
    const price = summary.entries.find((entry) =>
      kind === 'request'
        ? entry.field === 'fixedPrice' || entry.field === 'modelPrice'
        : entry.field === field && entry.unit === 'token'
    )
    return price && price.value * ratio
  }
  if (kind === 'request') {
    if (isTokenBasedModel(model) || model.model_price === undefined) {
      return undefined
    }
    return model.model_price * ratio
  }
  if (!isTokenBasedModel(model) || isUnconfiguredTaskUsageModel(model)) {
    return undefined
  }
  return calculateTokenPrice(model, kind, ratio)
}

function compareModelNames(a: PricingModel, b: PricingModel): number {
  return (a.model_name || '').localeCompare(b.model_name || '')
}

/**
 * Orders models for the usage sorts of the model square: most used first,
 * equal usage in plain string order like the server's list, and models
 * without usage by name like the rest of the square.
 */
export function compareModelUsage(
  a: { name: string; usage: number },
  b: { name: string; usage: number }
): number {
  if (a.usage !== b.usage) return b.usage - a.usage
  if (a.usage === 0) return a.name.localeCompare(b.name)
  if (a.name === b.name) return 0
  return a.name < b.name ? -1 : 1
}

/**
 * Sort models by specified option
 */
export function sortModels(
  models: PricingModel[],
  sortBy: string,
  modelOrder?: ModelOrder,
  selectedGroup?: string
): PricingModel[] {
  const sorted = [...models]

  const priceSort = PRICE_SORTS[sortBy as SortOption]
  if (priceSort) {
    // Extracting the price parses the billing expression, so compute once
    const price = new Map(
      sorted.map((m) => [m, getSortPrice(m, priceSort.kind, selectedGroup)])
    )
    // Models without this kind of price stay last in both directions
    sorted.sort((a, b) => {
      const priceA = price.get(a)
      const priceB = price.get(b)
      if (priceA === undefined || priceB === undefined) {
        return Number(priceA === undefined) - Number(priceB === undefined)
      }
      return priceSort.dir * (priceA - priceB)
    })
    return sorted
  }

  if (MODEL_ORDER_SORTS.has(sortBy)) {
    // Models missing from the order follow it by name
    const order = modelOrder?.[sortBy as keyof ModelOrder] ?? []
    const rank = new Map(order.map((name, index) => [name, index]))
    sorted.sort(
      (a, b) =>
        (rank.get(a.model_name) ?? order.length) -
          (rank.get(b.model_name) ?? order.length) || compareModelNames(a, b)
    )
    return sorted
  }

  switch (sortBy) {
    case SORT_OPTIONS.NAME:
      sorted.sort(compareModelNames)
      break
  }

  return sorted
}

/**
 * Apply all filters and sorting to models
 */
export function filterAndSortModels(
  models: PricingModel[],
  filters: {
    search: string
    vendor: string
    group: string
    quotaType: string
    endpointType: string
    tag: string
    sortBy: string
    modelOrder?: ModelOrder
  }
): PricingModel[] {
  let result = filterBySearch(models, filters.search)
  result = filterByVendor(result, filters.vendor)
  result = filterByGroup(result, filters.group)
  result = filterByQuotaType(result, filters.quotaType, filters.group)
  result = filterByEndpointType(result, filters.endpointType)
  result = filterByTag(result, filters.tag)
  result = sortModels(result, filters.sortBy, filters.modelOrder, filters.group)

  return result
}

/**
 * Parse tags from comma-separated string
 */
export function parseTags(tagsString?: string): string[] {
  if (!tagsString) return []
  return tagsString
    .split(/[,;|\s]+/)
    .map((t) => t.trim())
    .filter(Boolean)
}

/**
 * Extract all unique tags from models
 */
export function extractAllTags(models: PricingModel[]): string[] {
  const tagSet = new Set<string>()

  models.forEach((model) => {
    if (model.tags) {
      const tags = parseTags(model.tags)
      tags.forEach((tag) => {
        tagSet.add(tag.toLowerCase())
      })
    }
  })

  return [...tagSet].sort((a, b) => a.localeCompare(b))
}

/**
 * Filter models by tag
 */
export function filterByTag(
  models: PricingModel[],
  tag: string
): PricingModel[] {
  if (tag === FILTER_ALL) return models

  const tagLower = tag.toLowerCase()
  return models.filter((m) => {
    if (!m.tags) return false
    const modelTags = parseTags(m.tags).map((t) => t.toLowerCase())
    return modelTags.includes(tagLower)
  })
}
