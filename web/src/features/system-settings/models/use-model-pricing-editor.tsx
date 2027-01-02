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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQuery } from '@tanstack/react-query'
import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useId,
  useMemo,
  useRef,
  useState,
  type ForwardedRef,
} from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import {
  previewModelPricing,
  previewModelPricingConversion,
  type ModelPricingEntry,
  type ModelPricingPluginVariant,
} from '@/features/model-pricing/api'
import {
  getSitePricingCurrency,
  isValidPricingCurrency,
  USD_PRICING_CURRENCY,
} from '@/features/model-pricing/currency'
import { pricingFromDraft, pricingRow } from '@/features/model-pricing/pricing'
import type { PricingConversionPreview } from '@/features/model-pricing/pricing-conversion-dialog'
import { ENDPOINT_TYPES } from '@/features/pricing/constants'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import {
  combineBillingExpr,
  splitBillingExprAndRequestRules,
} from '@/features/pricing/lib/billing-expr'
import {
  getModelMultiplier,
  withoutModelMultiplier,
} from '@/features/pricing/lib/billing-expression/model-multiplier'
import { pluginExpressionsEqual } from '@/features/pricing/lib/plugin-pricing'
import {
  createDefaultTaskVisualConfig,
  generateTaskExprFromConfig,
} from '@/features/pricing/lib/task-expr'
import type { BillingUsageSchema } from '@/features/pricing/types'
import { useDebounce } from '@/hooks/use-debounce'
import { handleServerError } from '@/lib/handle-server-error'
import { usePricingPreferencesStore } from '@/stores/pricing-preferences-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { ModelMultiplierControl } from './model-multiplier-control'
import {
  EMPTY_LANE_ENABLED,
  EMPTY_LANE_PRICES,
  buildPreviewRows,
  createInitialLaneState,
  createModelPricingSchema,
  hasValue,
  laneConfigs,
  ratioFieldByLane,
  toNumberOrNull,
  usesTaskModelPricing,
  type LaneKey,
  type ModelPricingEditorPanelHandle,
  type ModelPricingFormValues,
  type ModelRatioData,
  type PricingMode,
} from './model-pricing-core'
import { formatPricingNumber } from './pricing-format'
import { TaskUsagePricingEditor } from './task-usage-pricing-editor'
import { TieredPricingEditor } from './tiered-pricing-editor'

export type ModelPricingEditorHookOptions = {
  editData?: ModelRatioData | null
  onSave?: () => void | Promise<void>
  isSaving?: boolean
  usageSchema?: BillingUsageSchema
  pluginVariants?: ModelPricingPluginVariant[]
  pricingEntry?: ModelPricingEntry
  onDirtyChange?: (dirty: boolean) => void
  embedded?: boolean
}

function buildModelPricingSubmitData(
  values: ModelPricingFormValues,
  options: {
    pricingMode: PricingMode
    requestRuleExpr: string
    billingExpr: string
    pluginBillingExpr?: Record<string, string>
    pluginBillingMultiplier?: Record<string, number>
    modelMultiplier: number
    includePluginBillingExpr: boolean
    includePluginBillingMultiplier: boolean
  }
): ModelRatioData {
  const data: ModelRatioData = {
    name: values.name.trim(),
    ...(options.includePluginBillingExpr
      ? { pluginBillingExpr: options.pluginBillingExpr }
      : {}),
    ...(options.includePluginBillingMultiplier
      ? { pluginBillingMultiplier: options.pluginBillingMultiplier }
      : {}),
    billingMode: options.pricingMode,
    modelMultiplier: options.modelMultiplier,
    price: values.price || '',
    ratio: values.ratio || '',
    cacheRatio: values.cacheRatio || '',
    createCacheRatio: values.createCacheRatio || '',
    completionRatio: values.completionRatio || '',
    imageRatio: values.imageRatio || '',
    audioRatio: values.audioRatio || '',
    audioCompletionRatio: values.audioCompletionRatio || '',
  }

  if (options.pricingMode === 'tiered_expr') {
    data.billingExpr = options.billingExpr
    data.requestRuleExpr = options.requestRuleExpr
  }

  return data
}

