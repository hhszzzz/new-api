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
import { getRouteApi } from '@tanstack/react-router'
import {
  Filter,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Unlink,
} from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ClientMultiSelect } from '@/components/client-multi-select'
import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { JsonCodeEditor } from '@/components/json-code-editor'
import { StatusBadge } from '@/components/status-badge'
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  createChannelAggregate,
  deleteChannelAggregate,
  detachChannelsFromAggregates,
  getChannelAggregateChannels,
  getChannelAggregates,
  updateChannelAggregate,
} from '../../api'
import { channelsQueryKeys } from '../../lib'
import type {
  ChannelAggregate,
  ChannelAggregateBalanceMode,
  ChannelAggregateInput,
} from '../../types'
import { ChannelUserRateLimitEditor } from '../channel-user-rate-limit-editor'
import { useChannels } from '../channels-provider'

type Props = { open: boolean; onOpenChange: (open: boolean) => void }
const route = getRouteApi('/_authenticated/channels/')

type ClientPolicyValue = {
  mode: 'unrestricted' | 'allow' | 'deny'
  clients: string[]
}

const emptyForm: ChannelAggregateInput = {
  name: '',
  base_url: '',
  remark: '',
  balance_mode: 'sum',
  rpm_limit: null,
  concurrency_limit: null,
  user_rate_limits: [],
  proxy: '',
  client_policy: '',
  header_override: '',
}

function parseClientPolicy(raw: string): ClientPolicyValue {
  if (!raw?.trim()) {
    return { mode: 'unrestricted', clients: [] }
  }
  try {
    const parsed = JSON.parse(raw) as Partial<ClientPolicyValue>
    if (
      parsed &&
      (parsed.mode === 'allow' ||
        parsed.mode === 'deny' ||
        parsed.mode === 'unrestricted')
    ) {
      return {
        mode: parsed.mode,
        clients: Array.isArray(parsed.clients) ? parsed.clients : [],
      }
    }
  } catch {
    // ignore malformed json
  }
  return { mode: 'unrestricted', clients: [] }
}

function serializeClientPolicy(policy: ClientPolicyValue): string {
  if (policy.mode === 'unrestricted' && policy.clients.length === 0) {
    return ''
  }
  return JSON.stringify(policy)
}

