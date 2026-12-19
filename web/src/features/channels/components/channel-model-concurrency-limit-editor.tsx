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

import type { ChannelModelConcurrencyLimit } from '../types'

interface ChannelModelConcurrencyLimitEditorProps {
  value: EditableModelConcurrencyLimit[]
  onChange: (value: ChannelModelConcurrencyLimit[]) => void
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

  const updateLimit = (
    index: number,
    field: keyof ChannelModelConcurrencyLimit,
    value: string
  ) => {
    props.onChange(
      props.value.map((limit, limitIndex) => {
        if (limitIndex !== index) return limit
        return field === 'model_name'
          ? { ...limit, model_name: value }
          : { ...limit, concurrency_limit: value === '' ? 1 : Number(value) }
      })
    )
  }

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
        <Button
          type='button'
          variant='outline'
          size='sm'
          disabled={disabled || props.value.length >= 500}
          onClick={() => {
            const newLimit: EditableModelConcurrencyLimit = {
              model_name: '',
              concurrency_limit: 1,
              rowId: `${rowIdPrefix}-${nextRowId}`,
            }
            setNextRowId(nextRowId + 1)
            props.onChange([...props.value, newLimit])
          }}
        >
          <Plus className='mr-1 size-4' />
          {t('Add model')}
        </Button>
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
                <div className='min-w-40 flex-1'>
                  <Label htmlFor={`${rowId}-model-name`} className='text-xs'>
                    {t('Model name')}
                  </Label>
                  <Input
                    id={`${rowId}-model-name`}
                    value={limit.model_name}
                    disabled={disabled}
                    onChange={(event) =>
                      updateLimit(index, 'model_name', event.target.value)
                    }
                  />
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
                    onChange={(event) =>
                      updateLimit(
                        index,
                        'concurrency_limit',
                        event.target.value
                      )
                    }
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
