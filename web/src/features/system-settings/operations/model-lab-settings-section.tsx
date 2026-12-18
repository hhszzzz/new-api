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
import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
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
  SelectGroup,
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
import { AdminSelfTestPanel } from '@/features/model-lab/components/admin-self-test-panel'
import { CaseEditorDialog } from '@/features/model-lab/components/case-editor-dialog'
import {
  modelLabCaseTitle,
  modelLabCategoryLabel,
  modelLabEvaluatorLabel,
  modelLabRunStatusLabel,
} from '@/features/model-lab/lib/display'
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

const VISIBILITY_LABELS: Record<ModelLabVisibility, string> = {
  all_authenticated: 'All authenticated users',
  allowed_groups: 'Selected groups only',
  admin_only: 'Admin only',
  disabled: 'Disabled',
}

const ENDPOINT_TYPE_OPTIONS = [
  { value: 'openai', label: 'OpenAI Chat Completions' },
  { value: 'openai-response', label: 'OpenAI Responses' },
  { value: 'anthropic', label: 'Claude Messages' },
  { value: 'gemini', label: 'Gemini GenerateContent' },
] as const

function splitCSV(value: string): string[] {
  return value
    .split(/[\n,]/)
    .map((item) => item.trim())
    .filter(Boolean)
}

function readNumberInputValue(value: string): number {
  return value === '' ? Number.NaN : Number(value)
}

function numberInputValue(value: number): number | '' {
  return Number.isFinite(value) ? value : ''
}

