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
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { ClientMultiSelect } from '@/components/client-multi-select'
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { CLIENT_POLICY_MODE_LABEL_KEYS } from '@/lib/client-policy'

import {
  parseChannelBatchClientValues,
  type ChannelBatchEditValues,
} from '../../lib'
import { BatchField } from './channel-batch-edit-field-controls'

export function ChannelBatchPolicyFields() {
  const { t } = useTranslation()
  const form = useFormContext<ChannelBatchEditValues>()
  const applyClientPolicy = useWatch({
    control: form.control,
    name: 'applyClientPolicy',
  })
  const clientPolicyMode = useWatch({
    control: form.control,
    name: 'clientPolicyMode',
  })
  const clientPolicyClients = useWatch({
    control: form.control,
    name: 'clientPolicyClients',
  })
  const applyInheritAggregateBaseUrl = useWatch({
    control: form.control,
    name: 'applyInheritAggregateBaseUrl',
  })
  const inheritAggregateBaseUrl = useWatch({
    control: form.control,
    name: 'inheritAggregateBaseUrl',
  })
  const applyInheritAggregateProxy = useWatch({
    control: form.control,
    name: 'applyInheritAggregateProxy',
  })
  const inheritAggregateProxy = useWatch({
    control: form.control,
    name: 'inheritAggregateProxy',
  })
  const applyInheritAggregateClientPolicy = useWatch({
    control: form.control,
    name: 'applyInheritAggregateClientPolicy',
  })
  const inheritAggregateClientPolicy = useWatch({
    control: form.control,
    name: 'inheritAggregateClientPolicy',
  })
  const applyInheritAggregateHeaderOverride = useWatch({
    control: form.control,
    name: 'applyInheritAggregateHeaderOverride',
  })
  const inheritAggregateHeaderOverride = useWatch({
    control: form.control,
    name: 'inheritAggregateHeaderOverride',
  })
  const applyUpstreamModelUpdateCheckEnabled = useWatch({
    control: form.control,
    name: 'applyUpstreamModelUpdateCheckEnabled',
  })
  const upstreamModelUpdateCheckEnabled = useWatch({
    control: form.control,
    name: 'upstreamModelUpdateCheckEnabled',
  })
  const applyUpstreamModelUpdateAutoSyncEnabled = useWatch({
    control: form.control,
    name: 'applyUpstreamModelUpdateAutoSyncEnabled',
  })
  const upstreamModelUpdateAutoSyncEnabled = useWatch({
    control: form.control,
    name: 'upstreamModelUpdateAutoSyncEnabled',
  })
  const applyUpstreamModelUpdateIgnoredModels = useWatch({
    control: form.control,
    name: 'applyUpstreamModelUpdateIgnoredModels',
  })

  return (
    <>
      <FieldSet>
        <FieldLegend>{t('Client access policy')}</FieldLegend>
        <FieldDescription>
          {t(
            'Filter this channel by detected client. Unknown clients are rejected by allow lists and accepted by deny lists.'
          )}
        </FieldDescription>
        <FieldGroup className='gap-0'>
          <BatchField
            id='batch-apply-client-policy'
            label={t('Client access policy')}
            checked={applyClientPolicy}
            onCheckedChange={(checked) =>
              form.setValue('applyClientPolicy', checked, {
                shouldValidate: true,
              })
            }
          >
            <div className='grid gap-3 sm:grid-cols-2'>
              <Field>
                <FieldLabel>{t('Policy mode')}</FieldLabel>
                <Select
                  value={clientPolicyMode}
                  onValueChange={(value) => {
                    if (
                      value === 'unrestricted' ||
                      value === 'allow' ||
                      value === 'deny'
                    ) {
                      form.setValue('clientPolicyMode', value, {
                        shouldValidate: true,
                      })
                    }
                  }}
                >
                  <SelectTrigger>
                    <SelectValue>
                      {t(CLIENT_POLICY_MODE_LABEL_KEYS[clientPolicyMode])}
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value='unrestricted'>
                        {t('Unrestricted')}
                      </SelectItem>
                      <SelectItem value='allow'>{t('Allow only')}</SelectItem>
                      <SelectItem value='deny'>{t('Deny')}</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel>{t('Client names')}</FieldLabel>
                <ClientMultiSelect
                  selected={parseChannelBatchClientValues(clientPolicyClients)}
                  onChange={(clients) =>
                    form.setValue('clientPolicyClients', clients.join(', '), {
                      shouldValidate: true,
                    })
                  }
                  disabled={clientPolicyMode === 'unrestricted'}
                />
              </Field>
            </div>
          </BatchField>
        </FieldGroup>
      </FieldSet>

      <Separator />

      <FieldSet>
        <FieldLegend>{t('Aggregate inheritance')}</FieldLegend>
        <FieldDescription>
          {t(
            'Only channels belonging to a parent aggregate are affected when updating inheritance flags.'
          )}
        </FieldDescription>
        <FieldGroup className='gap-0'>
          <BatchField
            id='batch-apply-inherit-base-url'
            label={t('Inherit aggregate base URL')}
            checked={applyInheritAggregateBaseUrl}
            onCheckedChange={(checked) =>
              form.setValue('applyInheritAggregateBaseUrl', checked, {
                shouldValidate: true,
              })
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>{t('Use parent aggregate base URL')}</FieldTitle>
              </FieldContent>
              <Switch
                checked={inheritAggregateBaseUrl}
                onCheckedChange={(checked) =>
                  form.setValue('inheritAggregateBaseUrl', checked)
                }
                aria-label={t('Inherit aggregate base URL')}
              />
            </Field>
          </BatchField>
          <Separator />
          <BatchField
            id='batch-apply-inherit-proxy'
            label={t('Inherit aggregate proxy')}
            checked={applyInheritAggregateProxy}
            onCheckedChange={(checked) =>
              form.setValue('applyInheritAggregateProxy', checked, {
                shouldValidate: true,
              })
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>
                  {t('Use the parent proxy for this child.')}
                </FieldTitle>
              </FieldContent>
              <Switch
                checked={inheritAggregateProxy}
                onCheckedChange={(checked) =>
                  form.setValue('inheritAggregateProxy', checked)
                }
                aria-label={t('Inherit aggregate proxy')}
              />
            </Field>
          </BatchField>
          <Separator />
          <BatchField
            id='batch-apply-inherit-client-policy'
            label={t('Inherit aggregate client policy')}
            checked={applyInheritAggregateClientPolicy}
            onCheckedChange={(checked) =>
              form.setValue('applyInheritAggregateClientPolicy', checked, {
                shouldValidate: true,
              })
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>
                  {t('Use the parent client policy for this child.')}
                </FieldTitle>
              </FieldContent>
              <Switch
                checked={inheritAggregateClientPolicy}
                onCheckedChange={(checked) =>
                  form.setValue('inheritAggregateClientPolicy', checked)
                }
                aria-label={t('Inherit aggregate client policy')}
              />
            </Field>
          </BatchField>
          <Separator />
          <BatchField
            id='batch-apply-inherit-header-override'
            label={t('Inherit aggregate header override')}
            checked={applyInheritAggregateHeaderOverride}
            onCheckedChange={(checked) =>
              form.setValue('applyInheritAggregateHeaderOverride', checked, {
                shouldValidate: true,
              })
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>
                  {t('Merge parent headers as defaults; child keys override.')}
                </FieldTitle>
              </FieldContent>
              <Switch
                checked={inheritAggregateHeaderOverride}
                onCheckedChange={(checked) =>
                  form.setValue('inheritAggregateHeaderOverride', checked)
                }
                aria-label={t('Inherit aggregate header override')}
              />
            </Field>
          </BatchField>
        </FieldGroup>
      </FieldSet>

      <Separator />

      <FieldSet>
        <FieldLegend>{t('Upstream Model Detection Settings')}</FieldLegend>
        <FieldGroup className='gap-0'>
          <BatchField
            id='batch-apply-upstream-check'
            label={t('Upstream Model Update Check')}
            checked={applyUpstreamModelUpdateCheckEnabled}
            onCheckedChange={(checked) =>
              form.setValue('applyUpstreamModelUpdateCheckEnabled', checked, {
                shouldValidate: true,
              })
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>
                  {t('Periodically check for upstream model changes')}
                </FieldTitle>
              </FieldContent>
              <Switch
                checked={upstreamModelUpdateCheckEnabled}
                onCheckedChange={(checked) =>
                  form.setValue('upstreamModelUpdateCheckEnabled', checked)
                }
                aria-label={t('Upstream Model Update Check')}
              />
            </Field>
          </BatchField>
          <Separator />
          <BatchField
            id='batch-apply-upstream-auto-sync'
            label={t('Auto Sync Upstream Models')}
            checked={applyUpstreamModelUpdateAutoSyncEnabled}
            onCheckedChange={(checked) =>
              form.setValue(
                'applyUpstreamModelUpdateAutoSyncEnabled',
                checked,
                { shouldValidate: true }
              )
            }
          >
            <Field orientation='horizontal'>
              <FieldContent>
                <FieldTitle>
                  {t(
                    'Automatically sync model list when upstream changes are detected'
                  )}
                </FieldTitle>
              </FieldContent>
              <Switch
                checked={upstreamModelUpdateAutoSyncEnabled}
                onCheckedChange={(checked) =>
                  form.setValue('upstreamModelUpdateAutoSyncEnabled', checked)
                }
                aria-label={t('Auto Sync Upstream Models')}
              />
            </Field>
          </BatchField>
          <Separator />
          <BatchField
            id='batch-apply-upstream-ignored-models'
            label={t('Ignored upstream models')}
            checked={applyUpstreamModelUpdateIgnoredModels}
            onCheckedChange={(checked) =>
              form.setValue('applyUpstreamModelUpdateIgnoredModels', checked, {
                shouldValidate: true,
              })
            }
          >
            <Input
              {...form.register('upstreamModelUpdateIgnoredModels')}
              placeholder={t(
                'e.g., gpt-4.1-nano,regex:^claude-.*$,regex:^sora-.*$'
              )}
            />
          </BatchField>
        </FieldGroup>
      </FieldSet>
    </>
  )
}