export function ChannelAggregatesDialog(props: Props) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const navigate = route.useNavigate()
  const {
    currentAggregateId,
    setCurrentAggregateId,
    setPrefillAggregateId,
    setOpen,
  } = useChannels()
  const currentUser = useAuthStore((state) => state.auth.user)
  const canEditSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )

  const query = useQuery({
    queryKey: channelsQueryKeys.aggregates(),
    queryFn: async () => {
      const response = await getChannelAggregates()
      if (!response.success) {
        throw new Error(response.message || t('Failed to load'))
      }
      return response
    },
    enabled: props.open,
  })

  const [form, setForm] = useState<ChannelAggregateInput>(emptyForm)
  const [editingId, setEditingId] = useState<number | null>(null)
  const [activeTab, setActiveTab] = useState<string>('general')
  const [searchKeyword, setSearchKeyword] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<ChannelAggregate | null>(
    null
  )

  const childrenQuery = useQuery({
    queryKey: [...channelsQueryKeys.aggregates(), editingId, 'channels'],
    queryFn: async () => {
      if (!editingId) return []
      const res = await getChannelAggregateChannels(editingId)
      if (!res.success) {
        throw new Error(res.message || t('Failed to load'))
      }
      return res.data ?? []
    },
    enabled: props.open && Boolean(editingId),
  })

  const clientPolicy = useMemo(
    () => parseClientPolicy(form.client_policy),
    [form.client_policy]
  )
  let clientPolicyModeLabel = t('Unrestricted')
  if (clientPolicy.mode === 'allow') clientPolicyModeLabel = t('Allow List')
  else if (clientPolicy.mode === 'deny') clientPolicyModeLabel = t('Deny List')

  const beginEdit = (aggregate: ChannelAggregate) => {
    setEditingId(aggregate.id)
    setForm({
      name: aggregate.name,
      base_url: aggregate.base_url,
      remark: aggregate.remark,
      balance_mode: aggregate.balance_mode || 'sum',
      rpm_limit: aggregate.rpm_limit ?? null,
      concurrency_limit: aggregate.concurrency_limit ?? null,
      user_rate_limits: aggregate.user_rate_limits ?? [],
      proxy: aggregate.proxy || '',
      client_policy: aggregate.client_policy || '',
      header_override: aggregate.header_override || '',
    })
  }

  const [prevOpenAndTarget, setPrevOpenAndTarget] = useState<string>('')
  const openTargetKey = `${props.open}:${currentAggregateId ?? ''}:${query.data?.data?.length ?? 0}`
  if (props.open && currentAggregateId && prevOpenAndTarget !== openTargetKey) {
    const target = (query.data?.data ?? []).find(
      (item) => item.id === currentAggregateId
    )
    if (target) {
      setPrevOpenAndTarget(openTargetKey)
      beginEdit(target)
      setCurrentAggregateId(null)
    }
  }

  const mutation = useMutation({
    mutationFn: async () => {
      if (!canEditSensitive) {
        throw new Error(
          t('You do not have permission to edit sensitive channel settings.')
        )
      }
      const headerOverride = form.header_override.trim()
      if (headerOverride) {
        let parsed: unknown
        try {
          parsed = JSON.parse(headerOverride)
        } catch {
          throw new Error(t('Header override must be a valid JSON object'))
        }
        if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
          throw new Error(t('Header override must be a valid JSON object'))
        }
      }
      for (const value of [form.rpm_limit, form.concurrency_limit]) {
        if (
          value != null &&
          (!Number.isInteger(value) || value < 1 || value > 2147483647)
        ) {
          throw new Error(
            t('Rate limits must be whole numbers between 1 and 2147483647')
          )
        }
      }
      for (const limit of form.user_rate_limits ?? []) {
        for (const value of [limit.rpm_limit, limit.concurrency_limit]) {
          if (
            value != null &&
            (!Number.isInteger(value) || value < 1 || value > 2147483647)
          ) {
            throw new Error(
              t('Rate limits must be whole numbers between 1 and 2147483647')
            )
          }
        }
        if (
          limit.rpm_limit == null &&
          limit.concurrency_limit == null &&
          (limit.priority ?? 0) === 0
        ) {
          throw new Error(
            t(
              'Each user override needs RPM, concurrency, or a non-zero priority'
            )
          )
        }
      }
      const payload: ChannelAggregateInput = {
        name: form.name.trim(),
        base_url: form.base_url.trim(),
        remark: form.remark.trim(),
        balance_mode: form.balance_mode || 'sum',
        rpm_limit: form.rpm_limit ?? null,
        concurrency_limit: form.concurrency_limit ?? null,
        user_rate_limits: form.user_rate_limits ?? [],
        proxy: form.proxy.trim(),
        client_policy: form.client_policy.trim(),
        header_override: headerOverride,
      }
      if (!payload.name) throw new Error(t('Aggregate name is required'))
      if (editingId) return updateChannelAggregate(editingId, payload)
      return createChannelAggregate(payload)
    },
    onSuccess: (response) => {
      if (!response.success) {
        toast.error(response.message || t('Operation failed'))
        return
      }
      toast.success(
        editingId
          ? t('Channel aggregate updated')
          : t('Channel aggregate created')
      )
      setForm(emptyForm)
      setEditingId(null)
      setActiveTab('general')
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.aggregates(),
      })
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    },
    onError: (error: Error) =>
      toast.error(error.message || t('Operation failed')),
  })

  const deleteMutation = useMutation({
    mutationFn: (id: number) => {
      if (!canEditSensitive) {
        throw new Error(
          t('You do not have permission to edit sensitive channel settings.')
        )
      }
      return deleteChannelAggregate(id)
    },
    onSuccess: (response) => {
      if (!response.success) {
        toast.error(response.message || t('Operation failed'))
        return
      }
      toast.success(t('Aggregate detached; child channels were kept'))
      if (deleteTarget && editingId === deleteTarget.id) {
        setEditingId(null)
        setForm(emptyForm)
      }
      setDeleteTarget(null)
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.aggregates(),
      })
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    },
    onError: (error: Error) =>
      toast.error(error.message || t('Operation failed')),
  })

  const detachChildMutation = useMutation({
    mutationFn: (channelId: number) =>
      detachChannelsFromAggregates({ ids: [channelId] }),
    onSuccess: (response) => {
      if (!response.success) {
        toast.error(response.message || t('Failed to detach channel'))
        return
      }
      toast.success(t('Channel detached from aggregate'))
      queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.aggregates(),
      })
      queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    },
  })

  const [prevOpen, setPrevOpen] = useState(props.open)
  if (prevOpen !== props.open) {
    setPrevOpen(props.open)
    if (!props.open) {
      setForm(emptyForm)
      setEditingId(null)
      setActiveTab('general')
      setDeleteTarget(null)
    }
  }

  const filteredAggregates = useMemo(() => {
    const keyword = searchKeyword.trim().toLowerCase()
    const items = query.data?.data ?? []
    if (!keyword) return items
    return items.filter(
      (agg) =>
        agg.name.toLowerCase().includes(keyword) ||
        agg.base_url.toLowerCase().includes(keyword) ||
        agg.remark.toLowerCase().includes(keyword)
    )
  }, [query.data?.data, searchKeyword])

  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={props.onOpenChange}
        title={t('Channel aggregates')}
        description={t(
          'Group channels that share an endpoint, proxy, client policy, or headers. Keys, health, routing, and billing remain independent per child channel.'
        )}
        contentClassName='flex max-h-[min(90dvh,var(--dialog-available-height))] flex-col sm:max-w-5xl'
        bodyClassName='space-y-4'
        footer={
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Close')}
          </Button>
        }
      >
        {!canEditSensitive && (
          <Alert>
            <AlertDescription>
              {t(
                'You do not have permission to edit sensitive channel settings.'
              )}
            </AlertDescription>
          </Alert>
        )}

        <div className='grid min-w-0 gap-4 lg:grid-cols-[280px_minmax(0,1fr)]'>
          {/* Left: Aggregate List */}
          <div className='flex min-w-0 flex-col gap-3 rounded-lg border p-3'>
            <div className='flex items-center justify-between gap-2'>
              <h3 className='text-sm font-semibold'>
                {t('Existing aggregates')}
              </h3>
              <Button
                type='button'
                variant='outline'
                size='sm'
                disabled={!canEditSensitive}
                onClick={() => {
                  setEditingId(null)
                  setForm(emptyForm)
                  setActiveTab('general')
                }}
              >
                <Plus className='h-3.5 w-3.5' />
                {t('New')}
              </Button>
            </div>
            <div className='relative'>
              <Search className='text-muted-foreground absolute top-2.5 left-2.5 h-3.5 w-3.5' />
              <Input
                value={searchKeyword}
                onChange={(e) => setSearchKeyword(e.target.value)}
                placeholder={t('Search aggregate name or URL...')}
                className='h-8 pl-8 text-xs'
              />
            </div>

            {query.isLoading && (
              <div className='text-muted-foreground text-xs'>
                {t('Loading...')}
              </div>
            )}
            {query.isError && (
              <Alert variant='destructive'>
                <AlertDescription>{t('Failed to load')}</AlertDescription>
                <AlertAction>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() => void query.refetch()}
                  >
                    <RefreshCw
                      className={query.isFetching ? 'animate-spin' : undefined}
                    />
                    {t('Retry')}
                  </Button>
                </AlertAction>
              </Alert>
            )}

            <div className='max-h-[420px] space-y-2 overflow-y-auto pr-1'>
              {!query.isLoading &&
                !query.isError &&
                filteredAggregates.length === 0 && (
                  <div className='text-muted-foreground py-6 text-center text-xs'>
                    {t('No channel aggregates')}
                  </div>
                )}
              {filteredAggregates.map((aggregate) => {
                const isSelected = editingId === aggregate.id
                return (
                  <div
                    key={aggregate.id}
                    className={cn(
                      'cursor-pointer rounded-md border p-2.5 transition-colors',
                      isSelected
                        ? 'border-primary bg-primary/5'
                        : 'hover:bg-muted/50'
                    )}
                    onClick={() => beginEdit(aggregate)}
                  >
                    <div className='flex items-start justify-between gap-2'>
                      <div className='min-w-0 flex-1'>
                        <div className='flex items-center gap-1.5'>
                          <span className='truncate text-sm font-medium'>
                            {aggregate.name}
                          </span>
                          <StatusBadge
                            label={`${aggregate.active_count}/${aggregate.child_count}`}
                            variant={
                              aggregate.active_count > 0 ? 'success' : 'neutral'
                            }
                            size='sm'
                            copyable={false}
                          />
                        </div>
                        {aggregate.base_url && (
                          <div className='text-muted-foreground mt-0.5 truncate font-mono text-[11px]'>
                            {aggregate.base_url}
                          </div>
                        )}
                        <div className='mt-1.5 flex flex-wrap gap-1'>
                          {aggregate.base_url && (
                            <StatusBadge
                              label={t('URL')}
                              variant='blue'
                              size='sm'
                              copyable={false}
                            />
                          )}
                          {aggregate.proxy && (
                            <StatusBadge
                              label={t('Proxy')}
                              variant='purple'
                              size='sm'
                              copyable={false}
                            />
                          )}
                          {aggregate.client_policy && (
                            <StatusBadge
                              label={t('Policy')}
                              variant='warning'
                              size='sm'
                              copyable={false}
                            />
                          )}
                          {aggregate.header_override && (
                            <StatusBadge
                              label={t('Headers')}
                              variant='neutral'
                              size='sm'
                              copyable={false}
                            />
                          )}
                          {aggregate.auto_disabled_count > 0 && (
                            <StatusBadge
                              label={t('{{count}} auto-disabled', {
                                count: aggregate.auto_disabled_count,
                              })}
                              variant='danger'
                              size='sm'
                              copyable={false}
                            />
                          )}
                        </div>
                      </div>
                      <div
                        className='flex shrink-0 items-center gap-0.5'
                        onClick={(e) => e.stopPropagation()}
                      >
                        <Button
                          variant='ghost'
                          size='icon-xs'
                          onClick={() => {
                            navigate({
                              search: (previous) => ({
                                ...previous,
                                page: undefined,
                                aggregate_id: [String(aggregate.id)],
                              }),
                            })
                            props.onOpenChange(false)
                          }}
                          aria-label={t('Filter channels by this aggregate')}
                        >
                          <Filter className='h-3.5 w-3.5' />
                        </Button>
                        <Button
                          disabled={!canEditSensitive}
                          variant='ghost'
                          size='icon-xs'
                          className='text-destructive'
                          onClick={() => setDeleteTarget(aggregate)}
                          aria-label={t('Delete aggregate')}
                        >
                          <Trash2 className='h-3.5 w-3.5' />
                        </Button>
                      </div>
                    </div>
                  </div>
                )
              })}
            </div>
          </div>

          {/* Right: Sectioned Editor */}
          <div className='flex min-w-0 flex-col gap-4 rounded-lg border p-4'>
            <div className='flex items-center justify-between gap-2'>
              <h3 className='text-sm font-semibold'>
                {editingId
                  ? t('Edit aggregate: {{name}}', {
                      name: form.name || `#${editingId}`,
                    })
                  : t('New aggregate')}
              </h3>
              {editingId && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={() => {
                    setEditingId(null)
                    setForm(emptyForm)
                    setActiveTab('general')
                  }}
                >
                  {t('Cancel edit')}
                </Button>
              )}
            </div>

            <Tabs value={activeTab} onValueChange={setActiveTab}>
              <TabsList className='h-auto w-full flex-wrap'>
                <TabsTrigger value='general'>{t('General')}</TabsTrigger>
                <TabsTrigger value='limits'>{t('Rate Limits')}</TabsTrigger>
                <TabsTrigger value='policy'>
                  {t('Policy & Headers')}
                </TabsTrigger>
                {editingId && (
                  <TabsTrigger value='children'>
                    {t('Child Channels')} ({childrenQuery.data?.length ?? 0})
                  </TabsTrigger>
                )}
              </TabsList>

              <TabsContent value='general' className='mt-3 space-y-3'>
                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1.5'>
                    <Label>{t('Aggregate name')}</Label>
                    <Input
                      disabled={!canEditSensitive}
                      value={form.name}
                      placeholder={t('Aggregate name')}
                      onChange={(e) =>
                        setForm((cur) => ({ ...cur, name: e.target.value }))
                      }
                    />
                  </div>
                  <div className='space-y-1.5'>
                    <Label>{t('Balance mode')}</Label>
                    <Select
                      disabled={!canEditSensitive}
                      value={form.balance_mode}
                      onValueChange={(value) =>
                        setForm((cur) => ({
                          ...cur,
                          balance_mode: value as ChannelAggregateBalanceMode,
                        }))
                      }
                    >
                      <SelectTrigger className='w-full'>
                        <SelectValue>
                          {form.balance_mode === 'shared'
                            ? t('Shared upstream account')
                            : t('Sum of children')}
                        </SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='sum'>
                          {t('Sum of children')}
                        </SelectItem>
                        <SelectItem value='shared'>
                          {t('Shared upstream account')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                  </div>
                </div>

                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1.5'>
                    <Label>{t('Shared base URL (optional)')}</Label>
                    <Input
                      disabled={!canEditSensitive}
                      value={form.base_url}
                      placeholder='https://api.example.com'
                      onChange={(e) =>
                        setForm((cur) => ({
                          ...cur,
                          base_url: e.target.value,
                        }))
                      }
                    />
                  </div>
                  <div className='space-y-1.5'>
                    <Label>{t('Shared proxy (optional)')}</Label>
                    <Input
                      disabled={!canEditSensitive}
                      value={form.proxy}
                      placeholder='http://127.0.0.1:7890'
                      onChange={(e) =>
                        setForm((cur) => ({ ...cur, proxy: e.target.value }))
                      }
                    />
                  </div>
                </div>

                <div className='space-y-1.5'>
                  <Label>{t('Remark (optional)')}</Label>
                  <Textarea
                    disabled={!canEditSensitive}
                    value={form.remark}
                    placeholder={t('Remark (optional)')}
                    rows={3}
                    onChange={(e) =>
                      setForm((cur) => ({ ...cur, remark: e.target.value }))
                    }
                  />
                </div>
              </TabsContent>

              <TabsContent value='limits' className='mt-3 space-y-4'>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'The aggregate limit is the group total and is set independently of child channels. A child can also set its own limit, which applies on top of this total; leave blank for no aggregate total.'
                  )}
                </p>
                <div className='grid gap-3 sm:grid-cols-2'>
                  <div className='space-y-1.5'>
                    <Label htmlFor='aggregate-rpm-limit'>
                      {t('Aggregate RPM limit')}
                    </Label>
                    <Input
                      id='aggregate-rpm-limit'
                      disabled={!canEditSensitive}
                      type='number'
                      min={1}
                      max={2147483647}
                      step={1}
                      value={form.rpm_limit ?? ''}
                      placeholder={t('Unlimited')}
                      onChange={(event) => {
                        const value = event.currentTarget.value
                        setForm((cur) => ({
                          ...cur,
                          rpm_limit: value === '' ? null : Number(value),
                        }))
                      }}
                    />
                  </div>
                  <div className='space-y-1.5'>
                    <Label htmlFor='aggregate-concurrency-limit'>
                      {t('Aggregate concurrency limit')}
                    </Label>
                    <Input
                      id='aggregate-concurrency-limit'
                      disabled={!canEditSensitive}
                      type='number'
                      min={1}
                      max={2147483647}
                      step={1}
                      value={form.concurrency_limit ?? ''}
                      placeholder={t('Unlimited')}
                      onChange={(event) => {
                        const value = event.currentTarget.value
                        setForm((cur) => ({
                          ...cur,
                          concurrency_limit:
                            value === '' ? null : Number(value),
                        }))
                      }}
                    />
                  </div>
                </div>
                <div className='space-y-1.5'>
                  <Label>{t('Aggregate per-user limits')}</Label>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'These overrides apply across every channel in the aggregate. A child channel can add its own per-user limits for that channel only.'
                    )}
                  </p>
                  <ChannelUserRateLimitEditor
                    value={form.user_rate_limits ?? []}
                    onChange={(limits) =>
                      setForm((cur) => ({ ...cur, user_rate_limits: limits }))
                    }
                    disabled={!canEditSensitive}
                    scope='aggregate'
                  />
                </div>
              </TabsContent>

              <TabsContent value='policy' className='mt-3 min-w-0 space-y-4'>
                <div className='space-y-2'>
                  <Label>{t('Shared Client Policy')}</Label>
                  <div className='grid min-w-0 gap-2 sm:grid-cols-[160px_minmax(0,1fr)]'>
                    <Select
                      disabled={!canEditSensitive}
                      value={clientPolicy.mode}
                      onValueChange={(mode) => {
                        const nextMode = mode as ClientPolicyValue['mode']
                        setForm((cur) => ({
                          ...cur,
                          client_policy: serializeClientPolicy({
                            mode: nextMode,
                            clients:
                              nextMode === 'unrestricted'
                                ? []
                                : clientPolicy.clients,
                          }),
                        }))
                      }}
                    >
                      <SelectTrigger className='w-full'>
                        <SelectValue>{clientPolicyModeLabel}</SelectValue>
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='unrestricted'>
                          {t('Unrestricted')}
                        </SelectItem>
                        <SelectItem value='allow'>{t('Allow List')}</SelectItem>
                        <SelectItem value='deny'>{t('Deny List')}</SelectItem>
                      </SelectContent>
                    </Select>
                    <div className='min-w-0'>
                      <ClientMultiSelect
                        disabled={
                          !canEditSensitive ||
                          clientPolicy.mode === 'unrestricted'
                        }
                        selected={clientPolicy.clients}
                        onChange={(clients) =>
                          setForm((cur) => ({
                            ...cur,
                            client_policy: serializeClientPolicy({
                              mode: clientPolicy.mode,
                              clients,
                            }),
                          }))
                        }
                      />
                    </div>
                  </div>
                </div>

                <div className='min-w-0 space-y-1.5'>
                  <Label>{t('Shared Header Override (JSON)')}</Label>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Merge mode: aggregate headers act as defaults; child channel headers with the same key override them.'
                    )}
                  </p>
                  <JsonCodeEditor
                    value={form.header_override}
                    onChange={(value) =>
                      setForm((cur) => ({ ...cur, header_override: value }))
                    }
                    disabled={!canEditSensitive}
                    heightClassName='h-44 min-h-44 max-h-44'
                    className='w-full min-w-0'
                    placeholder='{"X-Custom-Header": "value"}'
                  />
                </div>
              </TabsContent>

              {editingId && (
                <TabsContent value='children' className='mt-3 space-y-3'>
                  <div className='flex items-center justify-between gap-2'>
                    <span className='text-muted-foreground text-xs'>
                      {t(
                        'Channels currently linked to this aggregate. Detaching preserves effective settings.'
                      )}
                    </span>
                    <Button
                      type='button'
                      size='sm'
                      variant='outline'
                      onClick={() => {
                        setPrefillAggregateId(editingId)
                        props.onOpenChange(false)
                        setOpen('create-channel')
                      }}
                    >
                      <Plus className='h-3.5 w-3.5' />
                      {t('Add Child Channel')}
                    </Button>
                  </div>
                  <div className='max-h-[260px] space-y-1.5 overflow-y-auto'>
                    {(childrenQuery.data ?? []).map((child) => (
                      <div
                        key={child.id}
                        className='flex items-center justify-between gap-2 rounded-md border px-3 py-2 text-xs'
                      >
                        <div className='min-w-0 flex-1'>
                          <div className='flex items-center gap-2'>
                            <span className='font-medium'>#{child.id}</span>
                            <span className='truncate font-medium'>
                              {child.name}
                            </span>
                            <StatusBadge
                              label={
                                child.status === 1
                                  ? t('Enabled')
                                  : t('Disabled')
                              }
                              variant={
                                child.status === 1 ? 'success' : 'neutral'
                              }
                              size='sm'
                              copyable={false}
                            />
                          </div>
                          <div className='text-muted-foreground mt-1 flex flex-wrap items-center gap-1.5'>
                            {[
                              child.inherit_aggregate_base_url ? t('URL') : '',
                              child.inherit_aggregate_proxy ? t('Proxy') : '',
                              child.inherit_aggregate_client_policy
                                ? t('Policy')
                                : '',
                              child.inherit_aggregate_header_override
                                ? t('Headers')
                                : '',
                            ]
                              .filter(Boolean)
                              .join(' · ')}
                          </div>
                        </div>
                        <Button
                          type='button'
                          variant='ghost'
                          size='icon-xs'
                          disabled={
                            !canEditSensitive || detachChildMutation.isPending
                          }
                          onClick={() => detachChildMutation.mutate(child.id)}
                          aria-label={t('Detach')}
                        >
                          <Unlink className='h-3.5 w-3.5' />
                        </Button>
                      </div>
                    ))}
                  </div>
                </TabsContent>
              )}
            </Tabs>

            <div className='flex justify-end gap-2 border-t pt-3'>
              <Button
                type='button'
                onClick={() => mutation.mutate()}
                disabled={!canEditSensitive || mutation.isPending}
              >
                {editingId ? (
                  <Pencil className='h-4 w-4' />
                ) : (
                  <Plus className='h-4 w-4' />
                )}
                {editingId ? t('Save aggregate') : t('Create aggregate')}
              </Button>
            </div>
          </div>
        </div>
      </Dialog>

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t('Detach channel aggregate?')}
        desc={t(
          'This only removes the parent relationship and keeps all child channels. Continue?'
        )}
        destructive
        confirmText={t('Detach')}
        isLoading={deleteMutation.isPending}
        handleConfirm={() => {
          if (canEditSensitive && deleteTarget) {
            deleteMutation.mutate(deleteTarget.id)
          }
        }}
      />
    </>
  )
}