function boundedSettingValue(
  value: number,
  minimum: number,
  maximum: number,
  fallback: number
): number {
  if (!Number.isFinite(value)) return fallback
  return Math.max(minimum, Math.min(maximum, value))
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

  if (!draft && settingsQuery.isError) {
    return (
      <SettingsSection title={t('Model Lab')}>
        <ErrorState
          title={t('Failed to load Model Lab settings')}
          onRetry={() => void settingsQuery.refetch()}
          className='min-h-0 py-6'
        />
      </SettingsSection>
    )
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
                    {modelLabRunStatusLabel(activeTask.status, t)} (
                    {activeTask.processed}/{activeTask.total})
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
                  <Label htmlFor='model-lab-degradation-enabled'>
                    {t('Enable Degradation Test')}
                  </Label>
                  <p className='text-muted-foreground text-xs'>
                    {t('Expose Degradation Test under Resources in sidebar')}
                  </p>
                </div>
                <Switch
                  id='model-lab-degradation-enabled'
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
                  <Label htmlFor='model-lab-fingerprint-enabled'>
                    {t('Enable Fingerprint Detection')}
                  </Label>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Expose Fingerprint Detection under Resources in sidebar'
                    )}
                  </p>
                </div>
                <Switch
                  id='model-lab-fingerprint-enabled'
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
                <Label htmlFor='model-lab-board-visibility'>
                  {t('Inspection Board Visibility')}
                </Label>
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
                  <SelectTrigger
                    id='model-lab-board-visibility'
                    className='w-full'
                  >
                    <SelectValue>
                      {t(VISIBILITY_LABELS[draft.board_visibility])}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {VISIBILITY_OPTIONS.map((opt) => (
                      <SelectItem key={opt} value={opt}>
                        {t(VISIBILITY_LABELS[opt])}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-board-groups'>
                  {t('Board Allowed Groups (comma-separated)')}
                </Label>
                <Input
                  id='model-lab-board-groups'
                  value={boardGroupsText}
                  disabled={draft.board_visibility !== 'allowed_groups'}
                  onChange={(e) => {
                    setBoardGroupsText(e.target.value)
                    markDirty()
                  }}
                  placeholder='default, vip'
                />
              </div>

              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-self-test-visibility'>
                  {t('Online Self-Test Visibility')}
                </Label>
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
                  <SelectTrigger
                    id='model-lab-self-test-visibility'
                    className='w-full'
                  >
                    <SelectValue>
                      {t(VISIBILITY_LABELS[draft.self_test_visibility])}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {VISIBILITY_OPTIONS.map((opt) => (
                      <SelectItem key={opt} value={opt}>
                        {t(VISIBILITY_LABELS[opt])}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-self-test-groups'>
                  {t('Self-Test Allowed Groups (comma-separated)')}
                </Label>
                <Input
                  id='model-lab-self-test-groups'
                  value={selfTestGroupsText}
                  disabled={draft.self_test_visibility !== 'allowed_groups'}
                  onChange={(e) => {
                    setSelfTestGroupsText(e.target.value)
                    markDirty()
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
                <Label htmlFor='model-lab-self-test-cooldown'>
                  {t('Self-Test Cooldown (seconds)')}
                </Label>
                <Input
                  id='model-lab-self-test-cooldown'
                  type='number'
                  min={0}
                  max={600}
                  step={1}
                  value={numberInputValue(draft.self_test_cooldown_seconds)}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_cooldown_seconds: readNumberInputValue(
                        e.target.value
                      ),
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-self-test-max-concurrent'>
                  {t('Max Concurrent Self-Tests / User')}
                </Label>
                <Input
                  id='model-lab-self-test-max-concurrent'
                  type='number'
                  min={1}
                  max={5}
                  step={1}
                  value={numberInputValue(
                    draft.self_test_max_concurrent_per_user
                  )}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_max_concurrent_per_user: readNumberInputValue(
                        e.target.value
                      ),
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-self-test-daily-limit'>
                  {t('Daily Self-Test Limit / User (0 = unlimited)')}
                </Label>
                <Input
                  id='model-lab-self-test-daily-limit'
                  type='number'
                  min={0}
                  max={1000}
                  step={1}
                  value={numberInputValue(draft.self_test_daily_limit_per_user)}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      self_test_daily_limit_per_user: readNumberInputValue(
                        e.target.value
                      ),
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label htmlFor='model-lab-schedule-enabled'>
                  {t('Scheduled Inspection')}
                </Label>
                <Switch
                  id='model-lab-schedule-enabled'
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
                <Label htmlFor='model-lab-schedule-interval'>
                  {t('Schedule Interval (minutes)')}
                </Label>
                <Input
                  id='model-lab-schedule-interval'
                  type='number'
                  min={30}
                  max={10080}
                  step={1}
                  value={numberInputValue(draft.schedule_interval_minutes)}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      schedule_interval_minutes: readNumberInputValue(
                        e.target.value
                      ),
                    }))
                  }
                />
              </div>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-retention-days'>
                  {t('Result Retention (days)')}
                </Label>
                <Input
                  id='model-lab-retention-days'
                  type='number'
                  min={1}
                  max={365}
                  step={1}
                  value={numberInputValue(draft.retention_days)}
                  onChange={(e) =>
                    updateDraft((prev) => ({
                      ...prev,
                      retention_days: readNumberInputValue(e.target.value),
                    }))
                  }
                />
              </div>
            </div>

            <div className='grid gap-4 sm:grid-cols-3'>
              <div className='space-y-1.5'>
                <Label htmlFor='model-lab-fingerprint-samples'>
                  {t('Default Fingerprint Samples (1-3)')}
                </Label>
                <Select
                  value={String(draft.lmfp_samples)}
                  onValueChange={(value) => {
                    const samples = boundedSettingValue(Number(value), 1, 3, 3)
                    updateDraft((prev) => ({
                      ...prev,
                      lmfp_samples: samples,
                      lmfp_strict: samples < 3 ? false : prev.lmfp_strict,
                    }))
                  }}
                >
                  <SelectTrigger
                    id='model-lab-fingerprint-samples'
                    className='w-full'
                  >
                    <SelectValue>
                      {t('{{count}} samples', { count: draft.lmfp_samples })}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {[1, 2, 3].map((count) => (
                      <SelectItem key={count} value={String(count)}>
                        {t('{{count}} samples', { count })}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </div>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label htmlFor='model-lab-fingerprint-strict'>
                  {t('Fingerprint Strict Mode')}
                </Label>
                <Switch
                  id='model-lab-fingerprint-strict'
                  checked={draft.lmfp_strict}
                  disabled={draft.lmfp_samples < 3}
                  onCheckedChange={(checked) =>
                    updateDraft((prev) => ({ ...prev, lmfp_strict: checked }))
                  }
                />
              </div>
              <div className='flex items-center justify-between rounded-lg border px-3 py-2'>
                <Label htmlFor='model-lab-tokenizer-probe'>
                  {t('Enable Tokenizer Probe by Default')}
                </Label>
                <Switch
                  id='model-lab-tokenizer-probe'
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
                <Label htmlFor='model-lab-judge-model'>
                  {t('LLM Judge Model (optional)')}
                </Label>
                <Input
                  id='model-lab-judge-model'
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
                <Label htmlFor='model-lab-judge-group'>
                  {t('LLM Judge Group (optional)')}
                </Label>
                <Input
                  id='model-lab-judge-group'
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
              <Label htmlFor='model-lab-reference-bank-urls'>
                {t(
                  'Custom LMFP Reference Bank URLs (optional, one HTTPS URL per line)'
                )}
              </Label>
              <Textarea
                id='model-lab-reference-bank-urls'
                rows={2}
                value={bankUrlsText}
                onChange={(e) => {
                  setBankUrlsText(e.target.value)
                  markDirty()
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
                  setTargetVisibleGroupsText((prev) => ({
                    ...prev,
                    [targetID]: '',
                  }))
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
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-display-name`}
                      >
                        {t('Display Name')}
                      </Label>
                      <Input
                        id={`model-lab-target-${idx}-display-name`}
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
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-model`}
                      >
                        {t('Model ID')}
                      </Label>
                      <Input
                        id={`model-lab-target-${idx}-model`}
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
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-mode`}
                      >
                        {t('Mode')}
                      </Label>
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
                        <SelectTrigger
                          id={`model-lab-target-${idx}-mode`}
                          className='w-full'
                        >
                          <SelectValue>
                            {target.mode === 'channel'
                              ? t('Channel')
                              : t('Group')}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value='group'>{t('Group')}</SelectItem>
                          <SelectItem value='channel'>
                            {t('Channel')}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className='space-y-1'>
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-${target.mode === 'channel' ? 'channel-id' : 'group'}`}
                      >
                        {target.mode === 'channel'
                          ? t('Channel ID')
                          : t('Group')}
                      </Label>
                      {target.mode === 'channel' ? (
                        <Input
                          id={`model-lab-target-${idx}-channel-id`}
                          type='number'
                          min={1}
                          step={1}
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
                          id={`model-lab-target-${idx}-group`}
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
                    <div className='space-y-1'>
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-endpoint-type`}
                      >
                        {t('Endpoint Type')}
                      </Label>
                      <Select
                        value={target.endpoint_type || 'openai'}
                        onValueChange={(value) =>
                          updateDraft((prev) => {
                            const next = [...prev.inspection_targets]
                            next[idx] = {
                              ...next[idx],
                              endpoint_type: value || 'openai',
                            }
                            return { ...prev, inspection_targets: next }
                          })
                        }
                      >
                        <SelectTrigger
                          id={`model-lab-target-${idx}-endpoint-type`}
                          className='w-full'
                        >
                          <SelectValue>
                            {t(
                              ENDPOINT_TYPE_OPTIONS.find(
                                (opt) =>
                                  opt.value ===
                                  (target.endpoint_type || 'openai')
                              )?.label ?? 'OpenAI Chat Completions'
                            )}
                          </SelectValue>
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {ENDPOINT_TYPE_OPTIONS.map((option) => (
                              <SelectItem
                                key={option.value}
                                value={option.value}
                              >
                                {t(option.label)}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                    </div>
                    <div className='space-y-1'>
                      <Label
                        className='text-xs'
                        htmlFor={`model-lab-target-${idx}-reasoning-effort`}
                      >
                        {t('Reasoning Effort')}
                      </Label>
                      <Input
                        id={`model-lab-target-${idx}-reasoning-effort`}
                        value={target.reasoning_effort}
                        placeholder='low, medium, high'
                        onChange={(e) =>
                          updateDraft((prev) => {
                            const next = [...prev.inspection_targets]
                            next[idx] = {
                              ...next[idx],
                              reasoning_effort: e.target.value,
                            }
                            return { ...prev, inspection_targets: next }
                          })
                        }
                      />
                    </div>
                  </div>

                  <div className='space-y-1'>
                    <Label
                      className='text-xs'
                      htmlFor={`model-lab-target-${idx}-visible-groups`}
                    >
                      {t('Target Visible Groups (comma-separated)')}
                    </Label>
                    <Input
                      id={`model-lab-target-${idx}-visible-groups`}
                      value={
                        targetVisibleGroupsText[
                          targetRowKeys[idx] ?? target.public_id
                        ] ?? (target.visible_groups ?? []).join(', ')
                      }
                      placeholder='default, vip'
                      aria-describedby={`model-lab-target-${idx}-visible-groups-hint`}
                      onChange={(e) => {
                        const rowKey = targetRowKeys[idx] ?? target.public_id
                        setTargetVisibleGroupsText((prev) => ({
                          ...prev,
                          [rowKey]: e.target.value,
                        }))
                        updateDraft((prev) => {
                          const next = [...prev.inspection_targets]
                          next[idx] = {
                            ...next[idx],
                            visible_groups: splitCSV(e.target.value),
                          }
                          return { ...prev, inspection_targets: next }
                        })
                      }}
                    />
                    <p
                      id={`model-lab-target-${idx}-visible-groups-hint`}
                      className='text-muted-foreground text-xs'
                    >
                      {t(
                        'Leave empty to show this target to everyone who can view the board.'
                      )}
                    </p>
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
                      <div className='flex items-center gap-1.5'>
                        <Switch
                          id={`model-lab-target-${idx}-enabled`}
                          checked={target.enabled}
                          onCheckedChange={(checked) =>
                            updateDraft((prev) => {
                              const next = [...prev.inspection_targets]
                              next[idx] = { ...next[idx], enabled: checked }
                              return { ...prev, inspection_targets: next }
                            })
                          }
                        />
                        <Label htmlFor={`model-lab-target-${idx}-enabled`}>
                          {t('Enabled')}
                        </Label>
                      </div>
                    </div>
                    <Button
                      type='button'
                      size='sm'
                      variant='ghost'
                      aria-label={t('Delete')}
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
                        const rowKey = targetRowKeys[idx] ?? target.public_id
                        setTargetVisibleGroupsText((prev) => {
                          const next = { ...prev }
                          delete next[rowKey]
                          return next
                        })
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
            {casesQuery.isError && (
              <ErrorState
                title={t('Failed to load degradation cases')}
                onRetry={() => void casesQuery.refetch()}
                className='min-h-0 py-6'
              />
            )}
            {!casesQuery.isError && casesQuery.isLoading && (
              <div className='space-y-2 py-2' aria-hidden='true'>
                {Array.from({ length: 4 }, (_, index) => (
                  <Skeleton key={index} className='h-10 w-full' />
                ))}
              </div>
            )}
            {!casesQuery.isError &&
              !casesQuery.isLoading &&
              cases.length === 0 && (
                <EmptyState
                  title={t('No degradation cases found')}
                  className='min-h-0 py-6'
                />
              )}
            {!casesQuery.isError &&
              !casesQuery.isLoading &&
              cases.length > 0 && (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('Title')}</TableHead>
                      <TableHead>{t('Category')}</TableHead>
                      <TableHead>{t('Evaluator')}</TableHead>
                      <TableHead>{t('Scope')}</TableHead>
                      <TableHead>{t('Status')}</TableHead>
                      <TableHead className='text-right'>
                        {t('Actions')}
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {cases.map((item) => (
                      <TableRow key={item.id}>
                        <TableCell>
                          <div className='font-medium'>
                            {modelLabCaseTitle(item.title, t)}
                          </div>
                          <div className='text-muted-foreground font-mono text-xs'>
                            {item.case_key}
                          </div>
                        </TableCell>
                        <TableCell>
                          <Badge variant='outline'>
                            {modelLabCategoryLabel(item.category, t)}
                          </Badge>
                        </TableCell>
                        <TableCell className='font-mono text-xs'>
                          {modelLabEvaluatorLabel(item.evaluator_type, t)}
                        </TableCell>
                        <TableCell>
                          <div className='flex flex-wrap gap-1'>
                            {item.include_in_board ? (
                              <Badge variant='secondary'>{t('Board')}</Badge>
                            ) : null}
                            {item.allow_self_test ? (
                              <Badge variant='secondary'>
                                {t('Self-Test')}
                              </Badge>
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
              )}
          </CardContent>
        </Card>

        <AdminSelfTestPanel settings={settingsQuery.data?.settings ?? null} />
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
