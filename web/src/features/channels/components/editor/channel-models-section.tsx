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
import {
  ArrowRightLeft,
  PanelLeftOpen,
  Sparkles,
  Copy,
  FileText,
  Eraser,
  Route,
  Settings,
} from 'lucide-react'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { MultiSelect } from '@/components/multi-select'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  CHANNEL_TYPE_NEW_API,
  FIELD_DESCRIPTIONS,
  FIELD_PLACEHOLDERS,
} from '../../constants'
import { ChannelPluginExtensions } from '../channel-plugin-extensions'
import { ChannelModelsSection } from '../drawers/sections'
import { UpstreamModelSelection } from '../upstream-model-selection'
import { formatModelNames } from './channel-editor-form-utils'
import type { ChannelEditorSectionProps } from './channel-editor-section-context'

export function ChannelModelsEditorSection(props: ChannelEditorSectionProps) {
  return (
    <div className='scroll-mt-4'>
      <ChannelModelsSection>
        <div className='space-y-5'>
          <div className='border-border/60 bg-muted/10 rounded-lg border p-4'>
            {props.currentType === CHANNEL_TYPE_NEW_API &&
              props.canBindTaskPlugin &&
              props.taskPluginOptionsQuery.isSuccess &&
              !props.showProviderPicker && (
                <FormField
                  control={props.form.control}
                  name='task_extend_plugin_keys'
                  render={({ field }) => (
                    <FormItem className='mb-4'>
                      <FormLabel>{props.t('Upstream task plugins')}</FormLabel>
                      <FormControl>
                        <MultiSelect
                          options={props.taskPluginExtensionOptions}
                          selected={field.value ?? []}
                          onChange={props.handleTaskExtendPluginKeysChange}
                          placeholder={props.t(
                            'Select the task plugins installed on the upstream gateway'
                          )}
                          maxVisibleChips={8}
                          disabled={!props.canEditSensitive}
                        />
                      </FormControl>
                      <FormDescription>
                        {props.t(
                          'This channel serves the models of every selected plugin. The upstream New API gateway must have the same plugins installed.'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            <FormField
              control={props.form.control}
              name='models'
              render={() => (
                <FormItem
                  role='group'
                  aria-label={props.t('Models')}
                  className='space-y-3'
                >
                  <div className='flex items-start justify-between gap-3'>
                    <div className='min-w-0 space-y-1'>
                      <FormLabel required={!props.modelsOptional}>
                        {props.t('Models')}
                      </FormLabel>
                      <FormDescription>
                        {props.t(FIELD_DESCRIPTIONS.MODELS)}
                      </FormDescription>
                    </div>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => props.setModelConfiguration({})}
                      disabled={
                        props.currentModelsArray.length === 0 &&
                        !props.pluginExtensions.some(
                          (plugin) => plugin.models.length > 0
                        )
                      }
                    >
                      <Settings className='mr-2 h-4 w-4' aria-hidden='true' />
                      {props.t('Configure Models')}
                    </Button>
                  </div>
                  <FormControl>
                    <MultiSelect
                      options={props.modelOptions}
                      selected={props.currentModelsArray}
                      onChange={props.handleModelsChange}
                      placeholder={props.t('Select models or add custom ones')}
                      allowCreate
                      createLabel='Add custom model "{{value}}"'
                      maxVisibleChips={8}
                      copyChipOnClick
                    />
                  </FormControl>
                  <div className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs'>
                    <Route className='size-3.5 shrink-0' aria-hidden='true' />
                    {props.mappingCount > 0 && (
                      <span>
                        {props.t('{{count}} model(s) redirected', {
                          count: props.mappingCount,
                        })}
                      </span>
                    )}
                    <Button
                      type='button'
                      variant='link'
                      size='sm'
                      className='h-auto p-0 text-xs'
                      onClick={() => props.setConfigurationSection('routing')}
                    >
                      {props.mappingCount > 0
                        ? props.t('Edit mapping')
                        : props.t('Set up model redirects')}
                    </Button>
                  </div>
                  {props.canBindTaskPlugin &&
                    props.canHavePluginExtensions &&
                    !props.showProviderPicker && (
                      <>
                        {props.taskPluginOptionsQuery.isLoading && (
                          <LoadingState
                            inline
                            message={props.t('Loading plugins...')}
                          />
                        )}
                        {props.taskPluginOptionsQuery.isError && (
                          <ErrorState
                            className='min-h-0 p-3'
                            title={props.t('Failed to load plugins')}
                            onRetry={() => {
                              void props.taskPluginOptionsQuery.refetch()
                            }}
                          />
                        )}
                        <ChannelPluginExtensions
                          plugins={props.pluginExtensions}
                          selected={props.currentModelsArray}
                          onConfigure={(pluginKey) =>
                            props.setModelConfiguration({ pluginKey })
                          }
                        />
                      </>
                    )}
                  {props.modelMappingGuardrail.exposedTargetModels.length >
                    0 && (
                    <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
                      <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                        <span>
                          {props.t('The mapped upstream model(s)')}{' '}
                          {formatModelNames(
                            props.modelMappingGuardrail.exposedTargetModels
                          )}{' '}
                          {props.t(
                            'are also listed here. Remove them from Models to keep the `/v1/models` response user-friendly and hide vendor-specific names.'
                          )}
                        </span>
                        <div className='flex shrink-0 flex-wrap gap-2'>
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() => {
                              const hiddenTargets = new Set(
                                props.modelMappingGuardrail.exposedTargetModels
                              )
                              props.updateModels(
                                props.currentModelsArray.filter(
                                  (model) => !hiddenTargets.has(model)
                                )
                              )
                            }}
                          >
                            {props.t('Remove mapped targets')}
                          </Button>
                          <Button
                            type='button'
                            variant='ghost'
                            size='sm'
                            onClick={() =>
                              props.setConfigurationSection('routing')
                            }
                          >
                            {props.t('View mapping')}
                          </Button>
                        </div>
                      </AlertDescription>
                    </Alert>
                  )}
                  <FormMessage />
                </FormItem>
              )}
            />

            {props.modelFetchable && (
              <div aria-live='polite' className='mt-4 space-y-3'>
                {props.discovery.status === 'loading' && (
                  <LoadingState
                    className='min-h-0 py-4'
                    message={props.t('Fetching models...')}
                  />
                )}
                {props.discovery.status === 'error' && (
                  <ErrorState
                    className='min-h-0 p-3'
                    title={props.t('Failed to fetch models')}
                    description={getServerErrorMessage(
                      props.discovery.error,
                      props.t('Failed to fetch models')
                    )}
                    onRetry={() => {
                      void props.handleFetchModels()
                    }}
                  />
                )}
                {props.discovery.status === 'stale' && (
                  <Alert>
                    <AlertDescription>
                      {props.t(
                        'Connection settings changed. Fetch models again to refresh the list.'
                      )}
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={props.handleFetchModels}
                      >
                        {props.t('Fetch Models')}
                      </Button>
                    </AlertDescription>
                  </Alert>
                )}
                {props.discovery.status === 'success' &&
                  props.discovery.models.length === 0 && (
                    <EmptyState
                      className='min-h-0 p-3'
                      title={props.t('No models returned by the upstream')}
                      description={props.t(
                        'You can add models manually or try fetching again.'
                      )}
                      action={
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={props.handleFetchModels}
                        >
                          {props.t('Retry')}
                        </Button>
                      }
                    />
                  )}
                {props.discovery.status === 'success' &&
                  props.discovery.models.length > 0 && (
                    <div className='space-y-3'>
                      <UpstreamModelSelection
                        models={props.discovery.models}
                        selected={props.currentModelsArray}
                        existingModels={
                          props.isEditing
                            ? props.initialModelsRef.current
                            : props.currentModelsArray
                        }
                        onChange={props.handleModelsChange}
                        showChanges={props.isEditing}
                        redirectModels={props.redirectModelList}
                        redirectSourceModels={props.redirectModelKeyList}
                        onRedirectModel={props.handleFetchedRedirect}
                        aliases={props.upstreamAliases}
                      />
                      <div className='flex flex-wrap items-center justify-between gap-2'>
                        <p className='text-muted-foreground text-xs'>
                          {props.t(
                            'Redirect fetched upstream names to the names your users call.'
                          )}
                        </p>
                        <div className='flex flex-wrap gap-2'>
                          {props.viewportWide && (
                            <Button
                              type='button'
                              variant='outline'
                              size='sm'
                              onClick={
                                props.redirectPanelOpen
                                  ? props.closeRedirectPanel
                                  : props.openRedirectPanel
                              }
                            >
                              <PanelLeftOpen aria-hidden='true' />
                              {props.redirectPanelOpen
                                ? props.t('Hide redirect panel')
                                : props.t('Redirect panel')}
                            </Button>
                          )}
                          <Button
                            type='button'
                            variant='outline'
                            size='sm'
                            onClick={() =>
                              props.setBatchMapping({
                                source: 'upstream',
                              })
                            }
                          >
                            <ArrowRightLeft aria-hidden='true' />
                            {props.t('Batch redirect')}
                          </Button>
                        </div>
                      </div>
                    </div>
                  )}
                {props.isEditing && !props.previewModels && (
                  <p className='text-muted-foreground text-xs'>
                    {props.t(
                      'Model discovery uses the saved channel connection settings.'
                    )}
                  </p>
                )}
                {!props.isEditing && props.isBatchMode && (
                  <p className='text-muted-foreground text-xs'>
                    {props.t(
                      'Model discovery uses the first key; other keys are not tested.'
                    )}
                  </p>
                )}
              </div>
            )}

            <Separator className='my-4' />

            <div className='space-y-3'>
              <div>
                <p className='text-sm font-medium'>
                  {props.t('Quick actions')}
                </p>
                <p className='text-muted-foreground text-xs'>
                  {props.t(
                    'Use presets or upstream discovery to populate the model list faster.'
                  )}
                </p>
              </div>
              <div className='flex flex-wrap gap-2'>
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={props.handleFillRelatedModels}
                  disabled={!props.basicModels.length}
                >
                  <FileText className='mr-2 h-4 w-4' aria-hidden='true' />
                  {props.t('Fill Related Models')}
                </Button>
                {props.modelFetchable && (
                  <>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={props.handleFetchModels}
                      disabled={
                        !props.canDiscoverModels ||
                        props.discovery.status === 'loading'
                      }
                    >
                      <Sparkles className='mr-2 h-4 w-4' aria-hidden='true' />
                      {props.t('Fetch from Upstream')}
                    </Button>
                    {!props.canDiscoverModels && (
                      <span className='text-muted-foreground basis-full text-xs'>
                        {props.t('No permission to perform this action')}
                      </span>
                    )}
                  </>
                )}
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={props.handleCopyModels}
                  disabled={props.currentModelsArray.length === 0}
                >
                  <Copy className='mr-2 h-4 w-4' aria-hidden='true' />
                  {props.t('Copy All')}
                </Button>
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={props.handleClearModels}
                  disabled={props.currentModelsArray.length === 0}
                >
                  <Eraser className='mr-2 h-4 w-4' aria-hidden='true' />
                  {props.t('Clear All')}
                </Button>
              </div>
              {props.prefillGroups.length > 0 && (
                <div className='flex flex-wrap items-center gap-2'>
                  <span className='text-muted-foreground text-xs'>
                    {props.t('Preset groups')}:
                  </span>
                  {props.prefillGroups.map((group) => (
                    <Button
                      key={group.id}
                      type='button'
                      variant='secondary'
                      size='sm'
                      onClick={() => props.handleAddPrefillGroup(group)}
                    >
                      {group.name}
                    </Button>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div className='border-border/60 rounded-lg border p-4'>
            <FormField
              control={props.form.control}
              name='group'
              render={({ field }) => (
                <FormItem className='space-y-3'>
                  <div className='space-y-1'>
                    <FormLabel required>{props.t('Groups')}</FormLabel>
                    <FormDescription>
                      {props.t(FIELD_DESCRIPTIONS.GROUP)}
                    </FormDescription>
                  </div>
                  <FormControl>
                    {props.isLoadingGroups ? (
                      <Skeleton className='h-10 w-full' />
                    ) : (
                      <MultiSelect
                        options={props.groupOptions}
                        selected={field.value}
                        onChange={field.onChange}
                        placeholder={props.t(FIELD_PLACEHOLDERS.GROUP)}
                      />
                    )}
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          </div>
        </div>
      </ChannelModelsSection>
    </div>
  )
}
