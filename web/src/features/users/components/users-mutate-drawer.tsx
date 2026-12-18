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
import { useQuery } from '@tanstack/react-query'
import { Pencil } from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  SideDrawerSection,
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { PasswordInput } from '@/components/password-input'
import { PasswordStrength } from '@/components/password-strength'
import { PermissionMatrix } from '@/components/permission-matrix'
import { Button } from '@/components/ui/button'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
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
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import { getPricing } from '@/features/pricing/api'
import { useLatestAsyncTask } from '@/hooks/use-latest-async-task'
import { useLatestFormLoad } from '@/hooks/use-latest-form-load'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  EMPTY_PERMISSION_CATALOG,
  hasPermission,
  normalizeAdminPermissions,
} from '@/lib/admin-permissions'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { formatQuota, parseQuotaFromDollars } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { ROLE } from '@/lib/roles'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import {
  createUser,
  updateUser,
  getUser,
  getUserPolicy,
  getGroups,
  getPermissionCatalog,
} from '../api'
import { BINDING_FIELDS, ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import {
  userFormSchema,
  type UserFormValues,
  USER_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformUserToFormDefaults,
} from '../lib'
import type { User } from '../types'
import { UserQuotaDialog } from './user-quota-dialog'
import { useUsers } from './users-provider'

type UsersMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: User
}

const EMPTY_STRING_LIST: string[] = []

