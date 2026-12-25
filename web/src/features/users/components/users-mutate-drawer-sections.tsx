import { Pencil } from 'lucide-react'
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
import type { Dispatch, SetStateAction } from 'react'
import type { UseFormReturn } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { SideDrawerSection } from '@/components/drawer-layout'
import { MultiSelect } from '@/components/multi-select'
import { PasswordInput } from '@/components/password-input'
import { PasswordStrength } from '@/components/password-strength'
import { PermissionMatrix } from '@/components/permission-matrix'
import { Button } from '@/components/ui/button'
import {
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
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  type EMPTY_PERMISSION_CATALOG,
  hasPermission,
  normalizeAdminPermissions,
} from '@/lib/admin-permissions'
import { formatQuota, parseQuotaFromDollars } from '@/lib/format'
import type { AuthUser } from '@/stores/auth-store'

import { BINDING_FIELDS } from '../constants'
import type { UserFormValues } from '../lib'
import type { User } from '../types'

type Props = {
  form: UseFormReturn<UserFormValues>
  isUpdate: boolean
  currentRow?: User
  groupOptions: Array<{ value: string; label: string }>
  groupsQuery: { isError: boolean; isSuccess: boolean }
  groupsData?: { data?: string[] }
  selectedGroups: string[]
  primaryGroup?: string
  currencyLabel: string
  tokensOnly: boolean
  setQuotaDialogOpen: Dispatch<SetStateAction<boolean>>
  modelLimitsEnabled: boolean
  modelBlocklistEnabled: boolean
  modelOptions: Array<{ value: string; label: string }>
  checkinMode: string
  canEditAdminPermissions: boolean
  targetIsAdmin: boolean
  permissionCatalog: typeof EMPTY_PERMISSION_CATALOG
  currentUser?: AuthUser | null
}

export function BasicAccountSection(props: Props) {
  const { t } = useTranslation()
  const { form, isUpdate } = props
  return (
    <SideDrawerSection>
      <h3 className='text-sm font-medium'>{t('Basic Information')}</h3>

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
                  value !== null && field.onChange(Number.parseInt(value))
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
                    <SelectItem value='1'>{t('Common User')}</SelectItem>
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
              <Input {...field} placeholder={t('Enter display name')} />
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
                !isUpdate || field.value ? 'user-password-strength' : undefined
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
  )
}

export function QuotaAndGroupSection(props: Props) {
  const { t } = useTranslation()
  const {
    form,
    isUpdate,
    groupOptions,
    groupsQuery,
    groupsData,
    selectedGroups,
    primaryGroup,
    currencyLabel,
    tokensOnly,
    setQuotaDialogOpen,
  } = props
  return (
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
                  if (!primaryGroup || !values.includes(primaryGroup)) {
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
                  {t('No user groups are configured for new accounts')}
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
              onValueChange={(value) => value !== null && field.onChange(value)}
              value={field.value || null}
              disabled={selectedGroups.length === 0}
            >
              <FormControl>
                <SelectTrigger>
                  <SelectValue placeholder={t('Select a default group')} />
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
                  {formatQuota(parseQuotaFromDollars(field.value || 0))}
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
                    placeholder={t('Admin notes (only visible to admins)')}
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
  )
}

export function RateLimitPrioritySection(props: Props) {
  const { t } = useTranslation()
  const { form } = props
  return (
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
              <FormLabel>{t('Streaming tokens per second')}</FormLabel>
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
  )
}

export function ModelAccessSection(props: Props) {
  const { t } = useTranslation()
  const { form, modelLimitsEnabled, modelBlocklistEnabled, modelOptions } =
    props
  return (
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
  )
}

export function CheckinQuotaSection(props: Props) {
  const { t } = useTranslation()
  const { form, checkinMode } = props
  return (
    <SideDrawerSection>
      <h3 className='text-sm font-medium'>{t('Check-in & Quota Cap')}</h3>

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
                <SelectItem value='allow'>{t('Allow check-in')}</SelectItem>
                <SelectItem value='deny'>{t('Deny check-in')}</SelectItem>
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
                    e.target.value === '' ? undefined : Number(e.target.value)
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
  )
}

export function AdminAndBindingSection(props: Props) {
  const { t } = useTranslation()
  const {
    form,
    isUpdate,
    currentRow,
    canEditAdminPermissions,
    targetIsAdmin,
    permissionCatalog,
    currentUser,
  } = props
  return (
    <>
      {canEditAdminPermissions &&
        targetIsAdmin &&
        permissionCatalog.resources.length > 0 && (
          <SideDrawerSection>
            <h3 className='text-sm font-medium'>{t('Admin Permissions')}</h3>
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
                  ? t('Your account can edit sensitive channel settings.')
                  : t('Your account cannot edit sensitive channel settings.')}
              </p>
            )}
          </SideDrawerSection>
        )}

      {/* Binding Information (Read-only) */}
      {isUpdate && (
        <SideDrawerSection>
          <h3 className='text-sm font-medium'>{t('Binding Information')}</h3>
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
                  value={(currentRow?.[key as keyof User] as string) || '-'}
                  disabled
                  className='mt-1'
                />
              </div>
            ))}
          </div>
        </SideDrawerSection>
      )}
    </>
  )
}
