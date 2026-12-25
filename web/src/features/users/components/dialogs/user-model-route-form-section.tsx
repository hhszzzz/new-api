import { Loader2, TriangleAlert } from 'lucide-react'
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
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { MultiSelect } from '@/components/multi-select'
import { Button } from '@/components/ui/button'
import { ComboboxInput } from '@/components/ui/combobox-input'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import type { useUserModelRoutesDialogController } from './use-user-model-routes-dialog-controller'

type UserModelRoutesDialogController = ReturnType<
  typeof useUserModelRoutesDialogController
>

// Mirrors UserModelRouteMaxInjectPrompt in model/user_model_route.go.
const INJECT_PROMPT_MAX_LENGTH = 8000

export function UserModelRouteFormSection(props: {
  controller: UserModelRoutesDialogController
  onReset: () => void
}) {
  const { t } = useTranslation()
  const {
    draft,
    setDraft,
    editingId,
    saving,
    editorFailed,
    candidatesQuery,
    editorLoading,
    sourceModelOptions,
    targetModelOptions,
    executionGroupOptions,
    applicableGroupOptions,
    channelQueryReady,
    channelOptions,
    selectedPoolValues,
    channelsFailed,
    channelsQuery,
    channelsLoading,
    updateChannelSelection,
    invalidSelectedChannelIds,
  } = props.controller
  return (
    <section className='space-y-4 rounded-md border p-4'>
      <div className='flex items-center justify-between gap-3'>
        <div>
          <h3 className='text-sm font-medium'>
            {editingId ? t('Edit model route') : t('New model route')}
          </h3>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Keep the requested model name while selecting a different upstream target'
            )}
          </p>
        </div>
        {editingId ? (
          <Button
            variant='ghost'
            size='sm'
            onClick={props.onReset}
            disabled={saving}
          >
            {t('Clear')}
          </Button>
        ) : null}
      </div>

      {editorFailed && (
        <ErrorState
          title={t('Failed to load')}
          onRetry={() => {
            void candidatesQuery.refetch()
          }}
          className='min-h-32 py-6'
        />
      )}
      {!editorFailed && editorLoading && (
        <div className='text-muted-foreground flex min-h-32 items-center justify-center text-sm'>
          <Loader2 className='mr-2 size-4 animate-spin' />
          {t('Loading...')}
        </div>
      )}
      {!editorFailed && !editorLoading && (
        <>
          <div className='grid gap-4 sm:grid-cols-2'>
            <div className='space-y-2'>
              <Label htmlFor='route-source-model'>{t('Source model')}</Label>
              <ComboboxInput
                id='route-source-model'
                options={sourceModelOptions}
                value={draft.source_model}
                onValueChange={(value) =>
                  setDraft((current) => ({
                    ...current,
                    source_model: value,
                  }))
                }
                placeholder={t('Select source model')}
                emptyText={t('No models found')}
              />
            </div>
            <div className='space-y-2'>
              <Label htmlFor='route-target-model'>{t('Target model')}</Label>
              <ComboboxInput
                id='route-target-model'
                options={targetModelOptions}
                value={draft.target_model}
                onValueChange={(value) =>
                  setDraft((current) => ({
                    ...current,
                    target_model: value,
                    channel_ids:
                      current.target_model === value ? current.channel_ids : [],
                  }))
                }
                placeholder={t('Select or enter target model')}
                emptyText={t('No models found')}
                allowCustomValue
              />
            </div>
          </div>

          <div className='space-y-2'>
            <Label htmlFor='route-pool-name'>{t('Channel pool name')}</Label>
            <Input
              id='route-pool-name'
              value={draft.pool_name}
              onChange={(event) => {
                const poolName = event.currentTarget.value
                setDraft((current) => ({
                  ...current,
                  pool_name: poolName,
                }))
              }}
              placeholder={
                draft.source_model && draft.target_model
                  ? `${draft.source_model} -> ${draft.target_model}`
                  : t('Optional channel pool name')
              }
              maxLength={191}
            />
          </div>

          <div className='space-y-2'>
            <Label htmlFor='route-inject-prompt'>
              {t('Injected system prompt')}
            </Label>
            <Textarea
              id='route-inject-prompt'
              value={draft.inject_prompt}
              onChange={(event) => {
                const injectPrompt = [...event.currentTarget.value]
                  .slice(0, INJECT_PROMPT_MAX_LENGTH)
                  .join('')
                setDraft((current) => ({
                  ...current,
                  inject_prompt: injectPrompt,
                }))
              }}
              placeholder={t(
                'Optional. Placed ahead of both the caller and channel system prompts.'
              )}
              rows={4}
              aria-describedby='route-inject-prompt-hint'
            />
            <p
              id='route-inject-prompt-hint'
              className='text-muted-foreground text-xs'
            >
              {t(
                'Applied only when this route is used. It takes priority over the channel system prompt.'
              )}{' '}
              <span className='tabular-nums'>
                {[...draft.inject_prompt].length}/{INJECT_PROMPT_MAX_LENGTH}
              </span>
            </p>
          </div>

          <div className='space-y-2'>
            <Label htmlFor='route-execution-groups'>
              {t('Execution groups')}
            </Label>
            <MultiSelect
              id='route-execution-groups'
              options={executionGroupOptions}
              selected={draft.execution_groups}
              onChange={(executionGroupsValue) =>
                setDraft((current) => ({
                  ...current,
                  execution_groups: executionGroupsValue,
                }))
              }
              placeholder={t('Select execution groups')}
              maxVisibleChips={5}
            />
            <p className='text-muted-foreground text-xs'>
              {t('Channels can be selected across the chosen execution groups')}
            </p>
          </div>

          <div className='flex items-center justify-between gap-3 rounded-md border px-3 py-2'>
            <div className='space-y-1'>
              <Label htmlFor='route-all-groups'>{t('All user groups')}</Label>
              <p className='text-muted-foreground text-xs'>
                {t('Apply this route to every group assigned to the user')}
              </p>
            </div>
            <Switch
              id='route-all-groups'
              checked={draft.all_groups}
              onCheckedChange={(allGroups) =>
                setDraft((current) => ({
                  ...current,
                  all_groups: allGroups,
                }))
              }
              aria-label={t('All user groups')}
            />
          </div>

          {!draft.all_groups && (
            <div className='space-y-2'>
              <Label htmlFor='route-applicable-groups'>
                {t('Applicable groups')}
              </Label>
              <MultiSelect
                id='route-applicable-groups'
                options={applicableGroupOptions}
                selected={draft.groups}
                onChange={(groupsValue) =>
                  setDraft((current) => ({
                    ...current,
                    groups: groupsValue,
                  }))
                }
                placeholder={t('Select applicable groups')}
              />
            </div>
          )}

          <div className='space-y-2'>
            <Label htmlFor='route-channel-pool'>{t('Channel pool')}</Label>
            {channelsFailed && channelQueryReady ? (
              <ErrorState
                title={t('Failed to load')}
                onRetry={() => channelsQuery.refetch()}
                className='min-h-32 py-6'
              />
            ) : (
              <MultiSelect
                id='route-channel-pool'
                options={channelOptions}
                selected={selectedPoolValues}
                onChange={updateChannelSelection}
                placeholder={t('Select channels')}
                emptyText={
                  channelsLoading ? t('Loading...') : t('No channels found')
                }
                disabled={!channelQueryReady || channelsLoading}
                maxVisibleChips={4}
              />
            )}
            <p className='text-muted-foreground text-xs'>
              {t(
                'Channel priority, weight, affinity, and retry rules remain active'
              )}
            </p>
            {invalidSelectedChannelIds.length > 0 ? (
              <div
                role='alert'
                className='text-destructive flex items-start gap-2 text-xs'
              >
                <TriangleAlert className='mt-0.5 size-3.5 shrink-0' />
                <span>
                  {t(
                    'This route contains unavailable channels: {{channels}}. Select a valid channel pool before saving.',
                    { channels: invalidSelectedChannelIds.join(', ') }
                  )}
                </span>
              </div>
            ) : null}
          </div>
        </>
      )}
    </section>
  )
}
