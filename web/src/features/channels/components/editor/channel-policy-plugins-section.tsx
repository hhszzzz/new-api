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
  FileText,
  Code,
  Route,
  Settings,
  SlidersHorizontal,
  Wand2,
  RefreshCw,
} from 'lucide-react'

import { JsonCodeEditor } from '@/components/json-code-editor'
import { JsonEditor } from '@/components/json-editor'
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
import {
  inheritedProtocolPolicy,
  parseProtocolPolicy,
} from '@/features/protocols/policy'
import { ProtocolPolicyEditor } from '@/features/protocols/protocol-policy-editor'

import {
  CLAUDE_FIELD_PASSTHROUGH_TYPES,
  CHANNEL_TYPE_OLLAMA,
  CHANNEL_TYPE_TASK_PLUGIN,
  FIELD_PASSTHROUGH_TYPES,
  FIELD_DESCRIPTIONS,
  FIELD_PLACEHOLDERS,
  OPENAI_FIELD_PASSTHROUGH_TYPES,
} from '../../constants'
import { ChannelRequestPluginsField } from '../drawers/channel-request-plugins-field'
import { ResponsesWebSocketSetting } from '../responses-websocket-setting'
import {
  type ChannelEditorSectionProps,
  channelConfigurationBlockClassName,
  formatUnixTime,
} from './channel-editor-section-context'
import {
  ChannelEditorCardHeading as CardHeading,
  ChannelEditorSubHeading as SubHeading,
} from './channel-editor-section-heading'

