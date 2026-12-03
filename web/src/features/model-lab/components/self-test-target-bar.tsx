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
import { useQuery } from '@tanstack/react-query'
import { useEffect } from 'react'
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
import { getUserGroups, getUserModels } from '@/features/playground/api'

export type SelfTestTargetBarProps = {
  group: string
  onGroupChange: (group: string) => void
  model: string
  onModelChange: (model: string) => void
  reasoningEffort: string
  onReasoningEffortChange: (effort: string) => void
  disabled?: boolean
}

const EFFORT_OPTIONS = ['', 'low', 'medium', 'high', 'xhigh', 'none'] as const
const EMPTY_GROUPS: Awaited<ReturnType<typeof getUserGroups>> = []
const EMPTY_MODELS: Awaited<ReturnType<typeof getUserModels>> = []

export function SelfTestTargetBar(props: SelfTestTargetBarProps) {
  const { t } = useTranslation()
  const { onGroupChange, onModelChange } = props

  const groupsQuery = useQuery({
    queryKey: ['model-lab', 'user-groups'],
    queryFn: getUserGroups,
    staleTime: 60_000,
  })

  const groups = groupsQuery.data ?? EMPTY_GROUPS

  useEffect(() => {
    if (groups.length === 0) return
    if (groups.some((item) => item.value === props.group)) return
    onGroupChange(groups[0].value)
  }, [props.group, groups, onGroupChange])

  const modelsQuery = useQuery({
    queryKey: ['model-lab', 'user-models', props.group],
    queryFn: () => getUserModels(props.group),
    enabled: Boolean(props.group),
    staleTime: 60_000,
  })

  const models = modelsQuery.data ?? EMPTY_MODELS

  useEffect(() => {
    if (models.length === 0) return
    const exists = models.some((item) => item.value === props.model)
    if (!exists) {
      onModelChange(models[0].value)
    }
  }, [props.model, models, onModelChange])

  const selectedGroup = groups.find((item) => item.value === props.group)
  let selectedGroupText = props.group
  if (selectedGroup) {
    selectedGroupText = selectedGroup.desc
      ? `${selectedGroup.label} (${selectedGroup.desc})`
      : selectedGroup.label
  }
  const selectedModel = models.find((item) => item.value === props.model)
  const selectedModelText = selectedModel ? selectedModel.label : props.model

  return (
    <div className='grid gap-4 md:grid-cols-3'>
      <div className='space-y-1.5'>
        <Label htmlFor='model-lab-group-select'>{t('Group')}</Label>
        <Select
          value={props.group}
          onValueChange={(value) => {
            onGroupChange(value ?? '')
            onModelChange('')
          }}
          disabled={
            props.disabled || groupsQuery.isLoading || groupsQuery.isError
          }
        >
          <SelectTrigger id='model-lab-group-select' className='w-full'>
            <SelectValue placeholder={t('Select Group')}>
              {selectedGroupText || undefined}
            </SelectValue>
          </SelectTrigger>
          <SelectContent>
            {groups.map((item) => (
              <SelectItem key={item.value} value={item.value}>
                {item.label}
                {item.desc ? ` (${item.desc})` : ''}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {groupsQuery.isError ? (
          <div
            className='text-destructive flex items-center gap-2 text-xs'
            role='alert'
          >
            <span>{t('Failed to load playground groups')}</span>
            <Button
              type='button'
              variant='link'
              size='sm'
              className='h-auto p-0'
              onClick={() => void groupsQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          </div>
        ) : null}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='model-lab-model-select'>{t('Model')}</Label>
        {modelsQuery.isError ? (
          <div
            className='text-destructive flex items-center gap-2 text-xs'
            role='alert'
          >
            <span>{t('Failed to load models')}</span>
            <Button
              type='button'
              variant='link'
              size='sm'
              className='h-auto p-0'
              onClick={() => void modelsQuery.refetch()}
            >
              {t('Retry')}
            </Button>
          </div>
        ) : null}
        {!modelsQuery.isError && models.length > 0 ? (
          <Select
            value={props.model}
            onValueChange={(value) => onModelChange(value ?? '')}
            disabled={
              props.disabled ||
              groupsQuery.isLoading ||
              groupsQuery.isError ||
              modelsQuery.isLoading
            }
          >
            <SelectTrigger id='model-lab-model-select' className='w-full'>
              <SelectValue placeholder={t('Select Model')}>
                {selectedModelText || undefined}
              </SelectValue>
            </SelectTrigger>
            <SelectContent className='max-h-72'>
              {models.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        ) : null}
        {!modelsQuery.isError && models.length === 0 ? (
          <Input
            id='model-lab-model-select'
            value={props.model}
            onChange={(e) => onModelChange(e.target.value)}
            placeholder={t('Enter model ID')}
            disabled={
              props.disabled ||
              groupsQuery.isLoading ||
              groupsQuery.isError ||
              modelsQuery.isLoading
            }
          />
        ) : null}
      </div>

      <div className='space-y-1.5'>
        <Label htmlFor='model-lab-effort-select'>{t('Reasoning Effort')}</Label>
        <Select
          value={props.reasoningEffort || '__default__'}
          onValueChange={(value) =>
            props.onReasoningEffortChange(
              value === '__default__' || !value ? '' : value
            )
          }
          disabled={props.disabled}
        >
          <SelectTrigger id='model-lab-effort-select' className='w-full'>
            <SelectValue>{props.reasoningEffort || t('Default')}</SelectValue>
          </SelectTrigger>
          <SelectContent>
            {EFFORT_OPTIONS.map((effort) => (
              <SelectItem
                key={effort || '__default__'}
                value={effort || '__default__'}
              >
                {effort === '' ? t('Default') : effort}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
    </div>
  )
}