export function UsersMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: UsersMutateDrawerProps) {
  const { t } = useTranslation()
  const isUpdate = !!currentRow
  const currentRowId = currentRow?.id
  const { triggerRefresh, requestVerification } = useUsers()
  const currentUser = useAuthStore((s) => s.auth.user)
  const [isSubmitting, setIsSubmitting] = useState(false)
  const [quotaDialogOpen, setQuotaDialogOpen] = useState(false)
  const loadedPermissions =
    useRef<UserFormValues['admin_permissions']>(undefined)
  const submitScope = open ? (currentRowId ?? 'create') : null
  const { begin: beginSubmitTask, invalidate: invalidateSubmitTask } =
    useLatestAsyncTask(submitScope)

  // Fetch groups
  const groupsQuery = useQuery({
    queryKey: ['groups'],
    queryFn: async () => requireServerSuccess(await getGroups()),
    staleTime: 5 * 60 * 1000,
  })
  const groupsData = groupsQuery.data

  const { data: pricingData } = useQuery({
    queryKey: ['pricing'],
    queryFn: getPricing,
    enabled: open,
    staleTime: 5 * 60 * 1000,
  })

  // Permission catalog is owned by the backend; fetched once and reused.
  const { data: permissionCatalog = EMPTY_PERMISSION_CATALOG } = useQuery({
    queryKey: ['admin-permission-catalog'],
    queryFn: async () => requireServerSuccess(await getPermissionCatalog()),
    staleTime: 5 * 60 * 1000,
  })

  const form = useForm<UserFormValues>({
    resolver: zodResolver(userFormSchema),
    defaultValues: USER_FORM_DEFAULT_VALUES,
  })

  const loadUserForm = useCallback(
    async (userId: number) => {
      const [userResult, policyResult] = await Promise.all([
        getUser(userId),
        getUserPolicy(userId),
      ])
      if (
        !userResult.success ||
        !userResult.data ||
        !policyResult.success ||
        !policyResult.data
      ) {
        throw createServerError(
          userResult.success ? policyResult : userResult,
          t('Failed to load')
        )
      }
      return transformUserToFormDefaults(userResult.data, policyResult.data)
    },
    [t]
  )
  const handleUserFormLoaded = useCallback(
    (values: UserFormValues) => {
      loadedPermissions.current = values.admin_permissions
      form.reset(values)
    },
    [form]
  )
  const handleUserFormLoadError = useCallback(
    (error: unknown) => handleServerError(error, t('Failed to load')),
    [t]
  )
  const { isLoading: isUserLoading, reload: reloadUserForm } =
    useLatestFormLoad({
      enabled: open && isUpdate && Boolean(currentRowId),
      load: loadUserForm,
      onError: handleUserFormLoadError,
      onLoad: handleUserFormLoaded,
      target: currentRowId ?? null,
    })

  const [resetScope, setResetScope] = useState({ currentRowId, open })
  if (resetScope.currentRowId !== currentRowId || resetScope.open !== open) {
    setResetScope({ currentRowId, open })
    setIsSubmitting(false)
    setQuotaDialogOpen(false)
  }

  useEffect(() => {
    invalidateSubmitTask()
    if (open) form.reset(USER_FORM_DEFAULT_VALUES)
  }, [currentRowId, form, invalidateSubmitTask, open])

  const { meta: currencyMeta } = getCurrencyDisplay()
  const currencyLabel = getCurrencyLabel()
  const tokensOnly = currencyMeta.kind === 'tokens'

  const currentQuotaRaw =
    useWatch({ control: form.control, name: 'quota_dollars' }) || 0
  const selectedRole = useWatch({ control: form.control, name: 'role' })
  const selectedGroups =
    useWatch({ control: form.control, name: 'groups' }) ?? EMPTY_STRING_LIST
  const primaryGroup = useWatch({
    control: form.control,
    name: 'primary_group',
  })
  const modelLimitsEnabled =
    useWatch({ control: form.control, name: 'model_limits_enabled' }) ?? false
  const selectedModelLimits =
    useWatch({ control: form.control, name: 'model_limits' }) ??
    EMPTY_STRING_LIST
  const modelBlocklistEnabled =
    useWatch({ control: form.control, name: 'model_blocklist_enabled' }) ??
    false
  const selectedModelBlocklist =
    useWatch({ control: form.control, name: 'model_blocklist' }) ??
    EMPTY_STRING_LIST
  const checkinMode =
    useWatch({ control: form.control, name: 'checkin_mode' }) ?? 'global'
  const groupOptions = useMemo(() => {
    const values = new Set([...(groupsData?.data || []), ...selectedGroups])
    return [...values].map((group) => ({ value: group, label: group }))
  }, [groupsData?.data, selectedGroups])
  useEffect(() => {
    if (!open || isUpdate || !groupsData?.data) return

    const registeredGroups = groupsData.data
    const firstRegisteredGroup = registeredGroups[0]
    const currentGroups = form.getValues('groups') ?? []
    const validGroups = currentGroups.filter((group) =>
      registeredGroups.includes(group)
    )
    let nextGroups = validGroups
    if (registeredGroups.length === 0) {
      nextGroups = []
    } else if (nextGroups.length === 0 && firstRegisteredGroup) {
      nextGroups = [firstRegisteredGroup]
    }
    const currentPrimaryGroup = form.getValues('primary_group') ?? ''
    const nextPrimaryGroup = nextGroups.includes(currentPrimaryGroup)
      ? currentPrimaryGroup
      : (nextGroups[0] ?? '')

    if (currentGroups.join('\0') !== nextGroups.join('\0')) {
      form.setValue('groups', nextGroups, { shouldDirty: false })
    }
    if (currentPrimaryGroup !== nextPrimaryGroup) {
      form.setValue('primary_group', nextPrimaryGroup, { shouldDirty: false })
    }
    if (form.getValues('group') !== nextPrimaryGroup) {
      form.setValue('group', nextPrimaryGroup, { shouldDirty: false })
    }
  }, [form, groupsData?.data, isUpdate, open])
  const modelOptions = useMemo(() => {
    const values = new Set([
      ...(Array.isArray(pricingData?.data) ? pricingData.data : []).map(
        (model) => model.model_name
      ),
      ...selectedModelLimits,
      ...selectedModelBlocklist,
    ])
    return [...values]
      .sort((left, right) => left.localeCompare(right))
      .map((model) => ({ value: model, label: model }))
  }, [pricingData, selectedModelLimits, selectedModelBlocklist])
  const canEditAdminPermissions = currentUser?.role === ROLE.SUPER_ADMIN
  const targetIsAdmin = (selectedRole ?? currentRow?.role ?? 0) >= ROLE.ADMIN

  const onSubmit = async (data: UserFormValues) => {
    if (
      !isUpdate &&
      (!groupsData?.data?.length ||
        !groupsData.data.includes(data.primary_group ?? ''))
    ) {
      form.setError('groups', {
        type: 'manual',
        message: t('No user groups are configured for new accounts'),
      })
      return
    }

    if (!data.groups?.length) {
      form.setError('groups', {
        type: 'manual',
        message: t('Select at least one group'),
      })
      return
    }

    if (!data.primary_group || !data.groups.includes(data.primary_group)) {
      form.setError('primary_group', {
        type: 'manual',
        message: t('Select a default group'),
      })
      return
    }

    if (!isUpdate || data.password) {
      if (!accountPasswordSchema.safeParse(data.password ?? '').success) {
        form.setError('password', {
          type: 'manual',
          message: t('Password must contain between 8 and 128 characters.'),
        })
        return
      }
    }

    const isCurrent = beginSubmitTask()
    setIsSubmitting(true)
    try {
      const payload = transformFormDataToPayload(
        data,
        currentRow?.id,
        permissionCatalog
      )
      if (
        isUpdate &&
        payload.admin_permissions &&
        JSON.stringify(payload.admin_permissions) ===
          JSON.stringify(
            normalizeAdminPermissions(
              loadedPermissions.current,
              permissionCatalog
            )
          )
      ) {
        delete payload.admin_permissions
      }
      let proofToken: string | undefined
      if (isUpdate && currentRow) {
        if (payload.password || payload.admin_permissions) {
          const proof = await requestVerification({
            scope: 'admin.user.update',
            context: { user_id: currentRow.id },
            title: t('Verify to update user credentials'),
            description: t(
              'Confirm your identity before changing the account {{username}}.',
              { username: currentRow.username }
            ),
          })
          if (!proof || !isCurrent()) return
          proofToken = proof.proof_token
        }
      } else if ((payload.role ?? 0) >= ROLE.ADMIN) {
        const proof = await requestVerification({
          scope: 'admin.user.create',
          context: { role: payload.role ?? ROLE.ADMIN },
          title: t('Verify to create administrator'),
          description: t(
            'Confirm your identity before creating an administrator account.'
          ),
        })
        if (!proof || !isCurrent()) return
        proofToken = proof.proof_token
      }

      if (isUpdate && currentRow) {
        const result = await updateUser(
          payload as typeof payload & { id: number },
          proofToken
        )
        if (!isCurrent()) return
        if (!result.success) {
          handleServerError(result, t(ERROR_MESSAGES.UPDATE_FAILED))
          return
        }
        toast.success(t(SUCCESS_MESSAGES.USER_UPDATED))
      } else {
        const result = await createUser(payload, proofToken)
        if (!isCurrent()) return
        if (!result.success) {
          handleServerError(result, t(ERROR_MESSAGES.CREATE_FAILED))
          return
        }
        toast.success(t(SUCCESS_MESSAGES.USER_CREATED))
      }
      onOpenChange(false)
      triggerRefresh()
    } catch (error) {
      if (!isCurrent()) return
      handleServerError(error, t(ERROR_MESSAGES.UNEXPECTED))
    } finally {
      if (isCurrent()) setIsSubmitting(false)
    }
  }

  // eslint-disable-next-line react/refs -- React Hook Form reads its refs when the returned handler is submitted.
  const submitForm = form.handleSubmit(onSubmit)

  const refreshUserData = async () => {
    if (await reloadUserForm()) triggerRefresh()
  }

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={(v) => {
          if (!v) invalidateSubmitTask()
          onOpenChange(v)
          if (!v) {
            form.reset()
          }
        }}
      >
        <SheetContent
          className={sideDrawerContentClassName('sm:max-w-[600px]')}
        >
          <SheetHeader className={sideDrawerHeaderClassName()}>
            <SheetTitle>
              {isUpdate ? t('Update') : t('Create')} {t('User')}
            </SheetTitle>
            <SheetDescription>
              {isUpdate
                ? t('Update the user by providing necessary info.')
                : t('Add a new user by providing necessary info.')}
            </SheetDescription>
          </SheetHeader>
          <Form {...form}>
            <form
              id='user-form'
              onSubmit={submitForm}
              className={sideDrawerFormClassName()}
              aria-busy={isUserLoading}
              inert={isUserLoading}
            >
              {/* Basic Information */}
              <SideDrawerSection>
                <h3 className='text-sm font-medium'>
                  {t('Basic Information')}
                </h3>

                <FormField
                  control={form.control}
                  name='username'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Username')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          placeholder={t('Enter username')}
                          disabled={isUpdate}
                        />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {!isUpdate && (
                  <FormField
                    control={form.control}
                    name='role'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Role')}</FormLabel>
                        <Select
                          items={[
                            { value: '1', label: t('Common User') },
                            { value: '10', label: t('Admin') },
                          ]}
                          onValueChange={(value) =>
                            value !== null &&
                            field.onChange(Number.parseInt(value))
                          }
                          value={String(field.value)}
                        >
                          <FormControl>
                            <SelectTrigger>
                              <SelectValue placeholder={t('Select a role')} />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              <SelectItem value='1'>
                                {t('Common User')}
                              </SelectItem>
                              <SelectItem value='10'>{t('Admin')}</SelectItem>
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                        <FormDescription>
                          {t("Set the user's role (cannot be Root)")}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}

                <FormField
                  control={form.control}
                  name='display_name'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Display Name')}</FormLabel>
                      <FormControl>
                        <Input
                          {...field}
                          placeholder={t('Enter display name')}
                        />
                      </FormControl>
                      <FormDescription>
                        {t('Leave empty to use username')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='password'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Password')}</FormLabel>
                      <FormControl
                        describedBy={
                          !isUpdate || field.value
                            ? 'user-password-strength'
                            : undefined
                        }
                      >
                        <PasswordInput
                          {...field}
                          value={field.value ?? ''}
                          autoComplete='new-password'
                          placeholder={
                            isUpdate
                              ? t('Leave empty to keep unchanged')
                              : t('Enter password (8–128 characters)')
                          }
                        />
                      </FormControl>
                      <PasswordStrength
                        id='user-password-strength'
                        value={field.value ?? ''}
                        quietWhenEmpty={isUpdate}
                      />
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SideDrawerSection>

              {/* Group & Quota Settings */}
              <SideDrawerSection>
                <h3 className='text-sm font-medium'>{t('Group & Quota')}</h3>

                <FormField
                  control={form.control}
                  name='groups'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('User Groups')}</FormLabel>
                      <FormControl>
                        <MultiSelect
                          id='user-groups'
                          options={groupOptions}
                          selected={field.value || []}
                          onChange={(values) => {
                            field.onChange(values)
                            if (
                              !primaryGroup ||
                              !values.includes(primaryGroup)
                            ) {
                              form.setValue('primary_group', values[0] || '', {
                                shouldDirty: true,
                              })
                            }
                          }}
                          placeholder={t('Select user groups')}
                          maxVisibleChips={5}
                        />
                      </FormControl>
                      {!isUpdate && groupsQuery.isError && (
                        <FormDescription role='alert'>
                          {t('Failed to load')}
                        </FormDescription>
                      )}
                      {!isUpdate &&
                        groupsQuery.isSuccess &&
                        !groupsData?.data?.length && (
                          <FormDescription role='alert'>
                            {t(
                              'No user groups are configured for new accounts'
                            )}
                          </FormDescription>
                        )}
                      <FormMessage />
                    </FormItem>
                  )}
                />

                <FormField
                  control={form.control}
                  name='primary_group'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Default Group')}</FormLabel>
                      <Select
                        items={selectedGroups.map((group) => ({
                          value: group,
                          label: group,
                        }))}
                        onValueChange={(value) =>
                          value !== null && field.onChange(value)
                        }
                        value={field.value || null}
                        disabled={selectedGroups.length === 0}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue
                              placeholder={t('Select a default group')}
                            />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {selectedGroups.map((group) => (
                              <SelectItem key={group} value={group}>
                                {group}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {t('Used when a token does not select a group')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {isUpdate && (
                  <>
                    <FormField
                      control={form.control}
                      name='quota_dollars'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>
                            {t('Remaining Quota ({{currency}})', {
                              currency: currencyLabel,
                            })}
                          </FormLabel>
                          <div className='flex gap-2'>
                            <FormControl>
                              <Input
                                value={
                                  tokensOnly
                                    ? String(field.value || 0)
                                    : (field.value || 0).toFixed(6)
                                }
                                readOnly
                                className='flex-1'
                              />
                            </FormControl>
                            <Button
                              type='button'
                              variant='outline'
                              onClick={() => setQuotaDialogOpen(true)}
                            >
                              <Pencil className='mr-1 h-4 w-4' />
                              {t('Adjust Quota')}
                            </Button>
                          </div>
                          <FormDescription>
                            {formatQuota(
                              parseQuotaFromDollars(field.value || 0)
                            )}
                          </FormDescription>
                          <FormMessage />
                        </FormItem>
                      )}
                    />

                    <FormField
                      control={form.control}
                      name='remark'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Remark')}</FormLabel>
                          <FormControl>
                            <Textarea
                              {...field}
                              placeholder={t(
                                'Admin notes (only visible to admins)'
                              )}
                              rows={3}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </>
                )}
              </SideDrawerSection>

              <SideDrawerSection>
                <h3 className='text-sm font-medium'>{t('Request Limits')}</h3>
                <p className='text-muted-foreground text-xs'>
                  {t(
                    'These administrator-only user overrides apply to standard text generation requests and can only tighten group limits.'
                  )}
                </p>
                <div className='grid grid-cols-1 gap-3 sm:grid-cols-2'>
                  <FormField
                    control={form.control}
                    name='rpm_limit'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Requests per minute')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={2_147_483_647}
                            value={field.value ?? ''}
                            onChange={(event) =>
                              field.onChange(
                                event.target.value === ''
                                  ? undefined
                                  : Number(event.target.value)
                              )
                            }
                            placeholder={t('No user override')}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Leave empty to use group member and existing group/global request limits'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='concurrency_limit'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Concurrent requests')}</FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={2_147_483_647}
                            value={field.value ?? ''}
                            onChange={(event) =>
                              field.onChange(
                                event.target.value === ''
                                  ? undefined
                                  : Number(event.target.value)
                              )
                            }
                            placeholder={t('No user override')}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Leave empty to use the group member limit; the shared pool still applies'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='stream_tps_limit'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Streaming tokens per second')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={2_147_483_647}
                            value={field.value ?? ''}
                            onChange={(event) =>
                              field.onChange(
                                event.target.value === ''
                                  ? undefined
                                  : Number(event.target.value)
                              )
                            }
                            placeholder={t('No user override')}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Leave empty to use the group member streaming limit; the shared pool still applies'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={form.control}
                    name='first_token_delay_ms'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>
                          {t('Minimum first visible text delay (ms)')}
                        </FormLabel>
                        <FormControl>
                          <Input
                            type='number'
                            min={1}
                            max={2_147_483_647}
                            value={field.value ?? ''}
                            onChange={(event) =>
                              field.onChange(
                                event.target.value === ''
                                  ? undefined
                                  : Number(event.target.value)
                              )
                            }
                            placeholder={t('No user override')}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'Leave empty to use the group member delay; only the first visible text event is delayed'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                </div>
              </SideDrawerSection>

              <SideDrawerSection>
                <h3 className='text-sm font-medium'>{t('Model Access')}</h3>

                <FormField
                  control={form.control}
                  name='model_limits_enabled'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-4'>
                      <div className='space-y-1'>
                        <FormLabel>{t('Limit available models')}</FormLabel>
                        <FormDescription>
                          {t('Only selected models are visible and usable')}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value === true}
                          onCheckedChange={field.onChange}
                          aria-label={t('Limit available models')}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                {modelLimitsEnabled && (
                  <FormField
                    control={form.control}
                    name='model_limits'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Allowed Models')}</FormLabel>
                        <FormControl>
                          <MultiSelect
                            id='user-model-limits'
                            options={modelOptions}
                            selected={field.value || []}
                            onChange={field.onChange}
                            placeholder={t('Select allowed models')}
                            maxVisibleChips={5}
                          />
                        </FormControl>
                        <FormDescription>
                          {t('No selection blocks access to every model')}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}

                <FormField
                  control={form.control}
                  name='model_blocklist_enabled'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-4'>
                      <div className='space-y-1'>
                        <FormLabel>{t('Block selected models')}</FormLabel>
                        <FormDescription>
                          {t(
                            'Selected models are hidden and cannot be used, even when they are allowed above'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          checked={field.value === true}
                          onCheckedChange={field.onChange}
                          aria-label={t('Block selected models')}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                {modelBlocklistEnabled && (
                  <FormField
                    control={form.control}
                    name='model_blocklist'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Blocked Models')}</FormLabel>
                        <FormControl>
                          <MultiSelect
                            id='user-model-blocklist'
                            options={modelOptions}
                            selected={field.value || []}
                            onChange={field.onChange}
                            placeholder={t('Select blocked models')}
                            maxVisibleChips={5}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}
              </SideDrawerSection>

              <SideDrawerSection>
                <h3 className='text-sm font-medium'>
                  {t('Check-in & Quota Cap')}
                </h3>

                <FormField
                  control={form.control}
                  name='checkin_mode'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Check-in permission')}</FormLabel>
                      <Select
                        value={field.value || 'global'}
                        onValueChange={field.onChange}
                      >
                        <FormControl>
                          <SelectTrigger className='w-full'>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent>
                          <SelectItem value='global'>
                            {t('Follow global setting')}
                          </SelectItem>
                          <SelectItem value='allow'>
                            {t('Allow check-in')}
                          </SelectItem>
                          <SelectItem value='deny'>
                            {t('Deny check-in')}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />

                {checkinMode !== 'deny' && (
                  <div className='grid grid-cols-2 gap-2'>
                    <FormField
                      control={form.control}
                      name='checkin_min_quota'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Min check-in reward')}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={0}
                              value={field.value ?? ''}
                              onChange={(e) =>
                                field.onChange(
                                  e.target.value === ''
                                    ? undefined
                                    : Number(e.target.value)
                                )
                              }
                              placeholder={t('Leave empty to follow global')}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                    <FormField
                      control={form.control}
                      name='checkin_max_quota'
                      render={({ field }) => (
                        <FormItem>
                          <FormLabel>{t('Max check-in reward')}</FormLabel>
                          <FormControl>
                            <Input
                              type='number'
                              min={0}
                              value={field.value ?? ''}
                              onChange={(e) =>
                                field.onChange(
                                  e.target.value === ''
                                    ? undefined
                                    : Number(e.target.value)
                                )
                              }
                              placeholder={t('Leave empty to follow global')}
                            />
                          </FormControl>
                          <FormMessage />
                        </FormItem>
                      )}
                    />
                  </div>
                )}
                {checkinMode !== 'deny' && (
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Check-in reward range in quota units; set both to the same value for a fixed reward. Leave empty to follow the global setting.'
                    )}
                  </p>
                )}

                <FormField
                  control={form.control}
                  name='quota_cap'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{t('Balance cap (quota units)')}</FormLabel>
                      <FormControl>
                        <Input
                          type='number'
                          min={0}
                          value={field.value ?? ''}
                          onChange={(e) =>
                            field.onChange(
                              e.target.value === ''
                                ? undefined
                                : Number(e.target.value)
                            )
                          }
                          placeholder={t('Leave empty for no cap')}
                        />
                      </FormControl>
                      <FormDescription>
                        {t(
                          'Gift credits (check-in, redemption codes, invite transfers) cannot push the balance above this cap. Paid top-ups are unaffected.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </SideDrawerSection>

              {canEditAdminPermissions &&
                targetIsAdmin &&
                permissionCatalog.resources.length > 0 && (
                  <SideDrawerSection>
                    <h3 className='text-sm font-medium'>
                      {t('Admin Permissions')}
                    </h3>
                    <p className='text-muted-foreground text-xs'>
                      {t(
                        'Default administrator permissions can be overridden for this user.'
                      )}
                    </p>
                    <FormField
                      control={form.control}
                      name='admin_permissions'
                      render={({ field }) => {
                        const selected = normalizeAdminPermissions(
                          field.value,
                          permissionCatalog
                        )
                        return (
                          <FormItem>
                            <PermissionMatrix
                              resources={permissionCatalog.resources}
                              value={selected}
                              onChange={field.onChange}
                            />
                            <FormMessage />
                          </FormItem>
                        )
                      }}
                    />
                    {currentUser && (
                      <p className='text-muted-foreground text-xs'>
                        {hasPermission(
                          currentUser,
                          ADMIN_PERMISSION_RESOURCES.CHANNEL,
                          ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
                        )
                          ? t(
                              'Your account can edit sensitive channel settings.'
                            )
                          : t(
                              'Your account cannot edit sensitive channel settings.'
                            )}
                      </p>
                    )}
                  </SideDrawerSection>
                )}

              {/* Binding Information (Read-only) */}
              {isUpdate && (
                <SideDrawerSection>
                  <h3 className='text-sm font-medium'>
                    {t('Binding Information')}
                  </h3>
                  <p className='text-muted-foreground text-xs'>
                    {t(
                      'Third-party account bindings (read-only, managed by user in Security & Access)'
                    )}
                  </p>

                  <div className='flex flex-col gap-3'>
                    {BINDING_FIELDS.map(({ key, label }) => (
                      <div key={key}>
                        <Label className='text-muted-foreground text-xs'>
                          {t(label)}
                        </Label>
                        <Input
                          value={
                            (currentRow?.[key as keyof User] as string) || '-'
                          }
                          disabled
                          className='mt-1'
                        />
                      </div>
                    ))}
                  </div>
                </SideDrawerSection>
              )}
            </form>
          </Form>
          <SheetFooter className={sideDrawerFooterClassName()}>
            <SheetClose render={<Button variant='outline' />}>
              {t('Close')}
            </SheetClose>
            <Button
              form='user-form'
              type='submit'
              disabled={
                isSubmitting ||
                isUserLoading ||
                (!isUpdate && !groupsData?.data?.length)
              }
            >
              {isSubmitting ? t('Saving...') : t('Save changes')}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>

      {/* Adjust Quota Dialog */}
      {currentRow && (
        <UserQuotaDialog
          open={quotaDialogOpen}
          onOpenChange={setQuotaDialogOpen}
          userId={currentRow.id}
          currentQuota={parseQuotaFromDollars(currentQuotaRaw || 0)}
          onSuccess={refreshUserData}
        />
      )}
    </>
  )
}