export function useModelPricingEditor(
  options: ModelPricingEditorHookOptions,
  ref: ForwardedRef<ModelPricingEditorPanelHandle>
) {
  const {
    editData,
    usageSchema,
    pluginVariants,
    pricingEntry,
    onDirtyChange,
  } = options
  const { t } = useTranslation()
  const DEFAULT_TOKEN_BILLING_EXPR = 'tier("base", p * 0 + c * 0)'

  function equalNumberMaps(
    left: Record<string, number> = {},
    right: Record<string, number> = {}
  ): boolean {
    const keys = Object.keys(left)
    return (
      keys.length === Object.keys(right).length &&
      keys.every((key) => Object.hasOwn(right, key) && left[key] === right[key])
    )
  }

  function normalizePluginPricingDraft(
    expressions: Record<string, string> = {},
    multipliers: Record<string, number> = {}
  ) {
    const normalizedExpressions = { ...expressions }
    const normalizedMultipliers = { ...multipliers }
    for (const [plugin, expression] of Object.entries(expressions)) {
      const split = splitBillingExprAndRequestRules(expression)
      const legacyMultiplier = getModelMultiplier(split.billingExpr)
      if (legacyMultiplier === null) continue
      const base =
        withoutModelMultiplier(split.billingExpr) ?? split.billingExpr
      if (base === split.billingExpr) continue
      normalizedExpressions[plugin] = combineBillingExpr(
        base,
        split.requestRuleExpr
      )
      normalizedMultipliers[plugin] =
        (multipliers[plugin] ?? 1) * legacyMultiplier
    }
    return {
      expressions: normalizedExpressions,
      multipliers: normalizedMultipliers,
    }
  }

  const promptPriceId = useId()
  const formElementRef = useRef<HTMLFormElement>(null)
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const preference = usePricingPreferencesStore((state) => state.currency)
  const siteCurrency = useMemo(
    () => getSitePricingCurrency(currencyConfig),
    [currencyConfig]
  )
  const currency =
    preference === 'site' && isValidPricingCurrency(siteCurrency)
      ? siteCurrency
      : USD_PRICING_CURRENCY
  const [pricingMode, setPricingMode] = useState<PricingMode>('tiered_expr')
  const [promptPrice, setPromptPrice] = useState('')
  const [lanePrices, setLanePrices] = useState<Record<LaneKey, string>>({
    ...EMPTY_LANE_PRICES,
  })
  const [laneEnabled, setLaneEnabled] = useState<Record<LaneKey, boolean>>({
    ...EMPTY_LANE_ENABLED,
  })
  const [billingExpr, setBillingExpr] = useState(DEFAULT_TOKEN_BILLING_EXPR)
  const [modelMultiplier, setModelMultiplier] = useState(1)
  const [conversionReason, setConversionReason] = useState('')
  const [wasConverted, setWasConverted] = useState(false)
  const conversionGeneration = useRef(0)
  const [conversionPreview, setConversionPreview] =
    useState<PricingConversionPreview | null>(null)
  const conversion = useMutation({
    mutationFn: previewModelPricingConversion,
    meta: { errorToast: false },
  })
  const [requestRuleExpr, setRequestRuleExpr] = useState('')
  const [pluginExpressions, setPluginExpressions] = useState<
    Record<string, string>
  >({})
  const [pluginMultipliers, setPluginMultipliers] = useState<
    Record<string, number>
  >({})
  const [editorReloadToken, setEditorReloadToken] = useState(0)
  const [ordinaryPricingModel, setOrdinaryPricingModel] = useState<
    string | null
  >(null)
  const [showLegacy, setShowLegacy] = useState(false)
  const [needsOrdinaryRate, setNeedsOrdinaryRate] = useState(false)
  const autoSwitchedForRef = useRef<string | null>(null)
  const isEditMode = !!editData
  const hasLegacyPricing =
    editData &&
    [
      editData.price,
      editData.ratio,
      editData.completionRatio,
      editData.cacheRatio,
      editData.createCacheRatio,
      editData.imageRatio,
      editData.audioRatio,
      editData.audioCompletionRatio,
    ].some(hasValue)
  let initialPricingMode: PricingMode = 'tiered_expr'
  if (editData?.billingMode !== 'tiered_expr' && hasLegacyPricing) {
    initialPricingMode = hasValue(editData?.price) ? 'per-request' : 'per-token'
  }
  const rawInitialBillingExpr =
    editData?.billingExpr ||
    (initialPricingMode === 'tiered_expr' ? DEFAULT_TOKEN_BILLING_EXPR : '')
  const initialBillingParts = splitBillingExprAndRequestRules(
    rawInitialBillingExpr
  )
  const initialBillingExpr =
    withoutModelMultiplier(initialBillingParts.billingExpr) ??
    initialBillingParts.billingExpr
  const legacyModelMultiplier =
    getModelMultiplier(initialBillingParts.billingExpr) ?? 1
  const initialModelMultiplier =
    Number(editData?.modelMultiplier ?? 1) * legacyModelMultiplier
  const initialRequestRuleExpr =
    editData?.requestRuleExpr ?? initialBillingParts.requestRuleExpr
  const initialPluginPricing = useMemo(
    () =>
      normalizePluginPricingDraft(
        editData?.pluginBillingExpr,
        editData?.pluginBillingMultiplier
      ),
    [editData?.pluginBillingExpr, editData?.pluginBillingMultiplier]
  )
  const { models: pricingModels } = usePricingData()

  const form = useForm<ModelPricingFormValues>({
    resolver: zodResolver(createModelPricingSchema(t)),
    defaultValues: {
      name: '',
      price: '',
      ratio: '',
      cacheRatio: '',
      createCacheRatio: '',
      completionRatio: '',
      imageRatio: '',
      audioRatio: '',
      audioCompletionRatio: '',
    },
  })
  const watchedValues = useWatch({
    control: form.control,
    defaultValue: form.getValues(),
  }) as ModelPricingFormValues
  const modelsByName = useMemo(
    () => new Map(pricingModels.map((model) => [model.model_name, model])),
    [pricingModels]
  )
  const pricingModel = modelsByName.get(watchedValues.name.trim())
  const scoped =
    pricingEntry?.ordinary_channel_ids !== undefined && !!pluginVariants?.length
  const primary =
    pluginVariants?.find(
      (variant) =>
        !variant.stale &&
        variant.channel_ids?.length &&
        !Object.hasOwn(editData?.pluginBillingExpr ?? {}, variant.plugin_key)
    ) ??
    pluginVariants?.find(
      (variant) => !variant.stale && variant.channel_ids?.length
    )
  const taskUsageSchema =
    scoped
      ? primary?.usage_schema
      : (usageSchema ??
        pluginVariants?.find((variant) => !variant.stale)?.usage_schema ??
        pricingModel?.billing_usage_schema)
  const taskUsageExamples =
    primary?.usage_examples ??
    pricingModel?.billing_usage_examples ??
    pluginVariants?.find((variant) => !variant.stale)?.usage_examples
  const modelEdited =
    form.formState.isDirty ||
    pricingMode !== initialPricingMode ||
    billingExpr !== initialBillingExpr ||
    modelMultiplier !== initialModelMultiplier ||
    requestRuleExpr !== (editData?.requestRuleExpr ?? '') ||
    ordinaryPricingModel === watchedValues.name
  const hasModelPrice = Boolean(
    editData?.billingExpr ||
    hasValue(editData?.price) ||
    hasValue(editData?.ratio) ||
    modelEdited
  )
  const usesTaskPricing =
    ordinaryPricingModel !== watchedValues.name &&
    (!scoped || (hasModelPrice && !!editData?.billingExpr)) &&
    usesTaskModelPricing(editData, taskUsageSchema, pluginVariants)
  const defaultTaskBillingExpr = taskUsageSchema
    ? generateTaskExprFromConfig(
        createDefaultTaskVisualConfig(taskUsageSchema),
        taskUsageSchema
      )
    : ''
  const resolvedBillingExpr =
    usesTaskPricing &&
    taskUsageSchema &&
    (!billingExpr || billingExpr === DEFAULT_TOKEN_BILLING_EXPR)
      ? defaultTaskBillingExpr
      : billingExpr

  const editDataName = editData?.name
  const hasSavedPluginBillingExpr = Boolean(editData?.pluginBillingExpr)
  const hasSavedPluginBillingMultiplier = Boolean(
    editData?.pluginBillingMultiplier
  )
  const buildSubmitData = (values: ModelPricingFormValues) => {
    if (
      (scoped || (hasSavedPluginBillingExpr && !hasModelPrice)) &&
      !modelEdited &&
      editDataName !== undefined
    ) {
      return {
        name: editDataName,
        providerPricesOnly: true,
        pluginBillingExpr: pluginExpressions,
        pluginBillingMultiplier: pluginMultipliers,
      }
    }
    return buildModelPricingSubmitData(values, {
      pricingMode,
      requestRuleExpr,
      billingExpr: resolvedBillingExpr,
      pluginBillingExpr: pluginExpressions,
      pluginBillingMultiplier: pluginMultipliers,
      modelMultiplier,
      includePluginBillingExpr: Boolean(
        hasSavedPluginBillingExpr ||
        pluginVariants?.length ||
        Object.keys(pluginExpressions).length ||
        Object.keys(pluginMultipliers).length
      ),
      includePluginBillingMultiplier: Boolean(
        hasSavedPluginBillingMultiplier ||
        pluginVariants?.length ||
        Object.keys(pluginExpressions).length ||
        Object.keys(pluginMultipliers).length
      ),
    })
  }

  let previewRequest = ''
  if ((pricingMode === 'per-token' || scoped) && watchedValues.name.trim()) {
    try {
      previewRequest = JSON.stringify({
        model_name: watchedValues.name.trim(),
        pricing: pricingFromDraft(
          buildSubmitData(watchedValues),
          pricingEntry?.configured
        ),
      })
    } catch {
      // Incomplete numeric input is validated by the editor before saving.
    }
  }
  const debouncedPreviewRequest = useDebounce(previewRequest, 250)
  const pricePreview = useQuery({
    queryKey: ['model-pricing-preview', debouncedPreviewRequest],
    queryFn: () => previewModelPricing(JSON.parse(debouncedPreviewRequest)),
    enabled:
      Boolean(debouncedPreviewRequest) &&
      debouncedPreviewRequest === previewRequest,
    retry: false,
    refetchOnWindowFocus: false,
    meta: { errorToast: false },
  })
  const effectivePreview =
    previewRequest === debouncedPreviewRequest ? pricePreview.data : undefined

  useEffect(() => {
    conversionGeneration.current += 1
    // eslint-disable-next-line react/set-state-in-effect -- Hydrating a different model resets its draft and invalidates pending conversion responses together.
    setConversionReason('')
    const pluginPricing = normalizePluginPricingDraft(
      editData?.pluginBillingExpr,
      editData?.pluginBillingMultiplier
    )
    setPluginExpressions(pluginPricing.expressions)
    setPluginMultipliers(pluginPricing.multipliers)
    setModelMultiplier(initialModelMultiplier)
    setOrdinaryPricingModel(null)
    setShowLegacy(false)
    setNeedsOrdinaryRate(false)
    setWasConverted(false)
    setConversionPreview(null)
    const nextLaneState = createInitialLaneState(editData)

    if (editData) {
      form.reset({
        name: editData.name,
        price: editData.price || '',
        ratio: editData.ratio || '',
        cacheRatio: editData.cacheRatio || '',
        createCacheRatio: editData.createCacheRatio || '',
        completionRatio: editData.completionRatio || '',
        imageRatio: editData.imageRatio || '',
        audioRatio: editData.audioRatio || '',
        audioCompletionRatio: editData.audioCompletionRatio || '',
      })
      setPricingMode(initialPricingMode)
      setBillingExpr(initialBillingExpr)
      setRequestRuleExpr(initialRequestRuleExpr)
    } else {
      form.reset({
        name: '',
        price: '',
        ratio: '',
        cacheRatio: '',
        createCacheRatio: '',
        completionRatio: '',
        imageRatio: '',
        audioRatio: '',
        audioCompletionRatio: '',
      })
      setPricingMode('tiered_expr')
      setBillingExpr(DEFAULT_TOKEN_BILLING_EXPR)
      setModelMultiplier(1)
      setRequestRuleExpr('')
    }

    setPromptPrice(nextLaneState.promptPrice)
    setLanePrices(nextLaneState.prices)
    setLaneEnabled(nextLaneState.enabled)
    setEditorReloadToken((token) => token + 1)
    autoSwitchedForRef.current = null
  }, [
    editData,
    form,
    initialBillingExpr,
    initialModelMultiplier,
    initialPricingMode,
    initialRequestRuleExpr,
  ])

  useEffect(() => {
    if (!editData || scoped) return
    if (editData.billingMode === 'tiered_expr') return
    if (editData.price || editData.ratio) return

    const schema = taskUsageSchema
    if (!schema || Object.keys(schema).length === 0) return
    if (autoSwitchedForRef.current === editData.name) return

    setPricingMode('tiered_expr')
    autoSwitchedForRef.current = editData.name
  }, [editData, scoped, taskUsageSchema])

  useEffect(() => {
    onDirtyChange?.(
      form.formState.isDirty ||
        pricingMode !== initialPricingMode ||
        billingExpr !== initialBillingExpr ||
        modelMultiplier !== initialModelMultiplier ||
        requestRuleExpr !== initialRequestRuleExpr ||
        !pluginExpressionsEqual(
          pluginExpressions,
          initialPluginPricing.expressions
        ) ||
        !equalNumberMaps(pluginMultipliers, initialPluginPricing.multipliers) ||
        needsOrdinaryRate ||
        ordinaryPricingModel === watchedValues.name
    )
  }, [
    onDirtyChange,
    form.formState.isDirty,
    pricingMode,
    billingExpr,
    modelMultiplier,
    requestRuleExpr,
    initialPricingMode,
    initialBillingExpr,
    initialModelMultiplier,
    initialRequestRuleExpr,
    initialPluginPricing,
    pluginExpressions,
    pluginMultipliers,
    needsOrdinaryRate,
    ordinaryPricingModel,
    watchedValues.name,
  ])

  const setFormValue = (field: keyof ModelPricingFormValues, value: string) => {
    form.setValue(field, value, {
      shouldDirty: true,
      shouldValidate: true,
    })
  }

  const deriveLaneRatio = (
    lane: LaneKey,
    price: string,
    nextPromptPrice = promptPrice,
    nextLanePrices = lanePrices
  ) => {
    const priceNumber = toNumberOrNull(price)
    if (priceNumber === null) return ''

    if (lane === 'audioOutput') {
      const audioInputPrice = toNumberOrNull(nextLanePrices.audioInput)
      if (audioInputPrice === null || audioInputPrice === 0) return ''
      return formatPricingNumber(priceNumber / audioInputPrice)
    }

    const inputPrice = toNumberOrNull(nextPromptPrice)
    if (inputPrice === null || inputPrice === 0) return ''
    return formatPricingNumber(priceNumber / inputPrice)
  }

  const syncLaneRatios = (
    nextPromptPrice = promptPrice,
    nextLanePrices = lanePrices,
    nextLaneEnabled = laneEnabled
  ) => {
    const inputPrice = toNumberOrNull(nextPromptPrice)
    setFormValue(
      'ratio',
      inputPrice !== null ? formatPricingNumber(inputPrice / 2) : ''
    )

    laneConfigs.forEach(({ key }) => {
      const ratioField = ratioFieldByLane[key]
      if (!nextLaneEnabled[key]) {
        setFormValue(ratioField, '')
        return
      }
      setFormValue(
        ratioField,
        deriveLaneRatio(
          key,
          nextLanePrices[key],
          nextPromptPrice,
          nextLanePrices
        )
      )
    })
  }

  const handlePromptPriceChange = (value: string) => {
    setPromptPrice(value)
    syncLaneRatios(value, lanePrices, laneEnabled)
  }

  const handleLanePriceChange = (lane: LaneKey, value: string) => {
    const nextLanePrices = { ...lanePrices, [lane]: value }
    setLanePrices(nextLanePrices)

    if (laneEnabled[lane]) {
      setFormValue(
        ratioFieldByLane[lane],
        deriveLaneRatio(lane, value, promptPrice, nextLanePrices)
      )
    }

    if (lane === 'audioInput' && laneEnabled.audioOutput) {
      setFormValue(
        'audioCompletionRatio',
        deriveLaneRatio(
          'audioOutput',
          nextLanePrices.audioOutput,
          promptPrice,
          nextLanePrices
        )
      )
    }
  }

  const handleLaneToggle = (lane: LaneKey, checked: boolean) => {
    const nextEnabled = { ...laneEnabled, [lane]: checked }
    let nextPrices = lanePrices

    if (!checked) {
      nextPrices = { ...nextPrices, [lane]: '' }
      setFormValue(ratioFieldByLane[lane], '')
      if (lane === 'audioInput') {
        nextEnabled.audioOutput = false
        nextPrices.audioOutput = ''
        setFormValue('audioCompletionRatio', '')
      }
    }

    setLaneEnabled(nextEnabled)
    setLanePrices(nextPrices)

    if (checked) {
      setFormValue(
        ratioFieldByLane[lane],
        deriveLaneRatio(lane, nextPrices[lane], promptPrice, nextPrices)
      )
    }
  }

  const handleModeChange = (value: string) => {
    conversionGeneration.current += 1
    setConversionReason('')
    const nextMode = value as PricingMode
    setPricingMode(nextMode)
    if (nextMode === 'tiered_expr' && !billingExpr) {
      setBillingExpr(defaultTaskBillingExpr || DEFAULT_TOKEN_BILLING_EXPR)
    }
  }

  let previewLanes = {
    promptPrice,
    prices: lanePrices,
    enabled: laneEnabled,
  }
  if (pricingMode === 'per-token' && effectivePreview) {
    previewLanes = createInitialLaneState(
      pricingRow(watchedValues.name, effectivePreview.effective)
    )
  }
  const previewRows = buildPreviewRows(
    watchedValues,
    pricingMode,
    resolvedBillingExpr,
    requestRuleExpr,
    previewLanes.promptPrice,
    previewLanes.prices,
    previewLanes.enabled,
    t,
    currency,
    effectivePreview?.cacheWriteMode,
    effectivePreview?.billingDetails,
    modelMultiplier
  )

  const warnings: string[] = []
  const hasConflict =
    !!editData?.price &&
    [
      editData.ratio,
      editData.completionRatio,
      editData.cacheRatio,
      editData.createCacheRatio,
      editData.imageRatio,
      editData.audioRatio,
      editData.audioCompletionRatio,
    ].some(hasValue)

  if (hasConflict) {
    warnings.push(
      t(
        'This model has both fixed-price and token-price settings. Saving the current mode will rewrite the conflicting fields.'
      )
    )
  }

  if (
    pricingMode === 'per-token' &&
    toNumberOrNull(promptPrice) === null &&
    laneConfigs.some(({ key }) => laneEnabled[key] && hasValue(lanePrices[key]))
  ) {
    warnings.push(t('Input price is required before saving dependent prices.'))
  }

  if (
    pricingMode === 'per-token' &&
    laneEnabled.audioOutput &&
    !hasValue(lanePrices.audioInput)
  ) {
    warnings.push(t('Audio output price requires an audio input price.'))
  }

  const validatePricingValues = useCallback(() => {
    if (
      pricingMode === 'per-token' &&
      ((toNumberOrNull(promptPrice) === 0 &&
        laneConfigs.some(
          ({ key }) =>
            laneEnabled[key] && (toNumberOrNull(lanePrices[key]) ?? 0) > 0
        )) ||
        (toNumberOrNull(lanePrices.audioInput) === 0 &&
          laneEnabled.audioOutput &&
          (toNumberOrNull(lanePrices.audioOutput) ?? 0) > 0))
    ) {
      form.setError('ratio', {
        message: t(
          'Use expression pricing when a dependent price is non-zero and its base price is zero.'
        ),
      })
      return false
    }
    if (
      pricingMode === 'per-token' &&
      toNumberOrNull(promptPrice) === null &&
      laneConfigs.some(
        ({ key }) => laneEnabled[key] && hasValue(lanePrices[key])
      )
    ) {
      form.setError('ratio', {
        message: t('Input price is required before saving dependent prices.'),
      })
      return false
    }

    if (
      pricingMode === 'per-token' &&
      laneEnabled.audioOutput &&
      !hasValue(lanePrices.audioInput)
    ) {
      form.setError('audioRatio', {
        message: t('Audio output price requires an audio input price.'),
      })
      return false
    }

    return true
  }, [form, laneEnabled, lanePrices, pricingMode, promptPrice, t])

  const convertPricing = async () => {
    if (
      conversion.isPending ||
      conversionPreview ||
      billingExpr.trim() ||
      pricingMode === 'tiered_expr'
    ) {
      return
    }
    if (!(await form.trigger()) || !validatePricingValues()) return
    const draft = buildSubmitData(form.getValues())
    const generation = ++conversionGeneration.current
    setConversionReason('')
    try {
      const pricing = pricingFromDraft(draft)
      const result = await conversion.mutateAsync({
        model_name: draft.name,
        pricing,
      })
      if (generation !== conversionGeneration.current) return
      const current = buildSubmitData(form.getValues())
      if (
        current.name !== draft.name ||
        JSON.stringify(pricingFromDraft(current)) !== JSON.stringify(pricing)
      ) {
        setConversionReason(
          'Prices changed while preparing the conversion. Try again.'
        )
        return
      }
      if (result.unsupported_reason) {
        setConversionReason(result.unsupported_reason)
        return
      }
      if (!result.expression || !result.effective) {
        throw new Error(t('Failed to prepare pricing conversion'))
      }
      setConversionPreview({
        modelName: draft.name,
        effective: result.effective,
        expression: result.expression,
        draftFingerprint: JSON.stringify(draft),
        cacheWriteMode: result.cache_write_mode,
        billingDetails: result.billing_details,
      })
    } catch (error) {
      handleServerError(error, t('Failed to prepare pricing conversion'))
    }
  }

  const applyConversion = () => {
    if (!conversionPreview) return
    setConversionPreview(null)
    if (
      billingExpr.trim() ||
      pricingMode === 'tiered_expr' ||
      JSON.stringify(buildSubmitData(form.getValues())) !==
        conversionPreview.draftFingerprint
    ) {
      setConversionReason(
        'Prices changed while preparing the conversion. Try again.'
      )
      return
    }
    setBillingExpr(conversionPreview.expression)
    setWasConverted(true)
    setPricingMode('tiered_expr')
    setEditorReloadToken((token) => token + 1)
  }

  const cancelConversion = () => {
    conversionGeneration.current += 1
    setConversionPreview(null)
    setConversionReason('')
  }

  useImperativeHandle(
    ref,
    () => ({
      commitDraft: async () => {
        if (needsOrdinaryRate && pricingMode === 'tiered_expr') return null
        if (
          formElementRef.current?.querySelector('[data-billing-invalid="true"]')
        ) {
          return null
        }
        const amounts =
          formElementRef.current?.querySelectorAll<HTMLInputElement>(
            'input[data-pricing-amount]'
          )
        if (amounts && [...amounts].some((input) => !input.reportValidity())) {
          return null
        }
        const isValid = await form.trigger()
        if (!isValid || !validatePricingValues()) return null
        return buildSubmitData(form.getValues())
      },
    })
  )

  const configureOrdinaryPricing = () => {
    const inheritedExpression = combineBillingExpr(
      resolvedBillingExpr,
      requestRuleExpr
    )
    setPluginExpressions((current) => {
      const next = { ...current }
      for (const variant of pluginVariants ?? []) {
        if (!variant.stale && !Object.hasOwn(next, variant.plugin_key)) {
          next[variant.plugin_key] = inheritedExpression
        }
      }
      return next
    })
    setOrdinaryPricingModel(watchedValues.name)
    setNeedsOrdinaryRate(scoped)
    setShowLegacy(false)
    setPricingMode('tiered_expr')
    setBillingExpr(
      taskUsageSchema?.image_count?.unit === 'count'
        ? 'tier("image", fixed(0)) * image_count'
        : DEFAULT_TOKEN_BILLING_EXPR
    )
    setRequestRuleExpr('')
    setEditorReloadToken((token) => token + 1)
  }

  const expressionEditor =
    usesTaskPricing && taskUsageSchema ? (
      <TaskUsagePricingEditor
        currency={currency}
        key={`${editorReloadToken}:${watchedValues.name}`}
        billingExpr={resolvedBillingExpr}
        requestRuleExpr={requestRuleExpr}
        modelMultiplier={modelMultiplier}
        usageSchema={taskUsageSchema}
        usageExamples={taskUsageExamples}
        onModelMultiplierChange={setModelMultiplier}
        onBillingExprChange={(next) => {
          setNeedsOrdinaryRate(false)
          setBillingExpr(next)
        }}
        onRequestRuleExprChange={setRequestRuleExpr}
      />
    ) : (
      <div className='space-y-4'>
        <ModelMultiplierControl
          value={modelMultiplier}
          onApply={setModelMultiplier}
        />
        <TieredPricingEditor
          currency={currency}
          key={editorReloadToken}
          modelName={watchedValues.name}
          supportsImages={pricingModel?.supported_endpoint_types?.includes(
            ENDPOINT_TYPES.IMAGE_GENERATION
          )}
          billingExpr={billingExpr}
          requestRuleExpr={requestRuleExpr}
          modelMultiplier={modelMultiplier}
          onModelMultiplierChange={setModelMultiplier}
          onBillingExprChange={(next) => {
            setNeedsOrdinaryRate(false)
            setBillingExpr(next)
          }}
          onRequestRuleExprChange={setRequestRuleExpr}
        />
      </div>
    )

  return {
    t,
    promptPriceId,
    formElementRef,
    currency,
    siteCurrency,
    pricingMode,
    scoped,
    pricingEntry,
    pricePreview,
    hasModelPrice,
    showLegacy,
    setShowLegacy,
    needsOrdinaryRate,
    configuringOrdinary: ordinaryPricingModel === watchedValues.name,
    promptPrice,
    lanePrices,
    laneEnabled,
    billingExpr,
    modelMultiplier,
    conversionReason,
    wasConverted,
    conversion,
    conversionPreview,
    requestRuleExpr,
    pluginExpressions,
    setPluginExpressions,
    pluginMultipliers,
    setPluginMultipliers,
    pluginVariants,
    editorReloadToken,
    isEditMode,
    form,
    watchedValues,
    effectivePreview,
    taskUsageSchema,
    usesTaskPricing,
    resolvedBillingExpr,
    handlePromptPriceChange,
    handleLanePriceChange,
    handleLaneToggle,
    handleModeChange,
    previewRows,
    warnings,
    convertPricing,
    applyConversion,
    cancelConversion,
    configureOrdinaryPricing,
    expressionEditor,
  }
}