export function ChannelPolicyPluginsSection(props: ChannelEditorSectionProps) {
  const proxyFields = (
    <FormField
      control={props.form.control}
      name='proxy'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{props.t('Proxy Address')}</FormLabel>
          <FormControl>
            <Input
              placeholder={props.t('socks5://user:pass@host:port')}
              {...field}
            />
          </FormControl>
          <FormDescription>
            {props.t(
              'Network proxy for this channel (supports HTTP, HTTPS, SOCKS5, and SOCKS5H)'
            )}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )

  const systemPromptFields = (
    <FormField
      control={props.form.control}
      name='system_prompt'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{props.t('System Prompt')}</FormLabel>
          <FormControl>
            <Textarea
              placeholder={props.t(
                'Enter system prompt (user prompt takes priority)'
              )}
              rows={3}
              {...field}
            />
          </FormControl>
          <FormDescription>
            {props.t('Default system prompt for this channel')}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )

  const systemPromptOverrideFields = (
    <FormField
      control={props.form.control}
      name='system_prompt_override'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('System Prompt Concatenation')}</FormLabel>
            <FormDescription>
              {props.t(
                'Concatenate channel system prompt with user&apos;s prompt'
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
  )

  const sensitivePromptReplacementFields = (
    <div
      role='group'
      aria-label={props.t('Sensitive prompt replacements')}
      className='space-y-4 rounded-lg border p-4'
    >
      <CardHeading
        title={props.t('Sensitive prompt replacements')}
        icon={<Code className='size-4' />}
        iconTone='chart-4'
      />
      <p className='text-muted-foreground text-sm'>
        {props.t(
          'These rules change only upstream system and developer prompts. User messages and assistant replies are unchanged.'
        )}
      </p>
      <FormField
        control={props.form.control}
        name='sensitive_words_replace'
        render={({ field }) => (
          <FormItem className='space-y-3'>
            <div className='space-y-1'>
              <FormLabel>{props.t('Literal replacements')}</FormLabel>
              <FormDescription>
                {props.t(
                  'Replace exact text before sending the prompt upstream. Entries run in alphabetical order by source text.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              <JsonEditor
                value={field.value || ''}
                onChange={field.onChange}
                disabled={props.sensitiveLocked || props.isSubmitting}
                keyPlaceholder={props.t('Sensitive word')}
                valuePlaceholder={props.t('Replacement text')}
                keyLabel={props.t('Sensitive word')}
                valueLabel={props.t('Replacement text')}
                emptyMessage={props.t('No literal replacements configured.')}
                template={{ 'Claude Code': 'Claude' }}
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
      <FormField
        control={props.form.control}
        name='sensitive_patterns_replace'
        render={({ field }) => (
          <FormItem className='space-y-3 border-t pt-4'>
            <div className='space-y-1'>
              <FormLabel>{props.t('Regex replacements')}</FormLabel>
              <FormDescription>
                {props.t(
                  'Apply ordered Go RE2 patterns. An empty replacement removes the matched text.'
                )}
              </FormDescription>
            </div>
            <FormControl>
              <JsonCodeEditor
                value={field.value || ''}
                onChange={field.onChange}
                disabled={props.sensitiveLocked || props.isSubmitting}
                ariaLabel={props.t('Regex replacements')}
                placeholder='[{"pattern":"(?i)\\bsecret\\b","replacement":"[redacted]"}]'
                heightClassName='h-36 min-h-36 max-h-36'
              />
            </FormControl>
            <FormMessage />
          </FormItem>
        )}
      />
    </div>
  )

  const passthroughFields = (
    <FormField
      control={props.form.control}
      name='protocol_policy_json'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('Pass Through Body')}</FormLabel>
            <FormDescription>
              {props.t(
                'Preserve upstream-specific fields when API formats match; bypasses model redirect, parameter override and format conversion'
              )}
            </FormDescription>
          </div>
          <FormControl>
            <Switch
              disabled={
                props.sensitiveLocked ||
                parseProtocolPolicy(field.value ?? '') === null
              }
              checked={
                field.value === undefined
                  ? props.formValues.pass_through_body_enabled === true
                  : parseProtocolPolicy(field.value)?.request_mode ===
                    'passthrough'
              }
              onCheckedChange={(value) => {
                const apply = (enabled: boolean) => {
                  if (
                    props.form.getValues('protocol_policy_json') === undefined
                  ) {
                    props.form.setValue('pass_through_body_enabled', enabled, {
                      shouldDirty: true,
                      shouldValidate: true,
                    })
                    return
                  }
                  const policy = parseProtocolPolicy(
                    props.form.getValues('protocol_policy_json') ?? ''
                  )
                  if (policy) {
                    field.onChange(
                      JSON.stringify({
                        ...policy,
                        request_mode: enabled ? 'passthrough' : 'structured',
                      })
                    )
                  }
                }
                if (!value) {
                  apply(false)
                  return
                }
                void props
                  .confirmEnablePassthrough('body')
                  .then((confirmed) => {
                    if (confirmed) apply(true)
                  })
              }}
            />
          </FormControl>
        </FormItem>
      )}
    />
  )

  const thinkingFields = (
    <FormField
      control={props.form.control}
      name='thinking_to_content'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('Thinking to Content')}</FormLabel>
            <FormDescription>
              {props.t('Convert reasoning_content to <think> tag in content')}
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
  )

  const taskPollingFields = (
    <FormField
      control={props.form.control}
      name='disable_task_polling_sleep'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('Skip async task polling delay')}</FormLabel>
            <FormDescription>
              {props.t(
                'Do not wait one second between polling async tasks for this channel'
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
  )

  const formatFields = props.currentType === 1 && (
    <FormField
      control={props.form.control}
      name='force_format'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('Force Format')}</FormLabel>
            <FormDescription>
              {props.t(
                'Force format response to OpenAI standard (OpenAI channel only)'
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
  )

  const ollamaOpenAIChatFields = props.currentType === CHANNEL_TYPE_OLLAMA && (
    <FormField
      control={props.form.control}
      name='ollama_openai_chat'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>
              {props.t('Use OpenAI-compatible Ollama chat API')}
            </FormLabel>
            <FormDescription>
              {props.t(
                'Send chat completions to the OpenAI-compatible /v1/chat/completions instead of the native Ollama /api/chat'
              )}
            </FormDescription>
          </div>
          <FormControl>
            <Switch
              disabled={props.sensitiveLocked}
              checked={field.value === true}
              onCheckedChange={field.onChange}
            />
          </FormControl>
        </FormItem>
      )}
    />
  )

  const notesFields = (
    <div
      role='group'
      aria-label={props.t('Internal Notes')}
      className={channelConfigurationBlockClassName(
        props.configuration.blocks.internalNotes,
        'flex flex-col gap-4'
      )}
    >
      <SubHeading
        title={props.t('Internal Notes')}
        status={props.configuration.blocks.internalNotes}
        icon={<FileText className='h-3.5 w-3.5' />}
        iconTone='chart-3'
      />
      <div className='grid gap-4 sm:grid-cols-2'>
        <FormField
          control={props.form.control}
          name='tag'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Tag')}</FormLabel>
              <FormControl>
                <Input
                  placeholder={props.t(FIELD_PLACEHOLDERS.TAG)}
                  {...field}
                />
              </FormControl>
              <FormDescription>
                {props.t(FIELD_DESCRIPTIONS.TAG)}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />

        <FormField
          control={props.form.control}
          name='remark'
          render={({ field }) => (
            <FormItem>
              <FormLabel>{props.t('Remark')}</FormLabel>
              <FormControl>
                <Textarea
                  placeholder={props.t(FIELD_PLACEHOLDERS.REMARK)}
                  rows={2}
                  {...field}
                />
              </FormControl>
              <FormDescription>
                {props.t(FIELD_DESCRIPTIONS.REMARK)}
              </FormDescription>
              <FormMessage />
            </FormItem>
          )}
        />
      </div>
    </div>
  )

  const httpProtocolFields = (
    <FormField
      control={props.form.control}
      name='http_protocol'
      render={({ field }) => (
        <FormItem>
          <FormLabel>{props.t('HTTP Protocol')}</FormLabel>
          <Select
            disabled={props.sensitiveLocked}
            items={[
              {
                value: 'auto',
                label: props.t('Auto'),
              },
              {
                value: 'http1',
                label: props.t('HTTP/1.1'),
              },
            ]}
            value={field.value || 'auto'}
            onValueChange={(value) => {
              const nextProtocol = value === 'http1' ? 'http1' : 'auto'
              field.onChange(nextProtocol)
              if (nextProtocol === 'http1') {
                props.form.setValue('http2_connection_shards', 1, {
                  shouldDirty: true,
                  shouldValidate: true,
                })
              }
            }}
          >
            <FormControl>
              <SelectTrigger>
                <SelectValue />
              </SelectTrigger>
            </FormControl>
            <SelectContent alignItemWithTrigger={false}>
              <SelectGroup>
                <SelectItem value='auto'>{props.t('Auto')}</SelectItem>
                <SelectItem value='http1'>{props.t('HTTP/1.1')}</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <FormDescription>
            {props.t(
              'Auto negotiates HTTP/2 when available. HTTP/1.1 forces multiple keep-alive connections under concurrency.'
            )}
          </FormDescription>
          <FormMessage />
        </FormItem>
      )}
    />
  )

  const httpShardsFields = (
    <FormField
      control={props.form.control}
      name='http2_connection_shards'
      render={({ field }) => {
        const http1Selected = props.currentHttpProtocol === 'http1'
        const shardItems = Array.from({ length: 8 }, (_, index) => {
          const value = String(index + 1)
          return { value, label: value }
        })
        return (
          <FormItem>
            <FormLabel>{props.t('HTTP/2 Connection Shards')}</FormLabel>
            <Select
              items={shardItems}
              value={String(field.value || 1)}
              disabled={props.sensitiveLocked || http1Selected}
              onValueChange={(value) => {
                field.onChange(Number(value))
              }}
            >
              <FormControl>
                <SelectTrigger
                  disabled={props.sensitiveLocked || http1Selected}
                >
                  <SelectValue />
                </SelectTrigger>
              </FormControl>
              <SelectContent alignItemWithTrigger={false}>
                <SelectGroup>
                  {shardItems.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <FormDescription>
              {http1Selected
                ? props.t(
                    'HTTP/2 connection shards are unavailable when HTTP/1.1 is selected.'
                  )
                : props.t(
                    'Spread HTTP/2 traffic across multiple reusable connections to the same upstream origin (1-8).'
                  )}
            </FormDescription>
            <FormMessage />
          </FormItem>
        )
      }}
    />
  )

  const tlsInsecureSkipVerifyFields = (
    <FormField
      control={props.form.control}
      name='tls_insecure_skip_verify'
      render={({ field }) => (
        <FormItem className='flex items-center justify-between px-4 py-3'>
          <div className='space-y-0.5'>
            <FormLabel>{props.t('Skip Upstream TLS Verification')}</FormLabel>
            <FormDescription>
              {props.t(
                'Accept upstream certificates that fail validation, such as self-signed ones. Only enable for trusted internal upstreams.'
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
  )

  const overrideFields = (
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
                  <FormLabel>{props.t('Request processing plugins')}</FormLabel>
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
                          field.onChange(JSON.stringify({ '*': true }, null, 2))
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
  )

  // A plugin channel without relay routes relays no client fields.
  const fieldPassthroughSupported =
    FIELD_PASSTHROUGH_TYPES.has(props.currentType) &&
    (props.currentType !== CHANNEL_TYPE_TASK_PLUGIN ||
      props.boundTaskPlugin?.provider === true)
  const fieldPassthroughFields = fieldPassthroughSupported && (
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
                        {props.t('Allow include usage obfuscation passthrough')}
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
  )

  const upstreamModelDetectionFields = props.modelFetchable && (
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
                  <FormLabel>{props.t('Auto Sync Upstream Models')}</FormLabel>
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
  )

  const request = (
    <>
      {overrideFields}
      <fieldset
        disabled={props.sensitiveLocked}
        className='space-y-4 rounded-lg border p-4 disabled:opacity-60'
      >
        <CardHeading
          title={props.t('Protocol Capabilities')}
          icon={<Route className='size-4' />}
        />
        <FormField
          control={props.form.control}
          name='protocol_policy_json'
          render={({ field }) => (
            <FormItem>
              <ProtocolPolicyEditor
                inherit
                disabled={props.sensitiveLocked}
                value={field.value ?? inheritedProtocolPolicy}
                onChange={field.onChange}
              />
              <FormMessage />
            </FormItem>
          )}
        />
        {props.currentType === 1 && (
          <FormField
            control={props.form.control}
            name='allow_alpha_search'
            render={({ field }) => (
              <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                <div className='space-y-0.5'>
                  <FormLabel>{props.t('Allow Alpha Search')}</FormLabel>
                  <FormDescription>
                    {props.t(
                      'Forward /v1/alpha/search to this OpenAI-compatible upstream. Enable only when the upstream natively supports it.'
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
        )}
        {props.currentType === 37 && (
          <FormField
            control={props.form.control}
            name='dify_require_successful_workflow'
            render={({ field }) => (
              <FormItem className='flex items-center justify-between gap-3 px-4 py-3'>
                <div className='space-y-0.5'>
                  <FormLabel>
                    {props.t('Require successful Dify workflow')}
                  </FormLabel>
                  <FormDescription>
                    {props.t(
                      'Require a successful Dify workflow status, a non-empty answer, and upstream token usage before billing.'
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
        )}
      </fieldset>
      <div
        role='group'
        aria-label={props.t('Request processing')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.requestProcessing,
          'space-y-4'
        )}
      >
        <CardHeading
          status={props.configuration.blocks.requestProcessing}
          title={props.t('Request processing')}
          icon={<Settings className='size-4' />}
        />
        <fieldset
          disabled={props.sensitiveLocked}
          className='space-y-4 disabled:opacity-60'
        >
          <ResponsesWebSocketSetting
            channelType={props.currentType}
            supported={props.responsesWebsocketSupported}
            disabled={props.sensitiveLocked || props.isSubmitting}
          />
          {formatFields}
          {ollamaOpenAIChatFields}
          {thinkingFields}
          {passthroughFields}
          {systemPromptFields}
          {systemPromptOverrideFields}
          {sensitivePromptReplacementFields}
        </fieldset>
      </div>
      {fieldPassthroughFields}
    </>
  )
  const other = (
    <>
      <div
        role='group'
        aria-label={props.t('Channel Extra Settings')}
        className={channelConfigurationBlockClassName(
          props.configuration.blocks.extraSettings,
          'space-y-4'
        )}
      >
        <CardHeading
          status={props.configuration.blocks.extraSettings}
          title={props.t('Channel Extra Settings')}
          icon={<Settings className='size-4' />}
        />
        <fieldset
          disabled={props.sensitiveLocked}
          className='space-y-4 disabled:opacity-60'
        >
          {taskPollingFields}
          {proxyFields}
          {httpProtocolFields}
          {httpShardsFields}
          {tlsInsecureSkipVerifyFields}
        </fieldset>
      </div>
      {upstreamModelDetectionFields}
      {notesFields}
    </>
  )
  return props.area === 'request' ? request : other
}
