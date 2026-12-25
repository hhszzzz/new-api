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
  ArrowRight,
  RefreshCw,
  Code,
  Route,
  SlidersHorizontal,
  Wand2,
} from 'lucide-react'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { JsonEditor } from '@/components/json-editor'
import { LearnMore } from '@/components/learn-more'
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
import { Input } from '@/components/ui/input'
import { PopoverDescription, PopoverTitle } from '@/components/ui/popover'
import { Switch } from '@/components/ui/switch'

import {
  CLAUDE_FIELD_PASSTHROUGH_TYPES,
  FIELD_DESCRIPTIONS,
  FIELD_PLACEHOLDERS,
  OPENAI_FIELD_PASSTHROUGH_TYPES,
} from '../../constants'
import { ChannelConfigurationStatusIndicator } from '../drawers/channel-configuration'
import { ChannelRequestPluginsField } from '../drawers/channel-request-plugins-field'
import { ModelMappingEditor } from '../model-mapping-editor'
import { formatModelNames } from './channel-editor-form-utils'
import {
  type ChannelEditorSectionProps,
  channelConfigurationBlockClassName,
  formatUnixTime,
} from './channel-editor-section-context'
import {
  ChannelEditorCardHeading as CardHeading,
  ChannelEditorSubHeading as SubHeading,
} from './channel-editor-section-heading'

