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
  AlertCircle,
  Puzzle,
  Loader2,
  Trash2,
  Copy,
  Eye,
  RefreshCw,
  Route,
} from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { ComboboxInput } from '@/components/ui/combobox-input'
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
  CHANNEL_TYPE_TASK_PLUGIN,
  CHANNEL_TYPE_VLLM,
  CHANNEL_TYPE_SGLANG,
  CHANNEL_TYPE_WARNINGS,
  FIELD_DESCRIPTIONS,
} from '../../constants'
import { CHANNEL_TYPE_ADVANCED_CUSTOM, getKeyPromptForType } from '../../lib'
import { ChannelPluginConfigFields } from '../drawers/channel-plugin-config-fields'
import { PluginCredentialPanel } from '../drawers/plugin-credential-panel'
import {
  ChannelApiAccessSection,
  ChannelAuthSection,
} from '../drawers/sections'
import type { ChannelEditorSectionProps } from './channel-editor-section-context'
import { ChannelEditorSubHeading as SubHeading } from './channel-editor-section-heading'

export function ChannelConnectionAuthSection(props: ChannelEditorSectionProps) {
  const t = props.t
  const isAlibabaChannel =
    props.currentType === 17 ||
    (props.currentType === CHANNEL_TYPE_TASK_PLUGIN &&
      props.currentTaskPluginKey === 'alibaba')
  const bailianBaseUrl =
    props.defaultBaseURLs?.[17] || 'https://dashscope.aliyuncs.com'
  const alibabaEndpoints = useMemo(() => {
    const singapore = 'https://ap-southeast-1.maas.qwencloudapi.com'
    return [
      { value: bailianBaseUrl, label: `${t('Ali')} · ${bailianBaseUrl}` },
      {
        value: singapore,
        label: `${t('QwenCloud (Singapore)')} · ${singapore}`,
      },
    ]
  }, [bailianBaseUrl, t])

  return (
    <div className='scroll-mt-4'>
      <ChannelApiAccessSection>
        {CHANNEL_TYPE_WARNINGS[props.currentType] && (
          <Alert>
            <AlertDescription>
              {props.t(CHANNEL_TYPE_WARNINGS[props.currentType])}
            </AlertDescription>
          </Alert>
        )}

        {props.sensitiveLocked && (
          <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
            <AlertDescription>
              {props.t('No permission to perform this action')}
            </AlertDescription>
          </Alert>
        )}

        <div className='border-border/60 bg-muted/10 rounded-lg border p-4'>
          <fieldset
            disabled={props.sensitiveLocked}
            className='space-y-4 disabled:opacity-60'
          >
            {/* Azure (type 3) */}
            {props.currentType === 3 && (
              <>
                <FormField
                  control={props.form.control}
                  name='base_url'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel required>
                        {props.t('AZURE_OPENAI_ENDPOINT')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          placeholder={props.t(
                            'e.g., https://docs-test-001.openai.azure.com'
                          )}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {props.t('Your Azure OpenAI endpoint URL')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={props.form.control}
                  name='other'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel required>
                        {props.t('Default API Version')}
                      </FormLabel>
                      <FormControl>
                        <Input
                          placeholder={props.t('e.g., 2025-04-01-preview')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {props.t('Default API version for this channel')}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={props.form.control}
                  name='azure_responses_version'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{props.t('Responses API Version')}</FormLabel>
                      <FormControl>
                        <Input
                          placeholder={props.t('e.g., preview')}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {props.t(
                          'Default Responses API version, if empty, will use the API version above'
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </>
            )}

            {/* Custom (type 8) */}
            {props.currentType === 8 && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>
                      {props.t('Full Base URL (supports')} {'{'}
                      {props.t('model')}
                      {'}'} {props.t('variable)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.t(
                          'e.g., https://api.openai.com/v1/chat/completions'
                        )}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t('Enter the complete URL, supports')} {'{'}
                      {props.t('model')}
                      {'}'} {props.t('variable')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* Xunfei/Spark (type 18) */}
            {props.currentType === 18 && (
              <FormField
                control={props.form.control}
                name='other'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>{props.t('Model Version')}</FormLabel>
                    <FormControl>
                      <Input placeholder={props.t('e.g., v2.1')} {...field} />
                    </FormControl>
                    <FormDescription>
                      {props.t(
                        'Spark model version, e.g., v2.1 (version number in API URL)'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* OpenRouter (type 20) */}
            {props.currentType === 20 && (
              <FormField
                control={props.form.control}
                name='is_enterprise_account'
                render={({ field }) => (
                  <FormItem className='flex items-center justify-between'>
                    <div className='space-y-0.5'>
                      <FormLabel>{props.t('Enterprise Account')}</FormLabel>
                      <FormDescription>
                        {props.t(
                          'Enable if this is an OpenRouter enterprise account with special response format'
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

            {/* AWS (type 33) */}
            {props.currentType === 33 && (
              <FormField
                control={props.form.control}
                name='aws_api_type'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{props.t('AWS API')}</FormLabel>
                    <Select
                      disabled={props.sensitiveLocked}
                      items={[
                        {
                          value: 'invoke_model',
                          label: props.t('InvokeModel (legacy)'),
                        },
                        {
                          value: 'mantle',
                          label: props.t('Mantle (Messages API)'),
                        },
                      ]}
                      onValueChange={field.onChange}
                      value={field.value ?? 'invoke_model'}
                    >
                      <FormControl>
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectGroup>
                          <SelectItem value='invoke_model'>
                            {props.t('InvokeModel (legacy)')}
                          </SelectItem>
                          <SelectItem value='mantle'>
                            {props.t('Mantle (Messages API)')}
                          </SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <FormDescription>
                      {props.t(
                        'Use Mantle for supported Claude models and automatic prompt caching. Keep InvokeModel for older models and Amazon Nova.'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}
            {props.currentType === 33 && (
              <FormField
                control={props.form.control}
                name='aws_key_type'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{props.t('AWS Key Format')}</FormLabel>
                    <Select
                      disabled={props.sensitiveLocked}
                      items={[
                        {
                          value: 'ak_sk',
                          label: props.t('AccessKey / SecretAccessKey'),
                        },
                        {
                          value: 'api_key',
                          label: props.t('API Key'),
                        },
                      ]}
                      onValueChange={field.onChange}
                      value={field.value}
                    >
                      <FormControl>
                        <SelectTrigger>
                          <SelectValue
                            placeholder={props.t('Select key format')}
                          />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectGroup>
                          <SelectItem value='ak_sk'>
                            {props.t('AccessKey / SecretAccessKey')}
                          </SelectItem>
                          <SelectItem value='api_key'>
                            {props.t('API Key')}
                          </SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <FormDescription>
                      {field.value === 'api_key'
                        ? props.t('API Key mode: use APIKey|Region')
                        : props.t(
                            'AK/SK mode: use AccessKey|SecretAccessKey|Region'
                          )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* AI Proxy Library (type 21) */}
            {props.currentType === 21 && (
              <FormField
                control={props.form.control}
                name='other'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>
                      {props.t('Knowledge Base ID')}
                    </FormLabel>
                    <FormControl>
                      <Input placeholder={props.t('e.g., 123456')} {...field} />
                    </FormControl>
                    <FormDescription>
                      {props.t('Enter the knowledge base ID')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* FastGPT (type 22) */}
            {props.currentType === 22 && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel>{props.t('Private Deployment URL')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.baseUrlPlaceholder}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t(
                        'For private deployments, format: https://fastgpt.run/api/openapi'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* SunoAPI (type 36) */}
            {props.currentType === 36 && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>
                      {props.t('API Base URL (Important: Not Chat API)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.t(
                          'e.g., https://api.example.com (path before /suno)'
                        )}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t(
                        'Enter the path before /suno, usually just the domain'
                      )}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* Cloudflare Workers AI (type 39) */}
            {props.currentType === 39 && (
              <FormField
                control={props.form.control}
                name='other'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>{props.t('Account ID')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.t('e.g., d6b5da8hk1awo8nap34ube6gh')}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t('Your Cloudflare Account ID')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* SiliconFlow (type 40) */}
            {props.currentType === 40 && (
              <Alert>
                <AlertDescription>
                  {props.t('Referral link:')}{' '}
                  <a
                    href='https://cloud.siliconflow.cn/i/hij0YNTZ'
                    target='_blank'
                    rel='noopener noreferrer'
                    className='text-primary underline'
                  >
                    {props.t('https://cloud.siliconflow.cn/i/hij0YNTZ')}
                  </a>
                </AlertDescription>
              </Alert>
            )}

            {/* Vertex AI (type 41) */}
            {props.currentType === 41 && (
              <>
                <FormField
                  control={props.form.control}
                  name='vertex_key_type'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{props.t('Vertex AI Key Format')}</FormLabel>
                      <Select
                        disabled={props.sensitiveLocked}
                        items={[
                          { value: 'json', label: props.t('JSON') },
                          {
                            value: 'api_key',
                            label: props.t('API Key'),
                          },
                        ]}
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            <SelectItem value='json'>
                              {props.t('JSON')}
                            </SelectItem>
                            <SelectItem value='api_key'>
                              {props.t('API Key')}
                            </SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {field.value === 'json'
                          ? props.t(
                              'JSON format supports service account JSON files'
                            )
                          : props.t(
                              'API Key mode (does not support batch creation)'
                            )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
                <FormField
                  control={props.form.control}
                  name='vertex_api_version'
                  render={({ field }) => (
                    <FormItem className='flex items-center justify-between'>
                      <div className='space-y-0.5'>
                        <FormLabel>
                          {props.t('Use Vertex AI v1beta1 endpoint')}
                        </FormLabel>
                        <FormDescription>
                          {props.t(
                            'Switches Gemini and Imagen requests on this Vertex channel from v1 to v1beta1. Some features require v1beta1; check the Vertex AI documentation.'
                          )}
                        </FormDescription>
                      </div>
                      <FormControl>
                        <Switch
                          disabled={props.sensitiveLocked}
                          checked={field.value === 'v1beta1'}
                          onCheckedChange={(checked) =>
                            field.onChange(checked ? 'v1beta1' : 'v1')
                          }
                        />
                      </FormControl>
                    </FormItem>
                  )}
                />
                {props.vertexKeyType === 'api_key' && (
                  <FormField
                    control={props.form.control}
                    name='vertex_project_id'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{props.t('Vertex AI Project ID')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={props.t('e.g., my-project-123')}
                            {...field}
                          />
                        </FormControl>
                        <FormDescription>
                          {props.t(
                            'Optional. Without it, Google picks the region; with it, requests go to the deployment region below.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}
                {props.vertexKeyType === 'json' && (
                  <FormItem>
                    <FormLabel>
                      {props.t('Service account JSON file(s)')}
                    </FormLabel>
                    <FormControl>
                      <Input
                        type='file'
                        accept='.json,application/json'
                        multiple={props.isBatchMode}
                        onChange={async (e) => {
                          const fileList = e.target.files
                          const files = fileList ? [...fileList] : []
                          // allow re-selecting the same file
                          e.target.value = ''

                          if (files.length === 0) {
                            toast.info(props.t('Please upload key file(s)'))
                            return
                          }

                          const keys: unknown[] = []
                          for (const file of files) {
                            try {
                              const txt = await file.text()
                              keys.push(JSON.parse(txt))
                            } catch {
                              toast.error(
                                props.t('Failed to parse JSON file: {{name}}', {
                                  name: file.name,
                                })
                              )
                              return
                            }
                          }

                          if (keys.length === 0) {
                            toast.info(props.t('Please upload key file(s)'))
                            return
                          }

                          const keyValue = props.isBatchMode
                            ? JSON.stringify(keys)
                            : JSON.stringify(keys[0])

                          props.form.setValue('key', keyValue, {
                            shouldDirty: true,
                            shouldValidate: true,
                          })

                          toast.success(
                            props.t(
                              'Parsed {{count}} service account file(s)',
                              {
                                count: keys.length,
                              }
                            )
                          )
                        }}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.isBatchMode
                        ? props.t('Upload multiple JSON files in batch modes')
                        : props.t('Upload a single service account JSON file')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
                <FormField
                  control={props.form.control}
                  name='other'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel required>
                        {props.t('Deployment Region')}
                      </FormLabel>
                      <FormControl>
                        <Textarea
                          placeholder={props.t(
                            'e.g., us-central1 or JSON format for model-specific regions'
                          )}
                          rows={3}
                          {...field}
                        />
                      </FormControl>
                      <FormDescription>
                        {props.t('Enter deployment region or JSON mapping:')}{' '}
                        {'{'}
                        {props.t(
                          '"default": "us-central1", "claude-3-5-sonnet-20240620": "europe-west1"'
                        )}
                        {'}'}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              </>
            )}

            {/* VolcEngine (type 45) */}
            {props.currentType === 45 && !props.doubaoApiEditUnlocked && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel
                      required
                      className='cursor-pointer select-none'
                      onClick={props.handleApiConfigSecretClick}
                    >
                      {props.t('API Base URL')}
                    </FormLabel>
                    <Select
                      disabled={props.sensitiveLocked}
                      items={[
                        {
                          value: 'https://ark.cn-beijing.volces.com',
                          label: props.t('https://ark.cn-beijing.volces.com'),
                        },
                        {
                          value: 'https://ark.ap-southeast.bytepluses.com',
                          label: props.t(
                            'https://ark.ap-southeast.bytepluses.com'
                          ),
                        },
                      ]}
                      onValueChange={field.onChange}
                      value={
                        field.value === 'doubao-coding-plan'
                          ? 'https://ark.cn-beijing.volces.com'
                          : field.value || 'https://ark.cn-beijing.volces.com'
                      }
                    >
                      <FormControl>
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                      </FormControl>
                      <SelectContent alignItemWithTrigger={false}>
                        <SelectGroup>
                          <SelectItem value='https://ark.cn-beijing.volces.com'>
                            {props.t('https://ark.cn-beijing.volces.com')}
                          </SelectItem>
                          <SelectItem value='https://ark.ap-southeast.bytepluses.com'>
                            {props.t('https://ark.ap-southeast.bytepluses.com')}
                          </SelectItem>
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                    <FormDescription>
                      {props.t('Select the API endpoint region')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* VolcEngine (type 45) - Custom API URL (unlocked) */}
            {props.currentType === 45 && props.doubaoApiEditUnlocked && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>{props.t('API Base URL')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.baseUrlPlaceholder}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t('Enter custom API endpoint URL')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* Coze (type 49) */}
            {props.currentType === 49 && (
              <FormField
                control={props.form.control}
                name='other'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel required>{props.t('Agent ID')}</FormLabel>
                    <FormControl>
                      <Input
                        placeholder={props.t('e.g., 7342866812345')}
                        {...field}
                      />
                    </FormControl>
                    <FormDescription>
                      {props.t('Enter the Coze agent ID')}
                    </FormDescription>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            {/* General base_url for other types */}
            {![3, 8, 22, 36, 45].includes(props.currentType) && (
              <FormField
                control={props.form.control}
                name='base_url'
                render={({ field }) => (
                  <FormItem>
                    <FormLabel
                      required={
                        props.currentType === CHANNEL_TYPE_TASK_PLUGIN ||
                        props.currentType === CHANNEL_TYPE_VLLM ||
                        props.currentType === CHANNEL_TYPE_SGLANG
                      }
                    >
                      {props.t('Base URL')}
                    </FormLabel>
                    <FormControl>
                      {isAlibabaChannel ? (
                        <ComboboxInput
                          options={alibabaEndpoints}
                          value={field.value}
                          onValueChange={field.onChange}
                          placeholder={
                            props.currentType === 17
                              ? bailianBaseUrl
                              : props.t('Select or enter a Base URL')
                          }
                          emptyText='No matching items'
                          allowCustomValue
                          disabled={props.sensitiveLocked}
                        />
                      ) : (
                        <Input
                          placeholder={props.baseUrlPlaceholder}
                          {...field}
                        />
                      )}
                    </FormControl>
                    {isAlibabaChannel && (
                      <FormDescription>
                        {props.t(
                          'Select an endpoint or enter a custom Base URL. Use an API key for the selected region.'
                        )}
                      </FormDescription>
                    )}
                    {!isAlibabaChannel &&
                      props.currentType !== CHANNEL_TYPE_TASK_PLUGIN && (
                      <FormDescription>
                        {props.t(
                          'Custom API base URL. For official channels, New API has built-in addresses. Only fill this for third-party proxy sites or special endpoints. Do not add /v1 or trailing slash.'
                        )}
                      </FormDescription>
                    )}
                    {!isAlibabaChannel &&
                      props.currentType === CHANNEL_TYPE_TASK_PLUGIN &&
                      !props.boundTaskPlugin?.baseUrl && (
                        <FormDescription>
                          {props.t(
                            'Required. The upstream address this plugin sends requests to.'
                          )}
                        </FormDescription>
                      )}
                    {props.currentType === CHANNEL_TYPE_TASK_PLUGIN &&
                      props.boundTaskPlugin?.baseUrl && (
                        <FormDescription className='flex flex-wrap items-center gap-x-1'>
                          <span>{props.t('Plugin default')}:</span>
                          <span className='font-mono break-all'>
                            {props.boundTaskPlugin.baseUrl}
                          </span>
                          {(field.value ?? '').trim().replace(/\/+$/, '') !==
                            props.boundTaskPlugin.baseUrl && (
                            <Button
                              type='button'
                              variant='link'
                              size='xs'
                              className='h-auto p-0'
                              onClick={() =>
                                props.form.setValue(
                                  'base_url',
                                  props.boundTaskPlugin?.baseUrl ?? '',
                                  {
                                    shouldDirty: true,
                                    shouldValidate: true,
                                  }
                                )
                              }
                            >
                              {props.t('Use default')}
                            </Button>
                          )}
                        </FormDescription>
                      )}
                    <FormMessage />
                    {(props.taskPluginBaseUrlTrust?.plainHttp ||
                      props.taskPluginBaseUrlTrust?.privateHost) && (
                      <Alert>
                        <AlertCircle />
                        <AlertDescription>
                          {props.taskPluginBaseUrlTrust?.plainHttp &&
                            props.t(
                              'This base URL uses plain HTTP, so the channel key is sent unencrypted.'
                            )}
                          {props.taskPluginBaseUrlTrust?.plainHttp &&
                            props.taskPluginBaseUrlTrust?.privateHost &&
                            ' '}
                          {props.taskPluginBaseUrlTrust?.privateHost &&
                            props.t(
                              'This base URL points at a private or local network host. Make sure it is an upstream you control.'
                            )}
                        </AlertDescription>
                      </Alert>
                    )}
                  </FormItem>
                )}
              />
            )}

            {props.currentType === CHANNEL_TYPE_ADVANCED_CUSTOM && (
              <FormField
                control={props.form.control}
                name='advanced_custom'
                render={({ field }) => (
                  <FormItem className='space-y-3 border-y py-4'>
                    <div className='flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between'>
                      <div className='space-y-2'>
                        <FormLabel>
                          {props.t('Advanced Custom Routes')}
                        </FormLabel>
                        <div className='flex flex-wrap gap-2'>
                          <Badge variant='secondary'>
                            {props.t('Routes')}:{' '}
                            {props.advancedCustomStats.routeCount}
                          </Badge>
                          {props.advancedCustomRouteTypeLabels.map((label) => (
                            <Badge
                              key={label}
                              variant='outline'
                              className='max-w-[12rem]'
                              title={label}
                            >
                              <span className='truncate'>{label}</span>
                            </Badge>
                          ))}
                          {props.hiddenAdvancedCustomRouteTypeCount > 0 && (
                            <Badge
                              variant='outline'
                              title={props.advancedCustomRouteTypeTitle}
                            >
                              +{props.hiddenAdvancedCustomRouteTypeCount}
                            </Badge>
                          )}
                          {!props.advancedCustomStats.valid && (
                            <Badge variant='destructive'>
                              {props.t('Incomplete')}
                            </Badge>
                          )}
                        </div>
                      </div>
                      <Button
                        type='button'
                        variant='outline'
                        size='sm'
                        onClick={() => props.setAdvancedCustomEditorOpen(true)}
                      >
                        <Route className='mr-2 h-4 w-4' />
                        {props.t('Configure routes')}
                      </Button>
                    </div>
                    <FormControl>
                      <input type='hidden' {...field} />
                    </FormControl>
                    <FormMessage />
                  </FormItem>
                )}
              />
            )}

            <ChannelAuthSection>
              {!props.isEditing && (
                <FormField
                  control={props.form.control}
                  name='multi_key_mode'
                  render={({ field }) => (
                    <FormItem className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
                      <FormLabel className='text-muted-foreground text-xs font-medium'>
                        {props.t('Add Mode')}
                      </FormLabel>
                      <Select
                        disabled={props.sensitiveLocked}
                        items={props.keyAddModeOptions.map((option) => ({
                          value: option.value,
                          label: props.t(option.label),
                        }))}
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger size='sm' className='w-full sm:w-56'>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            {props.keyAddModeOptions.map((option) => (
                              <SelectItem
                                key={option.value}
                                value={option.value}
                              >
                                {props.t(option.label)}
                              </SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}

              {props.pluginLogin ? (
                <PluginCredentialPanel
                  channelId={props.loginChannelId}
                  multiKey={props.isMultiKeyChannel}
                  disabled={!props.canEditSensitive}
                  onLogin={(keyIndex, add) => {
                    if (
                      props.loginChannelId === null ||
                      !props.boundTaskPlugin
                    ) {
                      return
                    }
                    props.setLoginRequest({
                      channelId: props.loginChannelId,
                      keyIndex,
                      add,
                      plugin: props.boundTaskPlugin,
                      placement: 'drawer',
                    })
                  }}
                />
              ) : (
                <FormField
                  control={props.form.control}
                  name='key'
                  render={({ field }) => {
                    let keyPlaceholder = props.t(
                      getKeyPromptForType(props.currentType)
                    )
                    if (props.isEditing) {
                      keyPlaceholder = props.t(
                        'Leave empty to keep existing key'
                      )
                    } else if (props.pluginKeyHint && props.isBatchMode) {
                      keyPlaceholder = props.t(
                        'Enter one key per line, format: {{format}}',
                        { format: props.pluginKeyHint }
                      )
                    } else if (props.pluginKeyHint) {
                      keyPlaceholder = props.pluginKeyHint
                    } else if (
                      props.currentType === 33 &&
                      props.awsKeyType === 'api_key' &&
                      props.isBatchMode
                    ) {
                      keyPlaceholder = props.t(
                        'Enter API Key, one per line, format: APIKey|Region'
                      )
                    } else if (
                      props.currentType === 33 &&
                      props.awsKeyType === 'api_key'
                    ) {
                      keyPlaceholder = props.t(
                        'Enter API Key, format: APIKey|Region'
                      )
                    } else if (props.currentType === 33 && props.isBatchMode) {
                      keyPlaceholder = props.t(
                        'Enter key, one per line, format: AccessKey|SecretAccessKey|Region'
                      )
                    } else if (props.currentType === 33) {
                      keyPlaceholder = props.t(
                        'Enter key, format: AccessKey|SecretAccessKey|Region'
                      )
                    } else if (props.isBatchMode) {
                      keyPlaceholder = props.t(
                        'Enter one key per line for batch creation'
                      )
                    }

                    let keyDescription: ReactNode = props.t(
                      FIELD_DESCRIPTIONS.KEY
                    )
                    if (props.isEditing) {
                      let keyModeDescription = props.t(
                        'Append mode: New keys will be added to the end of the existing key list'
                      )
                      if (props.keyMode === 'replace') {
                        keyModeDescription = props.t(
                          'Replace mode: Will completely replace all existing keys'
                        )
                      }
                      keyDescription = (
                        <>
                          {props.t(
                            'Enter new key to update, or leave empty to keep current key'
                          )}
                          {props.isMultiKeyChannel && (
                            <span className='text-warning mt-1 block'>
                              {keyModeDescription}
                            </span>
                          )}
                        </>
                      )
                    } else if (props.isBatchMode) {
                      keyDescription = props.t(
                        'Enter one API key per line for batch creation'
                      )
                    }
                    return (
                      <FormItem>
                        <FormLabel required>{props.t('API Key')}</FormLabel>
                        <FormControl>
                          <Textarea
                            placeholder={keyPlaceholder}
                            rows={props.isBatchMode ? 8 : 4}
                            {...field}
                          />
                        </FormControl>
                        <FormDescription>
                          <span className='flex flex-col gap-2'>
                            <span>{keyDescription}</span>
                            {props.pluginKeyHint && (
                              <span>
                                {props.t('Key format')}:{' '}
                                <span className='font-mono break-all'>
                                  {props.pluginKeyHint}
                                </span>
                              </span>
                            )}
                            {!props.isEditing && props.isBatchMode && (
                              <Button
                                type='button'
                                variant='outline'
                                size='sm'
                                onClick={props.handleDeduplicateKeys}
                                className='w-fit'
                              >
                                <Trash2 className='mr-2 h-4 w-4' />
                                {props.t('Remove Duplicates')}
                              </Button>
                            )}
                          </span>
                        </FormDescription>
                        {props.isEditing && props.canRevealChannelKey && (
                          <div className='border-border/60 mt-4 flex flex-col gap-3 border-y border-dashed py-4'>
                            <div className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
                              <div>
                                <p className='text-sm font-medium'>
                                  {props.t('Current key')}
                                </p>
                                <p className='text-muted-foreground text-xs'>
                                  {props.t(
                                    'Verification required to reveal the saved key.'
                                  )}
                                </p>
                              </div>
                              <div className='flex items-center gap-2'>
                                <Button
                                  type='button'
                                  variant='outline'
                                  size='sm'
                                  onClick={props.handleRevealKey}
                                  disabled={
                                    props.isChannelKeyLoading ||
                                    props.verification.isActive
                                  }
                                >
                                  {props.isChannelKeyLoading ||
                                  props.verification.isActive ? (
                                    <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                                  ) : (
                                    <Eye className='mr-2 h-4 w-4' />
                                  )}
                                  {props.t('Reveal key')}
                                </Button>
                                <Button
                                  type='button'
                                  variant='ghost'
                                  size='sm'
                                  onClick={async () => {
                                    if (props.channelKey) {
                                      await props.copyToClipboard(
                                        props.channelKey
                                      )
                                    }
                                  }}
                                  disabled={!props.channelKey}
                                >
                                  <Copy className='mr-2 h-4 w-4' />
                                  {props.t('Copy')}
                                </Button>
                              </div>
                            </div>
                            <Input
                              readOnly
                              value={props.channelKey ?? ''}
                              placeholder={props.t('Hidden — verify to reveal')}
                              className='font-mono'
                            />
                          </div>
                        )}
                        <FormMessage />
                      </FormItem>
                    )
                  }}
                />
              )}

              {props.currentType === 57 && (
                <div className='border-border/60 flex flex-col gap-3 border-y py-4'>
                  <div className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
                    <div className='text-muted-foreground text-xs'>
                      {props.t(
                        'Codex channels use an OAuth JSON credential as the key.'
                      )}
                    </div>
                    <div className='flex flex-wrap items-center gap-2'>
                      {props.isEditing && props.channelId && (
                        <Button
                          type='button'
                          variant='outline'
                          size='sm'
                          onClick={props.handleRefreshCodexCredential}
                          disabled={
                            props.sensitiveLocked ||
                            props.isCodexCredentialRefreshing
                          }
                        >
                          {props.isCodexCredentialRefreshing ? (
                            <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                          ) : (
                            <RefreshCw className='mr-2 h-4 w-4' />
                          )}
                          {props.isCodexCredentialRefreshing
                            ? props.t('Refreshing...')
                            : props.t('Refresh credential')}
                        </Button>
                      )}
                    </div>
                  </div>
                  <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
                    <AlertDescription>
                      {props.t(
                        "Disclaimer: Personal use only. Do not distribute or share any credentials. This channel has prerequisites and requires prior setup; use it only if you understand the flow and risks, and comply with OpenAI's terms and policies. Credentials and configuration are for Codex CLI integration only, and are not intended for any other client, platform, or channel."
                      )}
                    </AlertDescription>
                  </Alert>
                </div>
              )}

              {props.isEditing &&
                props.isMultiKeyChannel &&
                !props.pluginLogin && (
                  <FormField
                    control={props.form.control}
                    name='key_mode'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{props.t('Key Update Mode')}</FormLabel>
                        <Select
                          disabled={props.sensitiveLocked}
                          items={[
                            {
                              value: 'append',
                              label: props.t('Append to existing keys'),
                            },
                            {
                              value: 'replace',
                              label: props.t('Replace all existing keys'),
                            },
                          ]}
                          onValueChange={field.onChange}
                          value={field.value}
                        >
                          <FormControl>
                            <SelectTrigger>
                              <SelectValue />
                            </SelectTrigger>
                          </FormControl>
                          <SelectContent alignItemWithTrigger={false}>
                            <SelectGroup>
                              <SelectItem value='append'>
                                {props.t('Append to existing keys')}
                              </SelectItem>
                              <SelectItem value='replace'>
                                {props.t('Replace all existing keys')}
                              </SelectItem>
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                        <FormDescription>
                          {field.value === 'replace'
                            ? props.t(
                                'Replace mode: Will completely replace all existing keys'
                              )
                            : props.t(
                                'Append mode: New keys will be added to the end of the existing key list'
                              )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}

              {(props.isMultiKeyChannel ||
                (!props.isEditing &&
                  props.multiKeyMode === 'multi_to_single')) && (
                <FormField
                  control={props.form.control}
                  name='multi_key_type'
                  render={({ field }) => (
                    <FormItem>
                      <FormLabel>{props.t('Multi-Key Strategy')}</FormLabel>
                      <Select
                        disabled={props.sensitiveLocked}
                        items={[
                          {
                            value: 'random',
                            label: props.t('Random'),
                          },
                          {
                            value: 'polling',
                            label: props.t('Polling'),
                          },
                        ]}
                        onValueChange={field.onChange}
                        value={field.value}
                      >
                        <FormControl>
                          <SelectTrigger>
                            <SelectValue />
                          </SelectTrigger>
                        </FormControl>
                        <SelectContent alignItemWithTrigger={false}>
                          <SelectGroup>
                            <SelectItem value='random'>
                              {props.t('Random')}
                            </SelectItem>
                            <SelectItem value='polling'>
                              {props.t('Polling')}
                            </SelectItem>
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      <FormDescription>
                        {props.multiKeyType === 'polling' ? (
                          <span className='text-warning'>
                            {props.t(
                              'Polling mode requires Redis and memory cache, otherwise performance will be significantly degraded'
                            )}
                          </span>
                        ) : (
                          props.t(
                            'Randomly select a key from the pool for each request'
                          )
                        )}
                      </FormDescription>
                      <FormMessage />
                    </FormItem>
                  )}
                />
              )}
            </ChannelAuthSection>
          </fieldset>
        </div>

        {props.pluginConfigSchema && props.currentTaskPluginKey && (
          <div
            role='group'
            aria-label={props.t('Plugin settings')}
            className='space-y-3'
          >
            <SubHeading
              title={props.t('Plugin settings')}
              icon={<Puzzle />}
              iconTone='info'
            />
            <fieldset
              disabled={props.sensitiveLocked}
              className='min-w-0 disabled:opacity-60'
            >
              <ChannelPluginConfigFields
                pluginKey={props.currentTaskPluginKey}
                schema={props.pluginConfigSchema}
                models={props.currentModelsArray}
                disabled={props.sensitiveLocked || props.isSubmitting}
              />
            </fieldset>
          </div>
        )}
      </ChannelApiAccessSection>
    </div>
  )
}
