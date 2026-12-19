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
import { Plus, Trash2 } from 'lucide-react'
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'

import type { ChannelModelConcurrencyLimit } from '../types'

interface ChannelModelConcurrencyLimitEditorProps {
  value: EditableModelConcurrencyLimit[]
  onChange: (value: ChannelModelConcurrencyLimit[]) => void
  availableModels: string[]
  disabled?: boolean
}

type EditableModelConcurrencyLimit = ChannelModelConcurrencyLimit & {
  rowId?: string
}

export function ChannelModelConcurrencyLimitEditor(
  props: ChannelModelConcurrencyLimitEditorProps
) {
  const { t } = useTranslation()
  const disabled = props.disabled === true
  const rowIdPrefix = useId()
  const [nextRowId, setNextRowId] = useState(0)
  const modelOptions = [
    ...new Set(
      props.availableModels.map((modelName) => modelName.trim()).filter(Boolean)
    ),
  ]
  const selectedModelNames = new Set(
    props.value.map((limit) => limit.model_name).filter(Boolean)
  )
  const selectableModels = modelOptions.filter(
    (modelName) => !selectedModelNames.has(modelName)
  )

  return (
    <div className='space-y-3'>
      <div className='flex flex-wrap items-center justify-between gap-2'>
        <div className='space-y-1'>
          <p className='text-muted-foreground text-xs'>
            {t(
              'Per-model caps use exact model names from API requests and are shared across users. Channel-wide limits still apply.'
            )}
          </p>
          <p className='text-muted-foreground text-xs'>
            {t('Up to 500 model concurrency limits can be configured.')}
          </p>
        </div>
        <Select
          items={selectableModels.map((modelName) => ({
            value: modelName,
            label: modelName,
          }))}
          value={null}
          onValueChange={(modelName) => {
            if (modelName === null || disabled || props.value.length >= 500) {
              return
            }
            const newLimit: EditableModelConcurrencyLimit = {
              model_name: modelName,
              concurrency_limit: 1,
              rowId: `${rowIdPrefix}-${nextRowId}`,
            }
            setNextRowId(nextRowId + 1)
            props.onChange([...props.value, newLimit])
          }}
        >
          <SelectTrigger
            aria-label={t('Add model')}
            className='w-fit'
            disabled={
              disabled ||
              selectableModels.length === 0 ||
              props.value.length >= 500
            }
            size='sm'
          >
            <Plus data-icon='inline-start' className='size-4' />
            <SelectValue placeholder={t('Add model')} />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            {selectableModels.map((modelName) => (
              <SelectItem key={modelName} value={modelName}>
                {modelName}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {props.value.length === 0 ? (
        <p className='text-muted-foreground text-xs'>
          {t('No model-specific concurrency limits.')}
        </p>
      ) : (
        <div className='space-y-2'>
          {props.value.map((limit, index) => {
            const rowId = limit.rowId ?? `${rowIdPrefix}-existing-${index}`

            return (
              <div
                key={rowId}
                className='flex flex-wrap items-end gap-2 rounded-lg border p-3'
              >
                <div className='min-w-40 flex-1 space-y-1'>
                  <p className='text-muted-foreground text-xs font-medium'>
                    {t('Model name')}
                  </p>
                  <div className='border-input bg-muted/30 flex h-8 items-center rounded-lg border px-2.5 text-sm'>
                    {limit.model_name || '—'}
                    {limit.model_name &&
                      !modelOptions.includes(limit.model_name) && (
                        <span className='text-muted-foreground ml-2 text-xs'>
                          {t('Not available')}
                        </span>
                      )}
                  </div>
                </div>
                <div className='w-32'>
                  <Label
                    htmlFor={`${rowId}-concurrency-limit`}
                    className='text-xs'
                  >
                    {t('Concurrent requests')}
                  </Label>
                  <Input
                    id={`${rowId}-concurrency-limit`}
                    type='number'
                    min={1}
                    max={2_147_483_647}
                    step={1}
                    value={limit.concurrency_limit}
                    disabled={disabled}
                    onChange={(event) => {
                      const value =
                        event.target.value === ''
                          ? 1
                          : Number(event.target.value)
                      props.onChange(
                        props.value.map((item, limitIndex) =>
                          limitIndex === index
                            ? { ...item, concurrency_limit: value }
                            : item
                        )
                      )
                    }}
                  />
                </div>
                <Button
                  type='button'
                  variant='ghost'
                  size='icon'
                  disabled={disabled}
                  aria-label={t('Remove model')}
                  onClick={() =>
                    props.onChange(
                      props.value.filter(
                        (_, limitIndex) => limitIndex !== index
                      )
                    )
                  }
                >
                  <Trash2 className='size-4' />
                </Button>
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}