export function ChannelRoutingProtocolSection(
  props: ChannelEditorSectionProps
) {
  const modelMappingFields = (
    <div
      role='group'
      aria-label={props.t('Model Mapping')}
      className={channelConfigurationBlockClassName(
        props.configuration.blocks.modelMapping
      )}
    >
      <FormField
        control={props.form.control}
        name='model_mapping'
        render={({ field }) => (
          <FormItem className='space-y-3'>
            <div className='flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between'>
              <div className='space-y-1'>
                <div className='flex items-center gap-2'>
                  <FormLabel className='mb-0'>
                    {props.t('Model Mapping')}
                  </FormLabel>
                  <ChannelConfigurationStatusIndicator
                    status={props.configuration.blocks.modelMapping}
                  />
                  <LearnMore
                    triggerProps={{
                      type: 'button',
                      'aria-label': props.t('How model mapping works'),
                      className: 'size-4 rounded-full',
                    }}
                    contentProps={{
                      collisionPadding: 16,
                      className:
                        'w-96 max-w-[calc(100vw-2rem)] gap-3 p-4 text-sm leading-6',
                    }}
                  >
                    <PopoverTitle className='text-foreground'>
                      {props.t('Request flow')}
                    </PopoverTitle>
                    <div className='space-y-2 font-mono'>
                      {props.mappingPreviewPairs.map((pair) => (
                        <div
                          key={`${pair.source}-${pair.target}`}
                          className='grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-start gap-3'
                        >
                          <span className='min-w-0 wrap-anywhere'>
                            {pair.source}
                          </span>
                          <ArrowRight
                            className='mt-1 size-4 shrink-0'
                            aria-hidden='true'
                          />
                          <span className='min-w-0 wrap-anywhere'>
                            {pair.target}
                          </span>
                        </div>
                      ))}
                      {props.remainingMappingCount > 0 && (
                        <div>
                          +{props.remainingMappingCount}{' '}
                          {props.t('more mapping')}
                          {props.remainingMappingCount > 1 ? 's' : ''}
                        </div>
                      )}
                    </div>
                    <PopoverDescription className='leading-6'>
                      {props.t(
                        'Users call the model on the left. The platform forwards the request to the upstream model on the right.'
                      )}
                    </PopoverDescription>
                  </LearnMore>
                </div>
                <FormDescription>
                  {props.t(FIELD_DESCRIPTIONS.MODEL_MAPPING)}
                </FormDescription>
              </div>
            </div>
            <FormControl>
              <ModelMappingEditor
                value={field.value || ''}
                onChange={field.onChange}
                disabled={props.isSubmitting}
                sourceModelOptions={props.currentModelsArray}
                targetModelOptions={props.modelOptions.map(
                  (option) => option.value
                )}
                onBatchAdd={
                  props.canBatchMap
                    ? () =>
                        props.setBatchMapping({
                          source: props.batchMappingSource,
                        })
                    : undefined
                }
                draftRequest={
                  props.redirectPanelActive ? null : props.mappingDraftRequest
                }
                onDraftRequestHandled={() => props.setMappingDraftRequest(null)}
              />
            </FormControl>
            {props.modelMappingGuardrail.invalidJson && (
              <Alert variant='destructive'>
                <AlertDescription>
                  {props.t('Model Mapping must be a JSON object like')}{' '}
                  <code className='font-mono'>{'{"gpt-4":"Azure-GPT4"}'}</code>
                  {props.t('. Please fix the JSON before saving.')}
                </AlertDescription>
              </Alert>
            )}
            {props.modelMappingGuardrail.missingSourceModels.length > 0 && (
              <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
                <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                  <span>
                    {props.t('Add')}{' '}
                    {formatModelNames(
                      props.modelMappingGuardrail.missingSourceModels
                    )}{' '}
                    {props.t(
                      'to the Models list so users can use them before the mapping sends traffic upstream.'
                    )}
                  </span>
                  <div className='flex shrink-0 flex-wrap gap-2'>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => {
                        props.updateModels([
                          ...props.currentModelsArray,
                          ...props.modelMappingGuardrail.missingSourceModels,
                        ])
                      }}
                    >
                      {props.t('Add missing models')}
                    </Button>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() =>
                        props.setConfigurationSection('connection')
                      }
                    >
                      {props.t('View models')}
                    </Button>
                  </div>
                </AlertDescription>
              </Alert>
            )}
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )

  const redirectPanelNotice = (
    <Alert>
      <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
        <span>
          {props.t('Model mappings are being edited in the floating panel.')}
        </span>
        <Button
          type='button'
          variant='outline'
          size='sm'
          onClick={props.closeRedirectPanel}
        >
          {props.t('Close the panel to edit here')}
        </Button>
      </AlertDescription>
    </Alert>
  )

  return (
    <>
      {props.redirectPanelActive ? redirectPanelNotice : modelMappingFields}
      <div
        role='group'
        aria-label={props.t('Routing Strategy')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.routingStrategy,
          'flex flex-col gap-4'
        )}
      >
        <SubHeading
          title={props.t('Routing Strategy')}
          status={props.configuration.blocks.routingStrategy}
          icon={<Route className='h-3.5 w-3.5' />}
          iconTone='info'
        />
        <div className='grid gap-4 sm:grid-cols-2'>
          <FormField
            control={props.form.control}
            name='priority'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Priority')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    placeholder='0'
                    {...field}
                    onChange={(e) => field.onChange(Number(e.target.value))}
                  />
                </FormControl>
                <FormDescription>
                  {props.t(FIELD_DESCRIPTIONS.PRIORITY)}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={props.form.control}
            name='weight'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Weight')}</FormLabel>
                <FormControl>
                  <Input
                    type='number'
                    placeholder='0'
                    {...field}
                    onChange={(e) => field.onChange(Number(e.target.value))}
                  />
                </FormControl>
                <FormDescription>
                  {props.t(FIELD_DESCRIPTIONS.WEIGHT)}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </div>

        <FormField
          control={props.form.control}
          name='test_model'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Test Model')}</FormLabel>
              <FormControl>
                <Input
                  placeholder={props.t(FIELD_PLACEHOLDERS.TEST_MODEL)}
                  {...field}
                />
              </FormControl>
              <FormDescription>
                {props.t(FIELD_DESCRIPTIONS.TEST_MODEL)}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />

        <FormField
          control={props.form.control}
          name='auto_ban'
          render={({ field }) => (
            <FormItem className='flex items-center justify-between'>
              <div className='space-y-0.5'>
                <FormLabel>{props.t('Auto Ban')}</FormLabel>
                <FormDescription>
                  {props.t(FIELD_DESCRIPTIONS.AUTO_BAN)}
                </FormDescription>
              </div>
              <FormControl>
                <Switch
                  checked={field.value === 1}
                  onCheckedChange={(checked) => field.onChange(checked ? 1 : 0)}
                />
              </FormControl>
            </FormItem>
          )}
        />
      </div>
      ) const upstreamModelDetectionFields = props.modelFetchable && (
      <div
        role='group'
        aria-label={props.t('Upstream Model Detection Settings')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.upstreamModelDetection,
          'flex flex-col gap-4'
        )}
      >
        <CardHeading
          title={props.t('Upstream Model Detection Settings')}
          status={props.configuration.blocks.upstreamModelDetection}
          icon={<RefreshCw className='h-4 w-4' />}
          iconTone='info'
        />
        <fieldset
          disabled={props.sensitiveLocked}
          className='space-y-4 disabled:opacity-60'
        >
          <div className='divide-border space-y-0 divide-y border-y'>
            <FormField
              control={props.form.control}
              name='upstream_model_update_check_enabled'
              render={({ field }) => (
                <FormItem className='flex items-center justify-between px-4 py-3'>
                  <div className='space-y-0.5'>
                    <FormLabel>
                      {props.t('Upstream Model Update Check')}
                    </FormLabel>
                    <FormDescription>
                      {props.t('Periodically check for upstream model changes')}
                    </FormDescription>
                    <FormMessage />
                  </div>
                  <FormControl>
                    <Switch
                      disabled={props.sensitiveLocked}
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
            <FormField
              control={props.form.control}
              name='upstream_model_update_auto_sync_enabled'
              render={({ field }) => (
                <FormItem className='flex items-center justify-between px-4 py-3'>
                  <div className='space-y-0.5'>
                    <FormLabel>
                      {props.t('Auto Sync Upstream Models')}
                    </FormLabel>
                    <FormDescription>
                      {props.t(
                        'Automatically sync model list when upstream changes are detected'
                      )}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      checked={field.value}
                      disabled={
                        props.sensitiveLocked ||
                        !props.upstreamModelUpdateCheckEnabled
                      }
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />
          </div>
          <FormField
            control={props.form.control}
            name='upstream_model_update_ignored_models'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{props.t('Ignored upstream models')}</FormLabel>
                <FormControl>
                  <Input
                    placeholder={props.t(
                      'e.g., gpt-4.1-nano,regex:^claude-.*$,regex:^sora-.*$'
                    )}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {props.t(
                    'Comma-separated exact model names. Prefix with regex: to ignore by regular expression.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
          <div className='text-muted-foreground space-y-2 border-t pt-3 text-xs'>
            <div>
              <span className='text-foreground font-medium'>
                {props.t('Last check time')}:
              </span>{' '}
              {formatUnixTime(props.upstreamUpdateMeta.lastCheckTime)}
            </div>
            <div>
              <span className='text-foreground font-medium'>
                {props.t('Last detected addable models')}:
              </span>{' '}
              {props.upstreamUpdateMeta.detectedModels.length === 0 ? (
                props.t('None')
              ) : (
                <>
                  <span className='break-all'>
                    {props.upstreamDetectedModelsPreview.join(', ')}
                  </span>
                  {props.upstreamDetectedModelsOmittedCount > 0 && (
                    <span className='ml-1'>
                      {props.t('({{total}} total, {{omit}} omitted)', {
                        total: props.upstreamUpdateMeta.detectedModels.length,
                        omit: props.upstreamDetectedModelsOmittedCount,
                      })}
                    </span>
                  )}
                </>
              )}
            </div>
          </div>
        </fieldset>
      </div>
      ) const overrideFields = (
      <div
        role='group'
        aria-label={props.t('Override Rules')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.overrideRules,
          'flex flex-col gap-4'
        )}
      >
        <SubHeading
          title={props.t('Override Rules')}
          status={props.configuration.blocks.overrideRules}
          icon={<Code className='h-3.5 w-3.5' />}
          iconTone='chart-4'
        />

        <FormField
          control={props.form.control}
          name='status_code_mapping'
          render={({ field }) => (
            <FormItem className='space-y-3'>
              <div className='space-y-1'>
                <FormLabel>{props.t('Status Code Mapping')}</FormLabel>
                <FormDescription>
                  {props.t('Map upstream status codes to different codes')}
                </FormDescription>
              </div>
              <FormControl>
                <JsonEditor
                  value={field.value || ''}
                  onChange={field.onChange}
                  disabled={props.isSubmitting}
                  keyPlaceholder='400'
                  valuePlaceholder='500'
                  keyLabel='Original Code'
                  valueLabel='Mapped Code'
                  emptyMessage={props.t('No status code mappings configured.')}
                  template={{ '400': '500', '429': '503' }}
                  valueType='string'
                />
              </FormControl>
              <FormMessage />
            </FormItem>
          )}
        />

        {props.sensitiveLocked && (
          <p className='text-muted-foreground text-xs'>
            {props.t('No permission to perform this action')}
          </p>
        )}
        <fieldset
          disabled={props.sensitiveLocked}
          className='space-y-4 disabled:opacity-60'
        >
          <FormField
            control={props.form.control}
            name='param_override'
            render={({ field }) => (
              <FormItem className='space-y-3 border-t pt-4'>
                <div className='flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between'>
                  <div className='space-y-1'>
                    <FormLabel>{props.t('Parameter Override')}</FormLabel>
                    <FormDescription>
                      {props.t(
                        'Override request parameters. Cannot override stream parameter.'
                      )}
                    </FormDescription>
                  </div>
                  <div className='flex flex-wrap gap-2'>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => props.setParamOverrideEditorOpen(true)}
                    >
                      <Wand2 className='mr-2 h-4 w-4' />
                      {props.t('Visual edit')}
                    </Button>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => {
                        field.onChange(
                          JSON.stringify(
                            {
                              operations: [
                                {
                                  path: 'temperature',
                                  mode: 'set',
                                  value: 0.7,
                                  conditions: [
                                    {
                                      path: 'model',
                                      mode: 'prefix',
                                      value: 'gpt',
                                    },
                                  ],
                                  logic: 'AND',
                                },
                              ],
                            },
                            null,
                            2
                          )
                        )
                      }}
                    >
                      <Code className='mr-2 h-4 w-4' />
                      {props.t('New Format Template')}
                    </Button>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() => field.onChange('')}
                    >
                      {props.t('Clear')}
                    </Button>
                  </div>
                </div>
                <FormControl>
                  <JsonCodeEditor
                    value={field.value || ''}
                    onChange={field.onChange}
                    name={field.name}
                    onBlur={field.onBlur}
                    textareaRef={field.ref}
                    disabled={props.sensitiveLocked || props.isSubmitting}
                    placeholder={props.t(
                      'Override request parameters. Cannot override stream parameter.'
                    )}
                  />
                </FormControl>
                <p className='text-muted-foreground text-sm'>
                  {props.t(
                    'Rules for all channels are set on the Request processing page'
                  )}
                </p>
                <FormMessage />
              </FormItem>
            )}
          />

          {props.canBindTaskPlugin && (
            <FormField
              control={props.form.control}
              name='request_plugins'
              render={({ field }) => (
                <FormItem className='space-y-3 border-t pt-4'>
                  <div className='space-y-1'>
                    <FormLabel>
                      {props.t('Request processing plugins')}
                    </FormLabel>
                    <FormDescription>
                      {props.t(
                        "Instances for all requests or for this channel's groups also apply."
                      )}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <ChannelRequestPluginsField
                      value={field.value ?? []}
                      onChange={field.onChange}
                      disabled={props.sensitiveLocked || props.isSubmitting}
                    />
                  </FormControl>
                  <FormMessage />
                </FormItem>
              )}
            />
          )}

          <FormField
            control={props.form.control}
            name='context_limits'
            render={({ field }) => (
              <FormItem className='space-y-3 border-t pt-4'>
                <div className='space-y-1'>
                  <FormLabel>{props.t('Model Context Limits')}</FormLabel>
                  <FormDescription>
                    {props.t(
                      'Declare per-model context windows in tokens as a JSON array of {"model_pattern", "context_limit"} rules. The first matching rule wins and is advertised to clients through the model list; a stricter declaration here takes precedence over the global model metadata.'
                    )}
                  </FormDescription>
                </div>
                <FormControl>
                  <JsonCodeEditor
                    value={field.value || ''}
                    onChange={field.onChange}
                    name={field.name}
                    onBlur={field.onBlur}
                    textareaRef={field.ref}
                    disabled={props.sensitiveLocked || props.isSubmitting}
                    placeholder='[{"model_pattern":"^kimi-","context_limit":262144}]'
                  />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />

          <FormField
            control={props.form.control}
            name='header_override'
            render={({ field }) => (
              <FormItem className='space-y-3 border-t pt-4'>
                <div className='flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between'>
                  <div className='space-y-1'>
                    <FormLabel>{props.t('Request Header Override')}</FormLabel>
                    <FormDescription>
                      {props.t('Override request headers')}
                    </FormDescription>
                  </div>
                  <div className='flex flex-wrap gap-2'>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() =>
                        field.onChange(
                          JSON.stringify(
                            {
                              '*': true,
                              're:^X-Trace-.*$': true,
                              'X-Foo': '{client_header:X-Foo}',
                              Authorization: 'Bearer {api_key}',
                            },
                            null,
                            2
                          )
                        )
                      }
                    >
                      {props.t('Fill Template')}
                    </Button>
                    <Button
                      type='button'
                      variant='outline'
                      size='sm'
                      onClick={() => {
                        void props
                          .confirmEnablePassthrough('headers')
                          .then((confirmed) => {
                            if (!confirmed) return
                            field.onChange(
                              JSON.stringify({ '*': true }, null, 2)
                            )
                          })
                      }}
                    >
                      {props.t('Passthrough Template')}
                    </Button>
                    <Button
                      type='button'
                      variant='ghost'
                      size='sm'
                      onClick={() => field.onChange('')}
                    >
                      {props.t('Clear')}
                    </Button>
                  </div>
                </div>
                <FormControl>
                  <JsonCodeEditor
                    value={field.value || ''}
                    onChange={field.onChange}
                    name={field.name}
                    onBlur={field.onBlur}
                    textareaRef={field.ref}
                    disabled={props.sensitiveLocked || props.isSubmitting}
                    placeholder={props.t(
                      'Enter JSON to override request headers'
                    )}
                    heightClassName='h-40 min-h-40 max-h-40'
                  />
                </FormControl>
                <FormDescription className='text-xs'>
                  {props.t('Supported variables')}:{' '}
                  <code className='bg-muted rounded px-1 py-0.5'>
                    {'{api_key}'}
                  </code>{' '}
                  — {props.t('Channel key')},{' '}
                  <code className='bg-muted rounded px-1 py-0.5'>
                    {'{client_header:NAME}'}
                  </code>{' '}
                  — {props.t('Client header value')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </fieldset>
      </div>
      ) // A plugin channel without relay routes relays no client fields. const
      fieldPassthroughSupported = FIELD_PASSTHROUGH_TYPES.has(props.currentType)
      && (props.currentType !== CHANNEL_TYPE_TASK_PLUGIN ||
      props.boundTaskPlugin?.provider === true) const fieldPassthroughFields =
      fieldPassthroughSupported && (
      <div
        role='group'
        aria-label={props.t('Field passthrough controls')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.fieldPassthrough,
          'flex flex-col gap-4'
        )}
      >
        <CardHeading
          title={props.t('Field passthrough controls')}
          status={props.configuration.blocks.fieldPassthrough}
          icon={<SlidersHorizontal className='h-4 w-4' />}
          iconTone='chart-4'
        />
        <fieldset
          disabled={props.sensitiveLocked}
          className='disabled:opacity-60'
        >
          <div className='divide-border space-y-0 divide-y border-y'>
            <FormField
              control={props.form.control}
              name='allow_service_tier'
              render={({ field }) => (
                <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                  <div className='space-y-0.5'>
                    <FormLabel className='text-sm'>
                      {props.t('Allow service_tier passthrough')}
                    </FormLabel>
                    <FormDescription>
                      {props.t('Pass through the service_tier field')}
                    </FormDescription>
                  </div>
                  <FormControl>
                    <Switch
                      disabled={props.sensitiveLocked}
                      checked={field.value}
                      onCheckedChange={field.onChange}
                    />
                  </FormControl>
                </FormItem>
              )}
            />

            {OPENAI_FIELD_PASSTHROUGH_TYPES.has(props.currentType) && (
              <>
                <FormField
                  control={props.form.control}
                  name='disable_store'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {props.t('Disable store passthrough')}
                        </FormLabel>
                        <FormDescription>
                          {props.t(
                            'When enabled, the store field will be blocked'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                <FormField
                  control={props.form.control}
                  name='allow_safety_identifier'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {props.t('Allow safety_identifier passthrough')}
                        </FormLabel>
                        <FormDescription>
                          {props.t('Pass through the safety_identifier field')}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                <FormField
                  control={props.form.control}
                  name='allow_include_obfuscation'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {props.t(
                            'Allow include usage obfuscation passthrough'
                          )}
                        </FormLabel>
                        <FormDescription>
                          {props.t(
                            'Pass through the include field for usage obfuscation'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                <FormField
                  control={props.form.control}
                  name='allow_inference_geo'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {props.t('Allow inference geography passthrough')}
                        </FormLabel>
                        <FormDescription>
                          {props.t(
                            'Pass through the inference_geo field for geographic routing'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
              </>
            )}

            {CLAUDE_FIELD_PASSTHROUGH_TYPES.has(props.currentType) && (
              <>
                {props.currentType === 14 && (
                  <FormField
                    control={props.form.control}
                    name='allow_inference_geo'
                    render={({ field }) => (
                      <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                        <div className='space-y-0.5'>
                          <FormLabel className='text-sm'>
                            {props.t('Allow inference_geo passthrough')}
                          </FormLabel>
                          <FormDescription>
                            {props.t(
                              'Pass through the inference_geo field for Claude data residency region control'
                            )}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            disabled={props.sensitiveLocked}
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                )}

                <FormField
                  control={props.form.control}
                  name='allow_speed'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                      <div className='space-y-0.5'>
                        <FormLabel className='text-sm'>
                          {props.t('Allow speed passthrough')}
                        </FormLabel>
                        <FormDescription>
                          {props.t(
                            'Pass through the speed field for Claude inference speed mode control'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value}
                          onCheckedChange={field.onChange}
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />

                {props.currentType === 14 && (
                  <FormField
                    control={props.form.control}
                    name='claude_beta_query'
                    render={({ field }) => (
                      <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                        <div className='space-y-0.5'>
                          <FormLabel className='text-sm'>
                            {props.t('Allow Claude beta query passthrough')}
                          </FormLabel>
                          <FormDescription>
                            {props.t(
                              'Pass through the anthropic-beta header for beta features'
                            )}
                          </FormDescription>
                        </div>
                        <FormControl>
                          <Switch
                            disabled={props.sensitiveLocked}
                            checked={field.value}
                            onCheckedChange={field.onChange}
                          />
                        </FormControl>
                      </FormItem>
                    )}
                  />
                )}
              </>
            )}
          </div>
        </fieldset>
      </div>
    </>
  )
}
