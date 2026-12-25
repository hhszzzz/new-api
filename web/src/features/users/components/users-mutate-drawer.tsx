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
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { getPricing } from '@/features/pricing/api'
import { useLatestAsyncTask } from '@/hooks/use-latest-async-task'
import { useLatestFormLoad } from '@/hooks/use-latest-form-load'
import {
  EMPTY_PERMISSION_CATALOG,
  normalizeAdminPermissions,
} from '@/lib/admin-permissions'
import { getCurrencyDisplay, getCurrencyLabel } from '@/lib/currency'
import { parseQuotaFromDollars } from '@/lib/format'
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
import { ERROR_MESSAGES, SUCCESS_MESSAGES } from '../constants'
import {
  userFormSchema,
  type UserFormValues,
  USER_FORM_DEFAULT_VALUES,
  transformFormDataToPayload,
  transformUserToFormDefaults,
} from '../lib'
import type { User } from '../types'
import { UserQuotaDialog } from './user-quota-dialog'
import {
  AdminAndBindingSection,
  BasicAccountSection,
  CheckinQuotaSection,
  ModelAccessSection,
  QuotaAndGroupSection,
  RateLimitPrioritySection,
} from './users-mutate-drawer-sections'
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

  const sectionProps = {
    form,
    isUpdate,
    currentRow,
    groupOptions,
    groupsQuery,
    groupsData,
    selectedGroups,
    primaryGroup,
    currencyLabel,
    tokensOnly,
    setQuotaDialogOpen,
    modelLimitsEnabled,
    modelBlocklistEnabled,
    modelOptions,
    checkinMode,
    canEditAdminPermissions,
    targetIsAdmin,
    permissionCatalog,
    currentUser,
  }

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
              <BasicAccountSection {...sectionProps} />

              <QuotaAndGroupSection {...sectionProps} />

              <RateLimitPrioritySection {...sectionProps} />

              <ModelAccessSection {...sectionProps} />

              <CheckinQuotaSection {...sectionProps} />

              <AdminAndBindingSection {...sectionProps} />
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
