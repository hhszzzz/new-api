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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Checkbox } from '@/components/ui/checkbox'
import {
  Field,
  FieldContent,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import type {
  ChannelBatchListMode,
  ChannelBatchRateLimitMode,
} from '../../types'

export type BatchFieldProps = {
  id: string
  label: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
  children: ReactNode
}

export function BatchField(props: BatchFieldProps) {
  return (
    <Field orientation='horizontal' className='items-start py-3'>
      <Checkbox
        id={props.id}
        checked={props.checked}
        onCheckedChange={props.onCheckedChange}
        className='mt-0.5'
      />
      <FieldContent className='min-w-0 gap-2'>
        <FieldLabel htmlFor={props.id}>{props.label}</FieldLabel>
        {props.checked && props.children}
      </FieldContent>
    </Field>
  )
}

export function ListModeControl(props: {
  value: ChannelBatchListMode
  onChange: (value: ChannelBatchListMode) => void
}) {
  const { t } = useTranslation()
  const options: Array<{ value: ChannelBatchListMode; label: string }> = [
    { value: 'replace', label: t('Replace') },
    { value: 'add', label: t('Add') },
    { value: 'remove', label: t('Remove') },
  ]

  return (
    <ToggleGroup
      value={[props.value]}
      onValueChange={(values) => {
        const next = values.find((value) => value !== props.value)
        if (next === 'replace' || next === 'add' || next === 'remove') {
          props.onChange(next)
        }
      }}
      variant='outline'
      size='sm'
      spacing={1}
      aria-label={t('List update mode')}
    >
      {options.map((option) => (
        <ToggleGroupItem key={option.value} value={option.value}>
          {option.label}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )
}

export function BatchRateLimitField(props: {
  id: string
  label: string
  mode: ChannelBatchRateLimitMode
  value: string
  onModeChange: (mode: ChannelBatchRateLimitMode) => void
  onValueChange: (value: string) => void
}) {
  const { t } = useTranslation()

  return (
    <Field className='py-3'>
      <FieldLabel htmlFor={`${props.id}-mode`}>{props.label}</FieldLabel>
      <div className='grid gap-2 sm:grid-cols-2'>
        <Select
          value={props.mode}
          onValueChange={(value) =>
            props.onModeChange(value as ChannelBatchRateLimitMode)
          }
        >
          <SelectTrigger id={`${props.id}-mode`} className='w-full'>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value='keep'>{t('Keep unchanged')}</SelectItem>
            <SelectItem value='clear'>{t('Clear limit')}</SelectItem>
            <SelectItem value='custom'>{t('Custom limit')}</SelectItem>
          </SelectContent>
        </Select>
        {props.mode === 'custom' && (
          <Input
            id={`${props.id}-value`}
            type='number'
            min={1}
            max={2_147_483_647}
            step={1}
            value={props.value}
            onChange={(event) => props.onValueChange(event.target.value)}
            placeholder={t('Limit value')}
            aria-label={`${props.label} ${t('Limit value')}`}
          />
        )}
      </div>
    </Field>
  )
}
