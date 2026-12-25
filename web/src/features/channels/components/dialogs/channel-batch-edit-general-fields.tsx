import { useQuery } from '@tanstack/react-query'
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
import { useMemo } from 'react'
import { useFormContext, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import {
  Field,
  FieldContent,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import { getAllModels, getGroups } from '../../api'
import {
  parseChannelBatchListValues,
  type ChannelBatchEditValues,
} from '../../lib'
import {
  BatchField,
  ListModeControl,
} from './channel-batch-edit-field-controls'

export function ChannelBatchGeneralFields(props: { open: boolean }) {
  const { t } = useTranslation()
  const form = useFormContext<ChannelBatchEditValues>()
  const applyGroup = useWatch({ control: form.control, name: 'applyGroup' })
  const applyPriority = useWatch({
    control: form.control,
    name: 'applyPriority',
  })
  const applyWeight = useWatch({ control: form.control, name: 'applyWeight' })
  const applyModels = useWatch({ control: form.control, name: 'applyModels' })
  const applyTag = useWatch({ control: form.control, name: 'applyTag' })
  const applyModelMapping = useWatch({
    control: form.control,
    name: 'applyModelMapping',
  })
  const applyAutoBan = useWatch({ control: form.control, name: 'applyAutoBan' })
  const applyDisableModelOnError = useWatch({
    control: form.control,
    name: 'applyDisableModelOnError',
  })
  const disableModelOnError = useWatch({
    control: form.control,
    name: 'disableModelOnError',
  })
  const applyTestModel = useWatch({
    control: form.control,
    name: 'applyTestModel',
  })
  const applyRemark = useWatch({ control: form.control, name: 'applyRemark' })
  const autoBan = useWatch({ control: form.control, name: 'autoBan' })
  const groupValues = useWatch({ control: form.control, name: 'groupValues' })
  const modelValues = useWatch({ control: form.control, name: 'modelValues' })
  const groupMode = useWatch({ control: form.control, name: 'groupMode' })
  const modelsMode = useWatch({ control: form.control, name: 'modelsMode' })
  const groupQuery = useQuery({
    queryKey: ['groups'],
    queryFn: getGroups,
    enabled: props.open && applyGroup,
  })
  const modelQuery = useQuery({
    queryKey: ['channel_models'],
    queryFn: getAllModels,
    enabled: props.open && applyModels,
  })
  const groupOptions = useMemo(
    () =>
      (groupQuery.data?.data ?? []).map((group) => ({
        value: group,
        label: group,
      })),
    [groupQuery.data]
  )
  const modelOptions = useMemo(
    () =>
      (modelQuery.data?.data ?? []).map((model) => ({
        value: model.id,
        label: model.id,
      })),
    [modelQuery.data]
  )
  const selectedGroupValues = useMemo(
    () => parseChannelBatchListValues(groupValues),
    [groupValues]
  )
  const selectedModelValues = useMemo(
    () => parseChannelBatchListValues(modelValues),
    [modelValues]
  )

  return (
    <FieldSet>
      <FieldLegend>{t('Fields to update')}</FieldLegend>
      <FieldGroup className='gap-0'>
        <BatchField
          id='batch-apply-group'
          label={t('Group')}
          checked={applyGroup}
          onCheckedChange={(checked) =>
            form.setValue('applyGroup', checked, { shouldValidate: true })
          }
        >
          <div className='grid gap-2 sm:grid-cols-[auto_minmax(0,1fr)]'>
            <ListModeControl
              value={groupMode}
              onChange={(value) => form.setValue('groupMode', value)}
            />
            <div className='min-w-0'>
              <FieldLabel htmlFor='batch-group-values' className='sr-only'>
                {t('Groups')}
              </FieldLabel>
              {groupQuery.isLoading ? (
                <Skeleton className='h-9 w-full' />
              ) : (
                <MultiSelect
                  id='batch-group-values'
                  options={groupOptions}
                  selected={selectedGroupValues}
                  onChange={(values) =>
                    form.setValue('groupValues', values.join(', '), {
                      shouldDirty: true,
                      shouldValidate: true,
                    })
                  }
                  placeholder={t('Select groups')}
                  maxVisibleChips={4}
                />
              )}
            </div>
          </div>
        </BatchField>
        <Separator />

        <div className='grid sm:grid-cols-2 sm:gap-6'>
          <BatchField
            id='batch-apply-priority'
            label={t('Priority')}
            checked={applyPriority}
            onCheckedChange={(checked) =>
              form.setValue('applyPriority', checked, {
                shouldValidate: true,
              })
            }
          >
            <Input
              type='number'
              {...form.register('priority', { valueAsNumber: true })}
            />
          </BatchField>
          <BatchField
            id='batch-apply-weight'
            label={t('Weight')}
            checked={applyWeight}
            onCheckedChange={(checked) =>
              form.setValue('applyWeight', checked, {
                shouldValidate: true,
              })
            }
          >
            <Input
              type='number'
              min={0}
              {...form.register('weight', { valueAsNumber: true })}
            />
          </BatchField>
        </div>
        <Separator />

        <BatchField
          id='batch-apply-models'
          label={t('Models')}
          checked={applyModels}
          onCheckedChange={(checked) =>
            form.setValue('applyModels', checked, { shouldValidate: true })
          }
        >
          <div className='grid gap-2 sm:grid-cols-[auto_minmax(0,1fr)]'>
            <ListModeControl
              value={modelsMode}
              onChange={(value) => form.setValue('modelsMode', value)}
            />
            <div className='min-w-0'>
              <FieldLabel htmlFor='batch-model-values' className='sr-only'>
                {t('Models')}
              </FieldLabel>
              {modelQuery.isLoading ? (
                <Skeleton className='h-9 w-full' />
              ) : (
                <MultiSelect
                  id='batch-model-values'
                  options={modelOptions}
                  selected={selectedModelValues}
                  onChange={(values) =>
                    form.setValue('modelValues', values.join(', '), {
                      shouldDirty: true,
                      shouldValidate: true,
                    })
                  }
                  placeholder={t('Select models or add custom ones')}
                  allowCreate
                  createLabel='Add custom model "{{value}}"'
                  maxVisibleChips={6}
                />
              )}
            </div>
          </div>
        </BatchField>
        <Separator />

        <BatchField
          id='batch-apply-tag'
          label={t('Tag')}
          checked={applyTag}
          onCheckedChange={(checked) =>
            form.setValue('applyTag', checked, { shouldValidate: true })
          }
        >
          <Input
            {...form.register('tag')}
            placeholder={t('Leave empty to clear')}
          />
        </BatchField>
        <Separator />

        <BatchField
          id='batch-apply-model-mapping'
          label={t('Model Mapping')}
          checked={applyModelMapping}
          onCheckedChange={(checked) =>
            form.setValue('applyModelMapping', checked, {
              shouldValidate: true,
            })
          }
        >
          <Textarea
            {...form.register('modelMapping')}
            className='min-h-24 font-mono text-xs'
            placeholder={t('JSON object; leave empty to clear')}
          />
        </BatchField>
        <Separator />

        <BatchField
          id='batch-apply-auto-ban'
          label={t('Auto Disable')}
          checked={applyAutoBan}
          onCheckedChange={(checked) =>
            form.setValue('applyAutoBan', checked, {
              shouldValidate: true,
            })
          }
        >
          <Field orientation='horizontal'>
            <FieldContent>
              <FieldTitle>{t('Enable automatic disabling')}</FieldTitle>
            </FieldContent>
            <Switch
              checked={autoBan === '1'}
              onCheckedChange={(checked) =>
                form.setValue('autoBan', checked ? '1' : '0')
              }
              aria-label={t('Enable automatic disabling')}
            />
          </Field>
        </BatchField>
        <Separator />

        <BatchField
          id='batch-apply-disable-model-on-error'
          label={t('Disable Model On Error')}
          checked={applyDisableModelOnError}
          onCheckedChange={(checked) =>
            form.setValue('applyDisableModelOnError', checked, {
              shouldValidate: true,
            })
          }
        >
          <Field orientation='horizontal'>
            <FieldContent>
              <FieldTitle>
                {t(
                  'Disable only the failing model instead of the whole channel'
                )}
              </FieldTitle>
            </FieldContent>
            <Switch
              checked={disableModelOnError}
              onCheckedChange={(checked) =>
                form.setValue('disableModelOnError', checked)
              }
              aria-label={t('Disable Model On Error')}
            />
          </Field>
        </BatchField>
        <Separator />

        <div className='grid sm:grid-cols-2 sm:gap-6'>
          <BatchField
            id='batch-apply-test-model'
            label={t('Test Model')}
            checked={applyTestModel}
            onCheckedChange={(checked) =>
              form.setValue('applyTestModel', checked, {
                shouldValidate: true,
              })
            }
          >
            <Input
              {...form.register('testModel')}
              placeholder={t('Leave empty to clear')}
            />
          </BatchField>
          <BatchField
            id='batch-apply-remark'
            label={t('Remark')}
            checked={applyRemark}
            onCheckedChange={(checked) =>
              form.setValue('applyRemark', checked, {
                shouldValidate: true,
              })
            }
          >
            <Input
              {...form.register('remark')}
              placeholder={t('Leave empty to clear')}
            />
          </BatchField>
        </div>
      </FieldGroup>
    </FieldSet>
  )
}
