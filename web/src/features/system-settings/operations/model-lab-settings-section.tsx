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
import {
  Database,
  Edit,
  Loader2,
  Play,
  Plus,
  RefreshCw,
  Save,
  Trash2,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { Textarea } from '@/components/ui/textarea'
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
import { CaseEditorDialog } from '@/features/model-lab/components/case-editor-dialog'
import type {
  AdminCasePayload,
  InspectionTarget,
  ModelLabCase,
  ModelLabSetting,
  ModelLabVisibility,
} from '@/features/model-lab/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'

const ADMIN_SETTINGS_KEY = ['model-lab', 'admin-settings'] as const
const ADMIN_CASES_KEY = ['model-lab', 'admin-cases'] as const

const VISIBILITY_OPTIONS: ModelLabVisibility[] = [
  'all_authenticated',
  'allowed_groups',
  'admin_only',
  'disabled',
]

function splitCSV(value: string): string[] {
  return value
    .split(/[\n,]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function createEmptyTarget(publicID: string): InspectionTarget {
  return {
    public_id: publicID,
    display_name: '',
    model: '',
    reasoning_effort: '',
    endpoint_type: 'openai',
    mode: 'group',
    group: 'default',
    channel_id: 0,
    suites: ['degradation', 'fingerprint'],
    visible_groups: [],
    enabled: true,
  }
}

export function ModelLabSettingsSection() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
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
  const [targetRowKeys, setTargetRowKeys] = useState<string[]>([])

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
    setTargetRowKeys(
      (next.inspection_targets ?? []).map(() => crypto.randomUUID())
    )
    setIsDirty(false)
  }, [isDirty, settingsQuery.data?.settings])

  const updateDraft = (updater: (prev: ModelLabSetting) => ModelLabSetting) => {
    setDraft((prev) => {
      if (!prev) return prev
      return updater(prev)
    })
    setIsDirty(true)
  }

  const saveSettingsMutation = useMutation({
    mutationFn: (payload: ModelLabSetting) =>
      updateModelLabAdminSettings(payload),
    onSuccess: (data) => {
      queryClient.setQueryData(ADMIN_SETTINGS_KEY, data)
      setIsDirty(false)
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

  const handleSaveSettings = () => {
    if (!draft || saveSettingsMutation.isPending) return
    saveSettingsMutation.mutate({
      ...draft,
      board_allowed_groups: splitCSV(boardGroupsText),
      self_test_allowed_groups: splitCSV(selfTestGroupsText),
      lmfp_bank_urls: splitCSV(bankUrlsText),
    })
  }

  if (settingsQuery.isLoading || !draft) {
    return (
      <SettingsSection title={t('Model Lab')}>
        <div className='space-y-4'>
          <Skeleton className='h-24 w-full rounded-xl' />
          <Skeleton className='h-72 w-full rounded-xl' />
        </div>
      </SettingsSection>
    )
  }

  if (settingsQuery.isError) {
    return (
      <SettingsSection title={t('Model Lab')}>
        <div className='border-destructive/30 bg-destructive/5 text-destructive rounded-xl border p-4 text-sm'>
          {t('Failed to load Model Lab settings')}
        </div>
      </SettingsSection>
    )
  }

  const bankStatus = settingsQuery.data?.bank_status
  const activeTask = settingsQuery.data?.active_task
  const cases = casesQuery.data ?? []

  return (
    <SettingsSection title={t('Model Lab')}>
      <SettingsPageFormActions
        onSave={handleSaveSettings}
        isSaving={saveSettingsMutation.isPending}
        isSaveDisabled={!isDirty}
        saveLabel='Save Model Lab settings'
      />

      <div className='space-y-6'>
        {/* Runtime status & quick actions */}
        <div className='grid gap-4 md:grid-cols-2'>
          <Card>
            <CardHeader className='pb-3'>
              <div className='flex items-center justify-between gap-2'>
                <div className='flex items-center gap-2'>
                  <Database className='text-muted-foreground size-4' />
                  <CardTitle className='text-sm'>
                    {t('LMFP Reference Bank')}
                  </CardTitle>
                </div>
                <Button
                  size='sm'
                  variant='outline'
                  disabled={refreshBankMutation.isPending}
                  onClick={() => refreshBankMutation.mutate()}
                >
                  {refreshBankMutation.isPending ? (
                    <Loader2 className='mr-1.5 size-3.5 animate-spin' />
                  ) : (
                    <RefreshCw className='mr-1.5 size-3.5' />
                  )}
                  {t('Refresh Bank')}
                </Button>
              </div>
              <CardDescription>
                {bankStatus?.built_at
                  ? t('Bank built at {{time}}', { time: bankStatus.built_at })
                  : t(
                      'Not loaded yet — will download automatically on first run'
                    )}
              </CardDescription>
            </CardHeader>
            <CardContent className='space-y-1 text-xs'>
              <div className='flex items-center gap-2'>
                <Badge variant={bankStatus?.loaded ? 'default' : 'secondary'}>
                  {bankStatus?.loaded ? t('Loaded') : t('Unloaded')}
                </Badge>
                {bankStatus?.cache_size_bytes ? (
                  <span className='text-muted-foreground'>
                    {formatNumber(
                      Math.round(bankStatus.cache_size_bytes / 1024),
                      locale
                    )}{' '}
                    KB
                  </span>
                ) : null}
              </div>
              {bankStatus?.last_error ? (
                <p className='text-destructive'>{bankStatus.last_error}</p>
              ) : null}
            </CardContent>
          </Card>

          <Card>
            <CardHeader className='pb-3'>
              <div className='flex items-center justify-between gap-2'>
                <CardTitle className='text-sm'>
                  {t('Site Inspection Runner')}
                </CardTitle>
                {activeTask ? (
                  <Badge variant='secondary'>
                    {activeTask.status} ({activeTask.processed}/
                    {activeTask.total})
                  </Badge>
                ) : null}
              </div>
              <CardDescription>
                {t(
                  'Trigger an immediate background inspection task for configured targets.'
                )}
              </CardDescription>
            </CardHeader>
            <CardContent className='flex flex-wrap gap-2'>
              <Button
                size='sm'
                disabled={inspectMutation.isPending}
                onClick={() => inspectMutation.mutate('all')}
              >
                <Play className='mr-1.5 size-3.5' />
                {t('Inspect All')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                disabled={inspectMutation.isPending}
                onClick={() => inspectMutation.mutate('degradation')}
              >
                {t('Inspect Degradation')}
              </Button>
              <Button
                size='sm'
                variant='outline'
                disabled={inspectMutation.isPending}
                onClick={() => inspectMutation.mutate('fingerprint')}
              >
                {t('Inspect Fingerprint')}
              </Button>
            </CardContent>
          </Card>
        </div>

        {/* Module toggles & visibility */}
        <Card>
          <CardHeader>
            <CardTitle className='text-base'>
              {t('Modules & Access Policy')}
            </CardTitle>
            <CardDescription>
              {t(
                'Control sidebar visibility and permissions for Degradation Test and Fingerprint Detection.'
              )}
            </CardDescription>
          </CardHeader>
          <CardContent className='space-y-4'>
            <div className='grid gap-4 md:grid-cols-2'>
              <div className='flex items-center justify-between rounded-lg border p-3'>
                <div>
                  <Label>{t('Enable Degradation Test')}</Label>
                  <p className='text-muted-foreground text-xs'>
                    {t('Expose Degradation Test under Resources in sidebar')}
                  </p>
                </div>
                <Switch
                  checked={draft.degradation_enabled}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({
                      ...prev,
                      degradation_enabled: checked,
                    }))
                  }
                />
              </div>
              <div className='flex items-center justify-between rounded-lg border p-3'>
                <div>
                  <Label>{t('Enable Fingerprint Detection')}</Label>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Expose Fingerprint Detection under Resources in sidebar'
                    )}
                  </p>
                </div>
                <Switch
                  checked={draft.fingerprint_enabled}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({
                      ...prev,
                      fingerprint_enabled: checked,
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 md:grid-cols-2'>
              <div className='space-y-1.5'>
                <Label>{t('Inspection Board Visibility')}</Label>
                <Select
                  value={draft.board_visibility}
                  onValueChange={(val) =>
                    updateDraft((prev) => ({
                      ...prev,
                      board_visibility:
                        (val as ModelLabVisibility) || 'all_authenticated',
                    }))
                  }
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {VISIBILITY_OPTIONS.map((opt) => (
                      <SelectItem key={opt} value={opt}>
                        {opt}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1.5'>
                <Label>{t('Board Allowed Groups (comma-separated)')}</Label>
                <Input
                  value={boardGroupsText}
                  disabled={draft.board_visibility !== 'allowed_groups'}
                  onChange={(e) => {
                    setBoardGroupsText(e.target.value)
                    setIsDirty(true)
                  }}
                  placeholder='default, vip'
                />
              </div>

              <div className='space-y-1.5'>
                <Label>{t('Online Self-Test Visibility')}</Label>
                <Select
                  value={draft.self_test_visibility}
                  onValueChange={(val) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_visibility:
                        (val as ModelLabVisibility) || 'all_authenticated',
                    }))
                  }
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {VISIBILITY_OPTIONS.map((opt) => (
                      <SelectItem key={opt} value={opt}>
                        {opt}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1.5'>
                <Label>{t('Self-Test Allowed Groups (comma-separated)')}</Label>
                <Input
                  value={selfTestGroupsText}
                  disabled={draft.self_test_visibility !== 'allowed_groups'}
                  onChange={(e) => {
                    setSelfTestGroupsText(e.target.value)
                    setIsDirty(true)
                  }}
                  placeholder='default, vip'
                />
              </div>
            </div>
          </CardContent>
        </Card>

        {/* Self-test guardrails, scheduling, fingerprint & judge */}
        <Card>
          <CardHeader>
            <CardTitle className='text-base'>
              {t('Rate Limits, Schedule & Probe Defaults')}
            </CardTitle>
          </CardHeader>
          <CardContent className='space-y-4'>
            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='space-y-1.5'>
                <Label>{t('Self-Test Cooldown (seconds)')}</Label>
                <Input
                  type='number'
                  min={0}
                  value={draft.self_test_cooldown_seconds}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_cooldown_seconds: Number(e.target.value) || 0,
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label>{t('Max Concurrent Self-Tests / User')}</Label>
                <Input
                  type='number'
                  min={1}
                  max={10}
                  value={draft.self_test_max_concurrent_per_user}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_max_concurrent_per_user:
                        Number(e.target.value) || 1,
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label>
                  {t('Daily Self-Test Limit / User (0 = unlimited)')}
                </Label>
                <Input
                  type='number'
                  min={0}
                  value={draft.self_test_daily_limit_per_user}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_daily_limit_per_user:
                        Number(e.target.value) || 0,
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label>{t('Scheduled Inspection')}</Label>
                <Switch
                  checked={draft.schedule_enabled}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({
                      ...prev,
                      schedule_enabled: checked,
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label>{t('Schedule Interval (minutes)')}</Label>
                <Input
                  type='number'
                  min={15}
                  value={draft.schedule_interval_minutes}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      schedule_interval_minutes: Number(e.target.value) || 360,
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label>{t('Result Retention (days)')}</Label>
                <Input
                  type='number'
                  min={1}
                  max={365}
                  value={draft.retention_days}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      retention_days: Number(e.target.value) || 30,
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='space-y-1.5'>
                <Label>{t('Default Fingerprint Samples (1-5)')}</Label>
                <Input
                  type='number'
                  min={1}
                  max={5}
                  value={draft.lmfp_samples}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      lmfp_samples: Math.max(
                        1,
                        Math.min(5, Number(e.target.value) || 3)
                      ),
                    }))
                  }
                />
              </div>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label>{t('Fingerprint Strict Mode')}</Label>
                <Switch
                  checked={draft.lmfp_strict}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({ ...prev, lmfp_strict: checked }))
                  }
                />
              </div>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label>{t('Enable Tokenizer Probe by Default')}</Label>
                <Switch
                  checked={draft.tokenizer_probe_enabled}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({
                      ...prev,
                      tokenizer_probe_enabled: checked,
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 md:grid-cols-2'>
              <div className='space-y-1.5'>
                <Label>{t('LLM Judge Model (optional)')}</Label>
                <Input
                  value={draft.judge_model}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      judge_model: e.target.value,
                    }))
                  }
                  placeholder='gpt-4o-mini'
                />
              </div>
              <div className='space-y-1.5'>
                <Label>{t('LLM Judge Group (optional)')}</Label>
                <Input
                  value={draft.judge_group}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      judge_group: e.target.value,
                    }))
                  }
                  placeholder='default'
                />
              </div>
            </div>

            <div className='space-y-1.5'>
              <Label>
                {t(
                  'Custom LMFP Reference Bank URLs (optional, one HTTPS URL per line)'
                )}
              </Label>
              <Textarea
                rows={2}
                value={bankUrlsText}
                onChange={(e) => {
                  setBankUrlsText(e.target.value)
                  setIsDirty(true)
                }}
                placeholder='https://lm.ikale.io/data.bin'
              />
            </div>
          </CardContent>
        </Card>

        {/* Inspection Targets */}
        <Card>
          <CardHeader>
            <div className='flex items-center justify-between gap-2'>
              <div>
                <CardTitle className='text-base'>
                  {t('Site Inspection Targets')}
                </CardTitle>
                <CardDescription>
                  {t(
                    'Models and channels inspected on schedule or manually to populate the public board.'
                  )}
                </CardDescription>
              </div>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={() => {
                  const targetID = `target-${crypto.randomUUID()}`
                  updateDraft((prev) => ({
                    ...prev,
                    inspection_targets: [
                      ...(prev.inspection_targets ?? []),
                      createEmptyTarget(targetID),
                    ],
                  }))
                  setTargetRowKeys((prev) => [...prev, targetID])
                }}
              >
                <Plus className='mr-1.5 size-4' />
                {t('Add Target')}
              </Button>
            </div>
          </CardHeader>
          <CardContent className='space-y-3'>
            {(draft.inspection_targets ?? []).length === 0 ? (
              <p className='text-muted-foreground text-sm'>
                {t('No inspection targets configured yet.')}
              </p>
            ) : (
              (draft.inspection_targets ?? []).map((target, idx) => (
                <div
                  key={targetRowKeys[idx] ?? target.public_id}
                  className='space-y-3 rounded-lg border p-3'
                >
                  <div className='grid gap-3 md:grid-cols-4'>
                    <div className='space-y-1'>
                      <Label className='text-xs'>{t('Display Name')}</Label>
                      <Input
                        value={target.display_name}
                        placeholder='Claude Sonnet'
                        onChange={(e) =>
                          updateDraft((prev) => {
                            const next = [...prev.inspection_targets]
                            next[idx] = {
                              ...next[idx],
                              display_name: e.target.value,
                            }
                            return { ...prev, inspection_targets: next }
                          })
                        }
                      />
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-xs'>{t('Model ID')}</Label>
                      <Input
                        value={target.model}
                        placeholder='gpt-4o'
                        onChange={(e) =>
                          updateDraft((prev) => {
                            const next = [...prev.inspection_targets]
                            next[idx] = { ...next[idx], model: e.target.value }
                            return { ...prev, inspection_targets: next }
                          })
                        }
                      />
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-xs'>{t('Mode')}</Label>
                      <Select
                        value={target.mode}
                        onValueChange={(val) =>
                          updateDraft((prev) => {
                            const next = [...prev.inspection_targets]
                            next[idx] = {
                              ...next[idx],
                              mode: val === 'channel' ? 'channel' : 'group',
                            }
                            return { ...prev, inspection_targets: next }
                          })
                        }
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value='group'>group</SelectItem>
                          <SelectItem value='channel'>channel</SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className='space-y-1'>
                      <Label className='text-xs'>
                        {target.mode === 'channel'
                          ? t('Channel ID')
                          : t('Group')}
                      </Label>
                      {target.mode === 'channel' ? (
                        <Input
                          type='number'
                          value={target.channel_id || ''}
                          onChange={(e) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              next[idx] = {
                                ...next[idx],
                                channel_id: Number(e.target.value) || 0,
                              }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                      ) : (
                        <Input
                          value={target.group}
                          placeholder='default'
                          onChange={(e) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              next[idx] = {
                                ...next[idx],
                                group: e.target.value,
                              }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                      )}
                    </div>
                  </div>

                  <div className='flex flex-wrap items-center justify-between gap-3'>
                    <div className='flex flex-wrap items-center gap-4 text-xs'>
                      <label className='flex items-center gap-1.5'>
                        <Checkbox
                          checked={target.suites.includes('degradation')}
                          onCheckedChange={(checked) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              const set = new Set(next[idx].suites)
                              if (checked) set.add('degradation')
                              else set.delete('degradation')
                              next[idx] = { ...next[idx], suites: [...set] }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                        {t('Degradation Test')}
                      </label>
                      <label className='flex items-center gap-1.5'>
                        <Checkbox
                          checked={target.suites.includes('fingerprint')}
                          onCheckedChange={(checked) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              const set = new Set(next[idx].suites)
                              if (checked) set.add('fingerprint')
                              else set.delete('fingerprint')
                              next[idx] = { ...next[idx], suites: [...set] }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                        {t('Fingerprint Detection')}
                      </label>
                      <label className='flex items-center gap-1.5'>
                        <Switch
                          checked={target.enabled}
                          onCheckedChange={(checked) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              next[idx] = { ...next[idx], enabled: checked }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                        {t('Enabled')}
                      </label>
                    </div>
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      onClick={() => {
                        updateDraft((prev) => ({
                          ...prev,
                          inspection_targets: prev.inspection_targets.filter(
                            (_, i) => i !== idx
                          ),
                        }))
                        setTargetRowKeys((prev) =>
                          prev.filter((_, i) => i !== idx)
                        )
                      }}
                    >
                      <Trash2 className='text-destructive size-4' />
                    </Button>
                  </div>
                </div>
              ))
            )}

            <div className='flex justify-end pt-2'>
              <Button
                type='button'
                disabled={!isDirty || saveSettingsMutation.isPending}
                onClick={handleSaveSettings}
              >
                {saveSettingsMutation.isPending ? (
                  <Loader2 className='mr-1.5 size-4 animate-spin' />
                ) : (
                  <Save className='mr-1.5 size-4' />
                )}
                {t('Save Model Lab settings')}
              </Button>
            </div>
          </CardContent>
        </Card>

        {/* Degradation Cases CRUD */}
        <Card>
          <CardHeader>
            <div className='flex items-center justify-between gap-2'>
              <div>
                <CardTitle className='text-base'>
                  {t('Degradation Benchmark Cases')}
                </CardTitle>
                <CardDescription>
                  {t(
                    'Built-in and custom questions used for degradation testing. Built-in cases can be customized or disabled.'
                  )}
                </CardDescription>
              </div>
              <Button
                type='button'
                size='sm'
                onClick={() => {
                  setEditingCase(null)
                  setCaseDialogOpen(true)
                }}
              >
                <Plus className='mr-1.5 size-4' />
                {t('New Case')}
              </Button>
            </div>
          </CardHeader>
          <CardContent className='overflow-x-auto'>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('Title')}</TableHead>
                  <TableHead>{t('Category')}</TableHead>
                  <TableHead>{t('Evaluator')}</TableHead>
                  <TableHead>{t('Scope')}</TableHead>
                  <TableHead>{t('Status')}</TableHead>
                  <TableHead className='text-right'>{t('Actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {cases.map((item) => (
                  <TableRow key={item.id}>
                    <TableCell>
                      <div className='font-medium'>{item.title}</div>
                      <div className='text-muted-foreground font-mono text-xs'>
                        {item.case_key}
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant='outline'>{item.category}</Badge>
                    </TableCell>
                    <TableCell className='font-mono text-xs'>
                      {item.evaluator_type}
                    </TableCell>
                    <TableCell>
                      <div className='flex flex-wrap gap-1'>
                        {item.include_in_board ? (
                          <Badge variant='secondary'>{t('Board')}</Badge>
                        ) : null}
                        {item.allow_self_test ? (
                          <Badge variant='secondary'>{t('Self-Test')}</Badge>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant={item.enabled ? 'default' : 'outline'}>
                        {item.enabled ? t('Enabled') : t('Disabled')}
                      </Badge>
                    </TableCell>
                    <TableCell className='text-right'>
                      <div className='flex justify-end gap-1'>
                        <Button
                          size='icon'
                          variant='ghost'
                          aria-label={t('Edit')}
                          onClick={() => {
                            setEditingCase(item)
                            setCaseDialogOpen(true)
                          }}
                        >
                          <Edit className='size-4' />
                        </Button>
                        {item.source !== 'builtin' ? (
                          <Button
                            size='icon'
                            variant='ghost'
                            aria-label={t('Delete')}
                            onClick={() => setDeletingCase(item)}
                          >
                            <Trash2 className='text-destructive size-4' />
                          </Button>
                        ) : null}
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      </div>

      <CaseEditorDialog
        key={`${editingCase?.id ?? 'new'}-${caseDialogOpen ? 'open' : 'closed'}`}
        open={caseDialogOpen}
        editingCase={editingCase}
        saving={saveCaseMutation.isPending}
        onOpenChange={setCaseDialogOpen}
        onSave={(payload, id) => saveCaseMutation.mutate({ payload, id })}
      />

      <ConfirmDialog
        open={deletingCase !== null}
        onOpenChange={(open) => {
          if (!open) setDeletingCase(null)
        }}
        title={t('Delete Degradation Case')}
        desc={t('This custom degradation case will be permanently removed.')}
        destructive
        isLoading={deleteCaseMutation.isPending}
        handleConfirm={() => {
          if (deletingCase) deleteCaseMutation.mutate(deletingCase.id)
        }}
      />
    </SettingsSection>
  )
}
