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
  ColumnFiltersState,
  OnChangeFn,
  PaginationState,
  RowSelectionState,
  VisibilityState,
} from '@tanstack/react-table'
import {
  useState,
  useMemo,
  useCallback,
  useEffect,
  useImperativeHandle,
  useRef,
  type ForwardedRef,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  getInitialTablePageSize,
  useDataTable,
  usePersistedTableSorting,
} from '@/components/data-table'
import { useModelPricing } from '@/features/model-pricing/api'
import {
  applyPricingDraft,
  PRICING_KEYS,
  pricingOptions,
  pricingRows,
} from '@/features/model-pricing/pricing'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { splitPluginBillingExprKey } from '@/features/pricing/lib/plugin-pricing'
import { useMediaQuery } from '@/hooks'

import { safeJsonParse } from '../utils/json-parser'
import type {
  ModelPricingEditorPanelHandle,
  ModelRatioData,
  PricingMode,
} from './model-pricing-core'
import { ModelPricingIssueDetails } from './model-pricing-issue-alerts'
import {
  type ModelRow,
  buildModelRow,
  hasOnlyProviderPrices,
  isBasePricingUnset,
} from './model-pricing-snapshots'
import {
  buildModelRatioColumns,
  PRICE_ATTENTION_FILTER,
  TASK_PRICING_MODE_FILTER,
} from './model-ratio-table-columns'
import { PriceChangeCard } from './price-change-diff'
import { type ModelPricingIssue, useModelPricingIssues } from './pricing-issues'

const MODEL_RATIO_TABLE_STATE_STORAGE_KEY = 'model-ratio-editor:admin'
const MODEL_RATIO_DEFAULT_PAGE_SIZE = 20
const MODEL_RATIO_SORTABLE_COLUMNS = new Set([
  'name',
  'billingMode',
  'priceSummary',
])

export type ModelRatioVisualEditorProps = {
  savedModelPrice: string
  savedModelRatio: string
  savedCacheRatio: string
  savedCreateCacheRatio: string
  savedCompletionRatio: string
  savedImageRatio: string
  savedAudioRatio: string
  savedAudioCompletionRatio: string
  savedBillingMode: string
  savedBillingExpr: string
  savedModelMultiplier?: string
  savedPluginBillingExpr?: string
  savedPluginBillingMultiplier?: string
  modelPrice: string
  modelRatio: string
  cacheRatio: string
  createCacheRatio: string
  completionRatio: string
  imageRatio: string
  audioRatio: string
  audioCompletionRatio: string
  billingMode: string
  billingExpr: string
  modelMultiplier?: string
  pluginBillingExpr?: string
  pluginBillingMultiplier?: string
  candidateModelNames?: string[]
  candidateModelsLoading?: boolean
  filterMode?: 'all' | 'unset'
  onChange: (field: string, value: string) => void
  onSave: () => void | Promise<void>
  isSaving: boolean
  /** Whether the open editor holds edits not yet committed to the draft. */
  onEditorDirtyChange?: (dirty: boolean) => void
}

export type ModelRatioVisualEditorHandle = {
  commitOpenEditor: () => Promise<boolean>
  closeEditor: () => void
}

const STORAGE_KEY = 'model-ratio-column-visibility'

