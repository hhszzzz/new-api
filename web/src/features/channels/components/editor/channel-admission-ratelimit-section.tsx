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
// @ts-nocheck
import {
  Ban,
  CalendarClock,
  ShieldCheck,
  SlidersHorizontal,
} from 'lucide-react'

import { ClientMultiSelect } from '@/components/client-multi-select'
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
import { ChannelModelConcurrencyLimitEditor } from '@/features/channels/components/channel-model-concurrency-limit-editor'
import { ChannelUserRateLimitEditor } from '@/features/channels/components/channel-user-rate-limit-editor'
import { CLIENT_POLICY_MODE_LABEL_KEYS } from '@/lib/client-policy'

import { normalizeChannelSchedule } from '../../lib/channel-schedule'
import { ChannelScheduleEditor } from '../channel-schedule-editor'
import type { ChannelEditorSectionProps } from './channel-editor-section-context'
import { ChannelEditorCardHeading as CardHeading } from './channel-editor-section-heading'

export function ChannelAdmissionRatelimitSection(
  props: ChannelEditorSectionProps
) {
  return (
    <>
      {' '}
      <div className='space-y-4 rounded-lg border p-4'>
        <CardHeading
          title={props.t('Scheduled access')}
          icon={<CalendarClock className='size-4' />}
        />
        <FormField
          control={props.form.control}
          name='schedule'
          render={({ field }) => (
            <FormItem>
              <ChannelScheduleEditor
                value={normalizeChannelSchedule(field.value)}
                onChange={field.onChange}
                state={props.channelData?.data?.schedule_state}
              />
              <FormMessage />
            </FormItem>
          )}
        />
      </div>
      <fieldset
        disabled={props.sensitiveLocked || props.isSubmitting}
        className='space-y-4 rounded-lg border p-4 disabled:opacity-60'
      >
        <CardHeading
          title={props.t('Quota cooldown')}
          icon={<CalendarClock className='size-4' />}
        />
        <FormField
          control={props.form.control}
          name='quota_cooldown_enabled'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between'>
              <div className='space-y-0.5'>
                <FormLabel>
                  {props.t('Cool down on hard quota limits')}
                </FormLabel>
                <FormDescription>
                  {props.t(
                    'Pause this channel after an explicit upstream quota exhaustion. Ordinary rate limits do not trigger cooldown.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </FormItem>
          )}
        />
        {props.form.watch('quota_cooldown_enabled') && (
          <>
            <FormField
              control={props.form.control}
              name='quota_cooldown_mode'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{props.t('Cooldown mode')}</FormLabel>
                  <FormControl>
                    <Select value={field.value} onValueChange={field.onChange}>
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value='fixed'>
                          {props.t('Fixed duration')}
                        </SelectItem>
                        <SelectItem value='daily_reset'>
                          {props.t('Daily reset time')}
                        </SelectItem>
                        <SelectItem value='upstream_reset'>
                          {props.t('Upstream reset time')}
                        </SelectItem>
                      </SelectContent>
                    </Select>
                  </FormControl>
                </FormItem>
              )}
            />
            {props.form.watch('quota_cooldown_mode') === 'fixed' ? (
              <FormField
                control={props.form.control}
                name='quota_cooldown_duration_seconds'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {props.t('Cooldown duration (seconds)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={60}
                        max={2_592_000}
                        step={60}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            ) : null}
            {props.form.watch('quota_cooldown_mode') === 'daily_reset' ? (
              <div className='grid gap-4 sm:grid-cols-2'>
                <FormField
                  control={props.form.control}
                  name='quota_cooldown_daily_reset_time'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{props.t('Daily reset time')}</FormLabel>
                      <FormControl>
                        <Input type='time' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={props.form.control}
                  name='quota_cooldown_timezone'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{props.t('Time zone')}</FormLabel>
                      <FormControl>
                        <Input placeholder='UTC' {...field} />
                      </FormControl>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </div>
            ) : null}
            {props.form.watch('quota_cooldown_mode') !== 'fixed' && (
              <FormField
                control={props.form.control}
                name='quota_cooldown_fallback_duration_seconds'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {props.t('Fallback cooldown (seconds)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={60}
                        max={2_592_000}
                        step={60}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t(
                        'Used when the upstream reset time is unavailable or invalid.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
            <FormField
              control={props.form.control}
              name='quota_cooldown_match_phrases'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{props.t('Additional quota phrases')}</FormLabel>
                  <FormControl>
                    <Textarea
                      value={field.value}
                      onChange={field.onChange}
                      rows={3}
                    />
                  </FormControl>
                  <FormDescription>
                    {props.t(
                      'One phrase per line. These phrases are checked only on upstream 403, 429, or 402 errors.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </>
        )}
      </fieldset>
      <fieldset
        disabled={props.sensitiveLocked}
        className='space-y-4 rounded-lg border p-4 disabled:opacity-60'
      >
        <CardHeading
          title={props.t('Client access policy')}
          icon={<ShieldCheck className='size-4' />}
        />
        <FormField
          control={props.form.control}
          name='client_policy_mode'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Policy mode')}</FormLabel>
              <FormControl>
                <Select
                  value={field.value || 'unrestricted'}
                  onValueChange={field.onChange}
                >
                  <SelectTrigger>
                    <SelectValue>
                      {props.t(
                        CLIENT_POLICY_MODE_LABEL_KEYS[
                          field.value || 'unrestricted'
                        ]
                      )}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value='unrestricted'>
                        {props.t('Unrestricted')}
                      </SelectItem>
                      <SelectItem value='allow'>
                        {props.t('Allow only')}
                      </SelectItem>
                      <SelectItem value='deny'>{props.t('Deny')}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </FormControl>
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='client_policy_clients'
          render={() => (
            <FormItem>
              <FormLabel>{props.t('Client names')}</FormLabel>
              <FormControl>
                <ClientMultiSelect
                  selected={props.currentClientPolicyClientList}
                  onChange={(clients) =>
                    props.form.setValue(
                      'client_policy_clients',
                      clients.join(', '),
                      { shouldDirty: true }
                    )
                  }
                  disabled={props.currentClientPolicyMode === 'unrestricted'}
                />
              </FormControl>
              <FormDescription>
                {props.t(
                  'Choose built-in clients or add a custom name that matches an identification rule.'
                )}
              </FormDescription>
            </FormItem>
          )}
        />
      </fieldset>
      <div className='space-y-4 rounded-lg border p-4'>
        <CardHeading
          title={props.t('Channel Request Limits')}
          icon={<SlidersHorizontal className='size-4' />}
        />
        <FormField
          control={props.form.control}
          name='rpm_limit'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Requests per minute')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={1}
                  max={2_147_483_647}
                  step={1}
                  value={field.value ?? ''}
                  onChange={(event) =>
                    field.onChange(
                      event.target.value === ''
                        ? null
                        : Number(event.target.value)
                    )
                  }
                  placeholder={props.t('Unlimited')}
                />
              </FormControl>
              <FormDescription>
                {props.t(
                  'Counts each actual upstream relay attempt on this channel.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='concurrency_limit'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Concurrent requests')}</FormLabel>
              <FormControl>
                <Input
                  type='number'
                  min={1}
                  max={2_147_483_647}
                  step={1}
                  value={field.value ?? ''}
                  onChange={(event) =>
                    field.onChange(
                      event.target.value === ''
                        ? null
                        : Number(event.target.value)
                    )
                  }
                  placeholder={props.t('Unlimited')}
                />
              </FormControl>
              <FormDescription>
                {props.t(
                  'Capacity-full channels are skipped so another eligible channel can be tried.'
                )}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='user_rate_limits'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Per-user limits')}</FormLabel>
              <FormControl>
                <ChannelUserRateLimitEditor
                  value={field.value ?? []}
                  onChange={field.onChange}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='model_concurrency_limits'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Per-model concurrency limits')}</FormLabel>
              <FormControl>
                <ChannelModelConcurrencyLimitEditor
                  value={field.value ?? []}
                  onChange={field.onChange}
                  availableModels={props.currentModelsArray}
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />
      </div>
      <div className='space-y-4 rounded-lg border p-4'>
        <CardHeading
          title={props.t('Channel Admission Queue')}
          icon={<SlidersHorizontal className='size-4' />}
        />
        <div className='grid gap-3 sm:grid-cols-2'>
          <FormField
            control={props.form.control}
            name='admission_wait_timeout_ms'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Queue wait timeout (ms)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1_000}
                    max={300_000}
                    step={1_000}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.form.control}
            name='admission_heartbeat_interval_ms'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {props.t('Queue heartbeat interval (ms)')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1_000}
                    max={30_000}
                    step={1_000}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.form.control}
            name='admission_retry_after_seconds'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Retry-After (seconds)')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={300}
                    step={1}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.form.control}
            name='admission_max_waiting_total'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Maximum queued requests')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={1_000}
                    step={1}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.form.control}
            name='admission_max_waiting_per_user'
            render={({ field }) => (
              <FormItem>
                <FormLabel>
                  {props.t('Maximum queued requests per user')}
                </FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    min={1}
                    max={1_000}
                    step={1}
                    value={field.value}
                    onChange={(event) =>
                      field.onChange(Number(event.target.value))
                    }
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={props.form.control}
            name='admission_soup_mode'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Lower-priority release mode')}</FormLabel>
                <Select
                  value={field.value}
                  onValueChange={field.onChange}
                  items={[
                    { value: 'interval', label: props.t('Interval') },
                    { value: 'ratio', label: props.t('Admission ratio') },
                    { value: 'off', label: props.t('Off') },
                  ]}
                >
                  <FormControl>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                  </FormControl>
                  <SelectContent alignItemWithTrigger={false}>
                    <SelectGroup>
                      <SelectItem value='interval'>
                        {props.t('Interval')}
                      </SelectItem>
                      <SelectItem value='ratio'>
                        {props.t('Admission ratio')}
                      </SelectItem>
                      <SelectItem value='off'>{props.t('Off')}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <FormMessage />
              </FormItem>
            )}
          />
          {props.formValues.admission_soup_mode === 'interval' && (
            <>
              <FormField
                control={props.form.control}
                name='admission_soup_after_ms'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {props.t('Minimum queue age for a release (ms)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={0}
                        max={300_000}
                        step={1_000}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
              <FormField
                control={props.form.control}
                name='admission_soup_interval_ms'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>
                      {props.t('Minimum interval between releases (ms)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='number'
                        min={1_000}
                        max={600_000}
                        step={1_000}
                        value={field.value}
                        onChange={(event) =>
                          field.onChange(Number(event.target.value))
                        }
                      />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            </>
          )}
          {props.formValues.admission_soup_mode === 'ratio' && (
            <FormField
              control={props.form.control}
              name='admission_soup_ratio_percent'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>
                    {props.t('Lower-priority admission share (%)')}
                  </FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={1}
                      max={50}
                      step={1}
                      value={field.value}
                      onChange={(event) =>
                        field.onChange(Number(event.target.value))
                      }
                    />
                  </FormControl>
                  <FormDescription>
                    {props.t(
                      'Measured by admitted requests while a higher priority is waiting.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}
        </div>
      </div>
      <div className='space-y-4 rounded-lg border p-4'>
        <FormField
          control={props.form.control}
          name='disable_model_on_error'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between'>
              <div className='space-y-0.5'>
                <FormLabel>{props.t('Disable Model On Error')}</FormLabel>
                <FormDescription>
                  {props.t(
                    'On failure, automatically disable only the failing model on this channel instead of the whole channel. Automatic disabling applies to single-key channels; multi-key channels keep their existing key-level handling. Disabled models must be re-enabled manually.'
                  )}
                </FormDescription>
                {props.isMultiKeyChannel && (
                  <FormDescription>
                    {props.t(
                      'Automatic model-level disabling is unavailable for multi-key channels. Use Manage disabled models to disable a model manually.'
                    )}
                  </FormDescription>
                )}
              </div>
              <FormControl>
                <Switch
                  checked={field.value === true}
                  disabled={props.isMultiKeyChannel}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </FormItem>
          )}
        />
        <FormField
          control={props.form.control}
          name='prompt_audit_exempt'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between'>
              <div className='space-y-0.5'>
                <FormLabel>{props.t('Skip prompt inspection')}</FormLabel>
                <FormDescription>
                  {props.t(
                    'Requests from this channel skip prompt inspection. When prompt logging is enabled, they are still recorded as uninspected.'
                  )}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value === true}
                  onCheckedChange={field.onChange}
                />
              </FormControl>
            </FormItem>
          )}
        />
        {props.isEditing && props.channelId && (
          <Button
            type='button'
            variant='outline'
            onClick={() => props.setDisabledModelsDialogOpen(true)}
          >
            <Ban />
            {props.t('Manage disabled models')}
          </Button>
        )}
      </div>
    </>
  )
}
