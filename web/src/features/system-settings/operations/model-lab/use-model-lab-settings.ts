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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  createModelLabAdminCase,
  deleteModelLabAdminCase,
  getModelLabAdminSettings,
  listModelLabAdminCases,
  refreshModelLabLMFPBank,
  triggerModelLabInspect,
  updateModelLabAdminCase,
  updateModelLabAdminSettings,
} from '@/features/model-lab/api'
import type {
  AdminCasePayload,
  ModelLabCase,
  ModelLabSetting,
} from '@/features/model-lab/types'
import { handleServerError } from '@/lib/handle-server-error'

import {
  ADMIN_SETTINGS_KEY,
  ADMIN_CASES_KEY,
  boundedSettingValue,
  splitCSV,
} from './model-lab-settings-utils'

export function useModelLabSettings() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()

  const settingsQuery = useQuery({
    queryKey: ADMIN_SETTINGS_KEY,
    queryFn: getModelLabAdminSettings,
    retry: false,
  })

  const casesQuery = useQuery({
    queryKey: ADMIN_CASES_KEY,
    queryFn: listModelLabAdminCases,
    retry: false,
  })

  const [draft, setDraft] = useState<ModelLabSetting | null>(null)
  const [boardGroupsText, setBoardGroupsText] = useState('')
  const [selfTestGroupsText, setSelfTestGroupsText] = useState('')
  const [bankUrlsText, setBankUrlsText] = useState('')
  const [isDirty, setIsDirty] = useState(false)
  const editRevision = useRef(0)
  const [targetRowKeys, setTargetRowKeys] = useState<string[]>([])
  const [targetVisibleGroupsText, setTargetVisibleGroupsText] = useState<
    Record<string, string>
  >({})

  const [caseDialogOpen, setCaseDialogOpen] = useState(false)
  const [editingCase, setEditingCase] = useState<ModelLabCase | null>(null)
  const [deletingCase, setDeletingCase] = useState<ModelLabCase | null>(null)

  useEffect(() => {
    if (!settingsQuery.data?.settings) return
    if (isDirty) return
    const next = settingsQuery.data.settings
    // eslint-disable-next-line react/set-state-in-effect -- Hydrate the editable draft from the settings API without overwriting local edits.
    setDraft(next)
    setBoardGroupsText((next.board_allowed_groups ?? []).join(', '))
    setSelfTestGroupsText((next.self_test_allowed_groups ?? []).join(', '))
    setBankUrlsText((next.lmfp_bank_urls ?? []).join('\n'))
    const targets = next.inspection_targets ?? []
    const rowKeys = targets.map(() => crypto.randomUUID())
    setTargetRowKeys(rowKeys)
    setTargetVisibleGroupsText(
      Object.fromEntries(
        targets.map((target, index) => [
          rowKeys[index],
          (target.visible_groups ?? []).join(', '),
        ])
      )
    )
    setIsDirty(false)
  }, [isDirty, settingsQuery.data?.settings])

  const markDirty = () => {
    editRevision.current += 1
    setIsDirty(true)
  }

  const updateDraft = (updater: (prev: ModelLabSetting) => ModelLabSetting) => {
    setDraft((prev) => {
      if (!prev) return prev
      return updater(prev)
    })
    markDirty()
  }

  const saveSettingsMutation = useMutation({
    mutationFn: (request: { payload: ModelLabSetting; revision: number }) =>
      updateModelLabAdminSettings(request.payload),
    onSuccess: (data, request) => {
      queryClient.setQueryData(ADMIN_SETTINGS_KEY, data)
      if (request.revision === editRevision.current) setIsDirty(false)
      toast.success(t('Model Lab settings saved'))
      void queryClient.invalidateQueries({ queryKey: ['model-lab'] })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save Model Lab settings'))
    },
  })

  const refreshBankMutation = useMutation({
    mutationFn: refreshModelLabLMFPBank,
    onSuccess: () => {
      toast.success(t('Reference bank refreshed'))
      void queryClient.invalidateQueries({ queryKey: ADMIN_SETTINGS_KEY })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to refresh reference bank'))
    },
  })

  const inspectMutation = useMutation({
    mutationFn: (suite: 'all' | 'degradation' | 'fingerprint') =>
      triggerModelLabInspect(suite),
    onSuccess: (data) => {
      toast.success(
        t('Inspection task queued ({{taskId}})', { taskId: data.task_id })
      )
      void queryClient.invalidateQueries({ queryKey: ADMIN_SETTINGS_KEY })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to trigger inspection'))
    },
  })

  const saveCaseMutation = useMutation({
    mutationFn: (params: { payload: AdminCasePayload; id?: number }) =>
      params.id
        ? updateModelLabAdminCase(params.id, params.payload)
        : createModelLabAdminCase(params.payload),
    onSuccess: () => {
      toast.success(t('Degradation case saved'))
      setCaseDialogOpen(false)
      setEditingCase(null)
      void queryClient.invalidateQueries({ queryKey: ADMIN_CASES_KEY })
      void queryClient.invalidateQueries({ queryKey: ['model-lab', 'cases'] })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to save case'))
    },
  })

  const deleteCaseMutation = useMutation({
    mutationFn: (id: number) => deleteModelLabAdminCase(id),
    onSuccess: () => {
      toast.success(t('Degradation case deleted'))
      setDeletingCase(null)
      void queryClient.invalidateQueries({ queryKey: ADMIN_CASES_KEY })
      void queryClient.invalidateQueries({ queryKey: ['model-lab', 'cases'] })
    },
    onError: (err) => {
      handleServerError(err, t('Failed to delete case'))
    },
  })

  const bankStatus = settingsQuery.data?.bank_status
  const activeTask = settingsQuery.data?.active_task

  const handleSaveSettings = () => {
    if (!draft || saveSettingsMutation.isPending) return
    const integerSettings = [
      draft.self_test_cooldown_seconds,
      draft.self_test_max_concurrent_per_user,
      draft.self_test_daily_limit_per_user,
      draft.schedule_interval_minutes,
      draft.retention_days,
    ]
    if (!integerSettings.every(Number.isInteger)) {
      toast.error(
        t('Numeric settings must be whole numbers within the displayed ranges.')
      )
      return
    }
    if (
      draft.inspection_targets.some(
        (target) =>
          target.mode === 'channel' &&
          (!Number.isSafeInteger(target.channel_id) || target.channel_id <= 0)
      )
    ) {
      toast.error(t('Enter a valid channel ID.'))
      return
    }
    saveSettingsMutation.mutate({
      revision: editRevision.current,
      payload: {
        ...draft,
        self_test_cooldown_seconds: boundedSettingValue(
          draft.self_test_cooldown_seconds,
          0,
          600,
          0
        ),
        self_test_max_concurrent_per_user: boundedSettingValue(
          draft.self_test_max_concurrent_per_user,
          1,
          5,
          1
        ),
        self_test_daily_limit_per_user: boundedSettingValue(
          draft.self_test_daily_limit_per_user,
          0,
          1000,
          0
        ),
        schedule_interval_minutes: boundedSettingValue(
          draft.schedule_interval_minutes,
          30,
          10080,
          360
        ),
        retention_days: boundedSettingValue(draft.retention_days, 1, 365, 30),
        lmfp_samples: boundedSettingValue(draft.lmfp_samples, 1, 3, 3),
        lmfp_strict: draft.lmfp_strict && draft.lmfp_samples >= 3,
        inspection_targets: (draft.inspection_targets ?? []).map(
          (target, index) => ({
            ...target,
            visible_groups: splitCSV(
              targetVisibleGroupsText[
                targetRowKeys[index] ?? target.public_id
              ] ?? (target.visible_groups ?? []).join(', ')
            ),
          })
        ),
        board_allowed_groups: splitCSV(boardGroupsText),
        self_test_allowed_groups: splitCSV(selfTestGroupsText),
        lmfp_bank_urls: splitCSV(bankUrlsText),
      },
    })
  }

  return {
    draft,
    settingsQuery,
    casesQuery,
    handleSaveSettings,
    saveSettingsMutation,
    isDirty,
    refreshBankMutation,
    inspectMutation,
    updateDraft,
    boardGroupsText,
    setBoardGroupsText,
    markDirty,
    selfTestGroupsText,
    setSelfTestGroupsText,
    bankUrlsText,
    setBankUrlsText,
    setTargetRowKeys,
    setTargetVisibleGroupsText,
    targetRowKeys,
    targetVisibleGroupsText,
    setEditingCase,
    setCaseDialogOpen,
    setDeletingCase,
    editingCase,
    caseDialogOpen,
    saveCaseMutation,
    deletingCase,
    deleteCaseMutation,
    bankStatus,
    activeTask,
  }
}
export type ModelLabSettingsEditor = Omit<
  ReturnType<typeof useModelLabSettings>,
  'draft'
> & { draft: ModelLabSetting }