export function useModelRatioVisualEditor(
  props: ModelRatioVisualEditorProps,
  ref: ForwardedRef<ModelRatioVisualEditorHandle>
) {
  const {
    savedModelPrice,
    savedModelRatio,
    savedCacheRatio,
    savedCreateCacheRatio,
    savedCompletionRatio,
    savedImageRatio,
    savedAudioRatio,
    savedAudioCompletionRatio,
    savedBillingMode,
    savedBillingExpr,
    savedModelMultiplier = '{}',
    savedPluginBillingExpr = '{}',
    savedPluginBillingMultiplier = '{}',
    modelPrice,
    modelRatio,
    cacheRatio,
    createCacheRatio,
    completionRatio,
    imageRatio,
    audioRatio,
    audioCompletionRatio,
    billingMode,
    billingExpr,
    modelMultiplier = '{}',
    pluginBillingExpr = '{}',
    pluginBillingMultiplier = '{}',
    candidateModelNames,
    candidateModelsLoading,
    filterMode = 'all',
    onChange,
    onSave,
    isSaving,
    onEditorDirtyChange,
  } = props
  const { t } = useTranslation()
  const { models: pricingModels } = usePricingData()
  const isMobile = useMediaQuery('(max-width: 767px)')
  const [{ sheetOpen, editorOpen, editData, panelDirty }, setEditorState] =
    useState<{
      sheetOpen: boolean
      editorOpen: boolean
      editData: ModelRatioData | null
      panelDirty: boolean
    }>({
      sheetOpen: false,
      editorOpen: false,
      editData: null,
      panelDirty: false,
    })
  const pricingConfig = useModelPricing(
    editData?.name ? [editData.name] : [],
    Boolean(editData?.name)
  )
  const pricingEntry = pricingConfig.data?.entries.find(
    (entry) => entry.model_name === editData?.name
  )
  const [sorting, setSorting] = usePersistedTableSorting(
    MODEL_RATIO_TABLE_STATE_STORAGE_KEY,
    MODEL_RATIO_SORTABLE_COLUMNS
  )
  const pricingIssuesQuery = useModelPricingIssues()
  const [columnFiltersOverride, setColumnFiltersOverride] =
    useState<ColumnFiltersState | null>(null)
  const [globalFilter, setGlobalFilter] = useState('')
  const [toolbarVersion, setToolbarVersion] = useState(0)
  const [rowSelection, setRowSelection] = useState<RowSelectionState>({})
  const editorPanelRef = useRef<ModelPricingEditorPanelHandle>(null)
  const [pagination, setPagination] = useState<PaginationState>(() => ({
    pageIndex: 0,
    pageSize: getInitialTablePageSize(
      MODEL_RATIO_TABLE_STATE_STORAGE_KEY,
      MODEL_RATIO_DEFAULT_PAGE_SIZE
    ),
  }))
  const [columnVisibility, setColumnVisibility] = useState<VisibilityState>(
    () => {
      const saved = localStorage.getItem(STORAGE_KEY)
      if (saved) {
        try {
          return safeJsonParse<VisibilityState>(saved, {
            fallback: {
              cacheRatio: false,
              createCacheRatio: false,
              imageRatio: false,
              audioRatio: false,
              audioCompletionRatio: false,
            },
            silent: true,
          })
        } catch {
          return {
            cacheRatio: false,
            createCacheRatio: false,
            imageRatio: false,
            audioRatio: false,
            audioCompletionRatio: false,
          }
        }
      }
      return {
        cacheRatio: false,
        createCacheRatio: false,
        imageRatio: false,
        audioRatio: false,
        audioCompletionRatio: false,
      }
    }
  )

  useEffect(() => {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(columnVisibility))
  }, [columnVisibility])

  const taskModelNames = useMemo(
    () =>
      new Set(
        pricingModels
          .filter(
            (model) =>
              model.billing_usage_schema &&
              Object.keys(model.billing_usage_schema).length > 0
          )
          .map((model) => model.model_name)
      ),
    [pricingModels]
  )

  const pricingIssues = useMemo(() => {
    const byModel = new Map<string, ModelPricingIssue[]>()
    for (const issue of pricingIssuesQuery.data ?? []) {
      byModel.set(issue.model_name, [
        ...(byModel.get(issue.model_name) ?? []),
        issue,
      ])
    }
    return byModel
  }, [pricingIssuesQuery.data])

  const savedOptions = useMemo(
    () =>
      pricingOptions({
        ModelPrice: savedModelPrice,
        ModelRatio: savedModelRatio,
        CompletionRatio: savedCompletionRatio,
        CacheRatio: savedCacheRatio,
        CreateCacheRatio: savedCreateCacheRatio,
        ImageRatio: savedImageRatio,
        AudioRatio: savedAudioRatio,
        AudioCompletionRatio: savedAudioCompletionRatio,
        BillingMode: savedBillingMode,
        BillingExpr: savedBillingExpr,
        ModelMultiplier: savedModelMultiplier,
        PluginBillingExpr: savedPluginBillingExpr,
        PluginBillingMultiplier: savedPluginBillingMultiplier,
      }),
    [
      savedModelPrice,
      savedModelRatio,
      savedCompletionRatio,
      savedCacheRatio,
      savedCreateCacheRatio,
      savedImageRatio,
      savedAudioRatio,
      savedAudioCompletionRatio,
      savedBillingMode,
      savedBillingExpr,
      savedModelMultiplier,
      savedPluginBillingExpr,
      savedPluginBillingMultiplier,
    ]
  )
  const draftOptions = useMemo(
    () =>
      pricingOptions({
        ModelPrice: modelPrice,
        ModelRatio: modelRatio,
        CompletionRatio: completionRatio,
        CacheRatio: cacheRatio,
        CreateCacheRatio: createCacheRatio,
        ImageRatio: imageRatio,
        AudioRatio: audioRatio,
        AudioCompletionRatio: audioCompletionRatio,
        BillingMode: billingMode,
        BillingExpr: billingExpr,
        ModelMultiplier: modelMultiplier,
        PluginBillingExpr: pluginBillingExpr,
        PluginBillingMultiplier: pluginBillingMultiplier,
      }),
    [
      modelPrice,
      modelRatio,
      completionRatio,
      cacheRatio,
      createCacheRatio,
      imageRatio,
      audioRatio,
      audioCompletionRatio,
      billingMode,
      billingExpr,
      modelMultiplier,
      pluginBillingExpr,
      pluginBillingMultiplier,
    ]
  )

  const models = useMemo(() => {
    const savedByName = new Map(
      pricingRows(savedOptions).map((row) => [row.name, row])
    )
    const draftByName = new Map(
      pricingRows(draftOptions).map((row) => [row.name, row])
    )
    // A plugin model that was never priced has no saved row; list it so its
    // pricing issue can be seen and fixed here.
    const modelNames =
      filterMode === 'unset'
        ? new Set(candidateModelNames ?? [])
        : new Set([
            ...savedByName.keys(),
            ...draftByName.keys(),
            ...pricingIssues.keys(),
          ])

    return (
      [...modelNames]
        .map((name) =>
          buildModelRow(name, savedByName.get(name), draftByName.get(name))
        )
        // A pending deletion stays listed with its undo action until saved.
        .filter(
          (row) =>
            filterMode !== 'unset' ||
            (!row.isDraftDeleted &&
              (isBasePricingUnset(row.saved) || pricingIssues.has(row.name)))
        )
        .sort((a, b) => a.name.localeCompare(b.name))
    )
  }, [
    candidateModelNames,
    filterMode,
    pricingIssues,
    savedOptions,
    draftOptions,
  ])

  const modeCounts = useMemo(() => {
    const counts = {
      'per-token': 0,
      'per-request': 0,
      tiered_expr: 0,
      [TASK_PRICING_MODE_FILTER]: 0,
    }
    for (const model of models) {
      if (hasOnlyProviderPrices(model)) {
        counts[TASK_PRICING_MODE_FILTER] += 1
        continue
      }
      const mode =
        model.billingMode === 'per-request' ||
        model.billingMode === 'tiered_expr'
          ? model.billingMode
          : 'per-token'
      counts[mode] += 1
      if (
        taskModelNames.has(model.name) &&
        model.billingMode === 'tiered_expr' &&
        Boolean(model.billingExpr)
      ) {
        counts[TASK_PRICING_MODE_FILTER] += 1
      }
    }
    return counts
  }, [models, taskModelNames])
  const attentionCount = useMemo(
    () => models.filter((model) => pricingIssues.has(model.name)).length,
    [models, pricingIssues]
  )
  const defaultColumnFilters = useMemo<ColumnFiltersState>(
    () =>
      filterMode === 'all' && attentionCount > 0
        ? [{ id: 'name', value: [PRICE_ATTENTION_FILTER] }]
        : [],
    [filterMode, attentionCount]
  )
  const columnFilters = columnFiltersOverride ?? defaultColumnFilters
  const handleColumnFiltersChange = useCallback<OnChangeFn<ColumnFiltersState>>(
    (updater) => {
      setColumnFiltersOverride((previous) =>
        typeof updater === 'function'
          ? updater(previous ?? defaultColumnFilters)
          : updater
      )
      setPagination((previous) => ({ ...previous, pageIndex: 0 }))
    },
    [defaultColumnFilters]
  )
  const showingAttention = columnFilters.some(
    (filter) =>
      filter.id === 'name' &&
      Array.isArray(filter.value) &&
      filter.value.includes(PRICE_ATTENTION_FILTER)
  )

  const handleEdit = useCallback(
    (model: ModelRow) => {
      // A pending deletion has no draft to edit; it offers undo instead.
      if (model.isDraftDeleted) return
      const editableModel = model.draft ?? model.saved ?? model
      let editBillingMode: PricingMode = 'per-token'
      if (editableModel.billingMode === 'tiered_expr') {
        editBillingMode = 'tiered_expr'
      } else if (editableModel.price && editableModel.price !== '') {
        editBillingMode = 'per-request'
      }
      setEditorState({
        sheetOpen: isMobile,
        editorOpen: true,
        editData: {
          name: editableModel.name,
          price: editableModel.price,
          ratio: editableModel.ratio,
          cacheRatio: editableModel.cacheRatio,
          createCacheRatio: editableModel.createCacheRatio,
          completionRatio: editableModel.completionRatio,
          imageRatio: editableModel.imageRatio,
          audioRatio: editableModel.audioRatio,
          audioCompletionRatio: editableModel.audioCompletionRatio,
          billingMode: editBillingMode,
          billingExpr: editableModel.billingExpr,
          modelMultiplier: editableModel.modelMultiplier,
          pluginBillingExpr: editableModel.pluginBillingExpr,
          pluginBillingMultiplier: editableModel.pluginBillingMultiplier,
          requestRuleExpr: editableModel.requestRuleExpr,
        },
        panelDirty: false,
      })
    },
    [isMobile]
  )

  const closeEditor = useCallback(() => {
    setEditorState({
      editData: null,
      editorOpen: false,
      sheetOpen: false,
      panelDirty: false,
    })
  }, [])

  // The panel does not report when it closes, so only an open one counts.
  const editorShown = isMobile ? sheetOpen : editorOpen
  useEffect(() => {
    onEditorDirtyChange?.(editorShown && panelDirty)
  }, [editorShown, panelDirty, onEditorDirtyChange])

  const handleAdd = useCallback(() => {
    setEditorState({
      editData: null,
      editorOpen: true,
      sheetOpen: isMobile,
      panelDirty: false,
    })
  }, [isMobile])

  const handleEditorDirtyChange = useCallback((dirty: boolean) => {
    setEditorState((previous) => ({ ...previous, panelDirty: dirty }))
  }, [])

  const handleGlobalFilterChange = useCallback<OnChangeFn<string>>(
    (updater) => {
      setGlobalFilter((previous) => {
        const next = typeof updater === 'function' ? updater(previous) : updater
        if (next !== previous) {
          setEditorState({
            editData: null,
            editorOpen: false,
            sheetOpen: false,
            panelDirty: false,
          })
        }
        return next
      })
    },
    []
  )

  const handleDelete = useCallback(
    (name: string) => {
      const priceMap = safeJsonParse<Record<string, number>>(modelPrice, {
        fallback: {},
        silent: true,
      })
      const ratioMap = safeJsonParse<Record<string, number>>(modelRatio, {
        fallback: {},
        silent: true,
      })
      const cacheMap = safeJsonParse<Record<string, number>>(cacheRatio, {
        fallback: {},
        silent: true,
      })
      const createCacheMap = safeJsonParse<Record<string, number>>(
        createCacheRatio,
        { fallback: {}, silent: true }
      )
      const completionMap = safeJsonParse<Record<string, number>>(
        completionRatio,
        { fallback: {}, silent: true }
      )
      const imageMap = safeJsonParse<Record<string, number>>(imageRatio, {
        fallback: {},
        silent: true,
      })
      const audioMap = safeJsonParse<Record<string, number>>(audioRatio, {
        fallback: {},
        silent: true,
      })
      const audioCompletionMap = safeJsonParse<Record<string, number>>(
        audioCompletionRatio,
        { fallback: {}, silent: true }
      )
      const billingModeMap = safeJsonParse<Record<string, string>>(
        billingMode,
        { fallback: {}, silent: true }
      )
      const billingExprMap = safeJsonParse<Record<string, string>>(
        billingExpr,
        { fallback: {}, silent: true }
      )
      const modelMultiplierMap = safeJsonParse<Record<string, number>>(
        modelMultiplier,
        { fallback: {}, silent: true }
      )

      delete priceMap[name]
      delete ratioMap[name]
      delete cacheMap[name]
      delete createCacheMap[name]
      delete completionMap[name]
      delete imageMap[name]
      delete audioMap[name]
      delete audioCompletionMap[name]
      delete billingModeMap[name]
      delete billingExprMap[name]
      const pluginExprMap = safeJsonParse<Record<string, string>>(
        pluginBillingExpr,
        { fallback: {} }
      )
      const pluginMultiplierMap = safeJsonParse<Record<string, number>>(
        pluginBillingMultiplier,
        { fallback: {} }
      )
      for (const variant of Object.keys(pluginExprMap)) {
        if (splitPluginBillingExprKey(variant)?.[1] === name) {
          delete pluginExprMap[variant]
        }
      }
      for (const variant of Object.keys(pluginMultiplierMap)) {
        if (splitPluginBillingExprKey(variant)?.[1] === name) {
          delete pluginMultiplierMap[variant]
        }
      }
      delete modelMultiplierMap[name]
      onChange(
        'billing_setting.plugin_billing_expr',
        JSON.stringify(pluginExprMap)
      )
      onChange(
        'billing_setting.plugin_billing_multiplier',
        JSON.stringify(pluginMultiplierMap)
      )

      onChange('ModelPrice', JSON.stringify(priceMap, null, 2))
      onChange('ModelRatio', JSON.stringify(ratioMap, null, 2))
      onChange('CacheRatio', JSON.stringify(cacheMap, null, 2))
      onChange('CreateCacheRatio', JSON.stringify(createCacheMap, null, 2))
      onChange('CompletionRatio', JSON.stringify(completionMap, null, 2))
      onChange('ImageRatio', JSON.stringify(imageMap, null, 2))
      onChange('AudioRatio', JSON.stringify(audioMap, null, 2))
      onChange(
        'AudioCompletionRatio',
        JSON.stringify(audioCompletionMap, null, 2)
      )
      onChange(
        'billing_setting.billing_mode',
        JSON.stringify(billingModeMap, null, 2)
      )
      onChange(
        'billing_setting.billing_expr',
        JSON.stringify(billingExprMap, null, 2)
      )
      onChange(
        'billing_setting.model_multiplier',
        JSON.stringify(modelMultiplierMap, null, 2)
      )

      // Keep this event handler stable so opening the editor does not rebuild
      // table cells and discard the user's text selection.
      setEditorState((previous) =>
        previous.editData?.name === name
          ? {
              editData: null,
              editorOpen: false,
              sheetOpen: false,
              panelDirty: false,
            }
          : previous
      )
    },
    [
      modelPrice,
      modelRatio,
      cacheRatio,
      createCacheRatio,
      completionRatio,
      imageRatio,
      audioRatio,
      audioCompletionRatio,
      billingMode,
      billingExpr,
      modelMultiplier,
      pluginBillingExpr,
      pluginBillingMultiplier,
      onChange,
    ]
  )

  // Puts one model's saved price, provider prices included, back into the
  // draft. An open editor shows the saved price again.
  const handleRestore = useCallback(
    (name: string) => {
      for (const key of PRICING_KEYS) {
        const draft = safeJsonParse<Record<string, unknown>>(
          draftOptions[key],
          { fallback: {}, silent: true }
        )
        const saved = safeJsonParse<Record<string, unknown>>(
          savedOptions[key],
          { fallback: {}, silent: true }
        )
        for (const entry of new Set([
          ...Object.keys(draft),
          ...Object.keys(saved),
        ])) {
          const model =
            key === 'billing_setting.plugin_billing_expr'
              ? splitPluginBillingExprKey(entry)?.[1]
              : entry
          if (model !== name) continue
          if (Object.hasOwn(saved, entry)) draft[entry] = saved[entry]
          else delete draft[entry]
        }
        onChange(key, JSON.stringify(draft, null, 2))
      }
      const saved = pricingRows(savedOptions).find((row) => row.name === name)
      setEditorState((previous) => {
        if (previous.editData?.name !== name) return previous
        if (!saved) {
          return {
            editData: null,
            editorOpen: false,
            sheetOpen: false,
            panelDirty: false,
          }
        }

        const editableModel = buildModelRow(name, saved, saved)
        let billingMode: PricingMode = 'per-token'
        if (editableModel.billingMode === 'tiered_expr') {
          billingMode = 'tiered_expr'
        } else if (editableModel.price && editableModel.price !== '') {
          billingMode = 'per-request'
        }
        return {
          sheetOpen: isMobile,
          editorOpen: true,
          editData: {
            name: editableModel.name,
            price: editableModel.price,
            ratio: editableModel.ratio,
            cacheRatio: editableModel.cacheRatio,
            createCacheRatio: editableModel.createCacheRatio,
            completionRatio: editableModel.completionRatio,
            imageRatio: editableModel.imageRatio,
            audioRatio: editableModel.audioRatio,
            audioCompletionRatio: editableModel.audioCompletionRatio,
            billingMode,
            billingExpr: editableModel.billingExpr,
            modelMultiplier: editableModel.modelMultiplier,
            pluginBillingExpr: editableModel.pluginBillingExpr,
            pluginBillingMultiplier: editableModel.pluginBillingMultiplier,
            requestRuleExpr: editableModel.requestRuleExpr,
          },
          panelDirty: false,
        }
      })
    },
    [draftOptions, savedOptions, onChange, isMobile]
  )

  const columns = useMemo(
    () =>
      buildModelRatioColumns({
        onDelete: handleDelete,
        onRestore: handleRestore,
        onEdit: handleEdit,
        deleteDisabled: filterMode === 'unset',
        taskModelNames,
        pricingIssues,
        t,
      }),
    [
      handleEdit,
      handleDelete,
      handleRestore,
      filterMode,
      t,
      taskModelNames,
      pricingIssues,
    ]
  )

  const ensurePageInRange = useCallback((pageCount: number) => {
    setPagination((prev) =>
      pageCount > 0 && prev.pageIndex >= pageCount
        ? { ...prev, pageIndex: pageCount - 1 }
        : prev
    )
  }, [])

  const { table } = useDataTable({
    data: models,
    columns,
    tableStateStorageKey: MODEL_RATIO_TABLE_STATE_STORAGE_KEY,
    getRowId: (row) => row.name,
    ensurePageInRange,
    sorting,
    columnFilters,
    globalFilter,
    columnVisibility,
    pagination,
    initialPagination: {
      pageIndex: 0,
      pageSize: MODEL_RATIO_DEFAULT_PAGE_SIZE,
    },
    rowSelection,
    enableRowSelection: true,
    onSortingChange: setSorting,
    onColumnFiltersChange: handleColumnFiltersChange,
    onGlobalFilterChange: handleGlobalFilterChange,
    onColumnVisibilityChange: setColumnVisibility,
    onPaginationChange: setPagination,
    onRowSelectionChange: setRowSelection,
    autoResetPageIndex: false,
    globalFilterFn: (row, _columnId, filterValue) => {
      const searchValue = String(filterValue).toLowerCase()
      return row.original.name.toLowerCase().includes(searchValue)
    },
  })

  const persistPricingData = useCallback(
    (data: ModelRatioData, targetNames: string[] = [data.name]) => {
      const updated = applyPricingDraft(draftOptions, data, targetNames)
      for (const [key, value] of Object.entries(updated)) onChange(key, value)
    },
    [draftOptions, onChange]
  )

  const handleBatchCopy = useCallback(async () => {
    if (!editData) {
      toast.error(t('Open a source model first'))
      return
    }

    let sourceData = editData
    if (editorOpen && editorPanelRef.current) {
      const committed = await editorPanelRef.current.commitDraft()
      if (!committed) return
      sourceData = committed
      setEditorState((previous) => ({ ...previous, editData: committed }))
    }

    if (
      sourceData.providerPricesOnly &&
      !sourceData.billingExpr &&
      !sourceData.price &&
      !sourceData.ratio
    ) {
      toast.error(t('Only model prices can be copied to other models.'))
      return
    }

    const targetNames = table
      .getFilteredSelectedRowModel()
      .rows.map((row) => row.original.name)

    if (targetNames.length === 0) {
      toast.error(t('Select at least one target model'))
      return
    }

    // Persist to the source model too, so targets never carry pricing the
    // source itself would lose if the editor draft were abandoned.
    persistPricingData(sourceData, [
      ...new Set([sourceData.name, ...targetNames]),
    ])
    table.resetRowSelection()
    toast.success(
      t('Applied {{name}} pricing to {{count}} models', {
        name: sourceData.name,
        count: targetNames.length,
      })
    )
  }, [editData, editorOpen, persistPricingData, t, table])

  useImperativeHandle(
    ref,
    () => ({
      commitOpenEditor: async () => {
        if (!editorOpen || !editorPanelRef.current) return true
        const data = await editorPanelRef.current.commitDraft()
        if (!data) return false
        persistPricingData(data)
        setEditorState((previous) => ({ ...previous, editData: data }))
        return true
      },
      closeEditor,
    }),
    [editorOpen, persistPricingData, closeEditor]
  )

  const hasRows = table.getRowModel().rows.length > 0

  let emptyStateText = t('No models configured. Use Add model to get started.')
  if (table.getState().globalFilter) {
    emptyStateText = t('No models match your search')
  } else if (table.getState().columnFilters.length > 0) {
    emptyStateText = t('No models match the selected filters')
  } else if (filterMode === 'unset') {
    emptyStateText = candidateModelsLoading
      ? t('Loading...')
      : t('No models with unset prices')
  }

  const editIssues = editData ? pricingIssues.get(editData.name) : undefined
  const editRow = editData
    ? models.find((model) => model.name === editData.name)
    : undefined
  const changedEditRow = editRow?.isDraftChanged ? editRow : undefined
  const scrollHeader =
    changedEditRow || editIssues ? (
      <>
        {changedEditRow && (
          <PriceChangeCard
            row={changedEditRow}
            onUndo={() => handleRestore(changedEditRow.name)}
          />
        )}
        {editIssues && <ModelPricingIssueDetails issues={editIssues} />}
      </>
    ) : undefined

  const onShowAll = () => {
    setToolbarVersion((version) => version + 1)
    table.setColumnFilters([])
    table.setGlobalFilter('')
    table.setPageIndex(0)
  }
  const onReview = () => {
    const model = models.find((row) => pricingIssues.has(row.name))
    if (!model) return
    setToolbarVersion((version) => version + 1)
    setGlobalFilter('')
    table.setColumnFilters([{ id: 'name', value: [PRICE_ATTENTION_FILTER] }])
    table.setPageIndex(0)
    handleEdit(model)
  }
  const onSheetOpenChange = (open: boolean) => {
    setEditorState((previous) => ({ ...previous, sheetOpen: open }))
  }
  return {
    filterMode,
    attentionCount,
    showingAttention,
    toolbarVersion,
    table,
    modeCounts,
    handleAdd,
    hasRows,
    emptyStateText,
    editorOpen,
    editData,
    editorPanelRef,
    scrollHeader,
    pricingEntry,
    pluginVariants: pricingEntry?.plugin_variants,
    usageSchema: pricingEntry?.usage_schema,
    onSave,
    isSaving,
    onEditorDirtyChange: handleEditorDirtyChange,
    isMobile,
    sheetOpen,
    onSheetOpenChange,
    onBatchCopy: handleBatchCopy,
    onShowAll,
    onReview,
    onEdit: handleEdit,
  }
}
