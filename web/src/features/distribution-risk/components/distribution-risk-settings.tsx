/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { ChevronDown } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import {
  Field,
  FieldError,
  FieldGroup,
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

import type {
  DistributionRiskConfig,
  DistributionRiskConfigUpdate,
  DistributionRiskMode,
  DistributionRiskPreset,
} from '../types'

type NumericKey = Exclude<
  keyof DistributionRiskConfig,
  'enabled' | 'mode' | 'preset' | 'cascade_user_tokens'
>
type NumericSetting = {
  key: NumericKey
  label: string
  min: number
  max: number
}

const groups: { title: string; fields: NumericSetting[] }[] = [
  {
    title: 'Short-window detection thresholds',
    fields: [
      {
        key: 'short_window_minutes',
        label: 'Short window (minutes)',
        min: 1,
        max: 60,
      },
      {
        key: 'ip_prefix_threshold',
        label: 'Distinct IP prefixes',
        min: 2,
        max: 1000,
      },
      {
        key: 'concurrent_ip_prefix_threshold',
        label: 'Concurrent IP prefixes',
        min: 2,
        max: 1000,
      },
      {
        key: 'client_family_threshold',
        label: 'Client families',
        min: 2,
        max: 100,
      },
      {
        key: 'model_diversity_threshold',
        label: 'Model diversity',
        min: 2,
        max: 100,
      },
      {
        key: 'rpm_threshold',
        label: 'Requests per minute',
        min: 10,
        max: 100000,
      },
      {
        key: 'concurrency_threshold',
        label: 'Concurrency',
        min: 2,
        max: 10000,
      },
      { key: 'active_hours_threshold', label: 'Active hours', min: 8, max: 24 },
    ],
  },
  {
    title: 'Behavior profile and baseline',
    fields: [
      {
        key: 'baseline_min_days',
        label: 'Minimum baseline days',
        min: 1,
        max: 30,
      },
      {
        key: 'baseline_min_requests',
        label: 'Minimum baseline requests',
        min: 20,
        max: 1000000,
      },
      {
        key: 'baseline_multiplier',
        label: 'Baseline multiplier',
        min: 2,
        max: 20,
      },
    ],
  },
  {
    title: 'Escalation and soft rate limit',
    fields: [
      { key: 'alert_score', label: 'Alert score', min: 1, max: 98 },
      {
        key: 'rate_limit_score',
        label: 'Soft rate-limit score',
        min: 2,
        max: 99,
      },
      { key: 'hold_score', label: 'Hold score', min: 3, max: 100 },
      {
        key: 'rate_limit_rpm',
        label: 'Soft rate-limit RPM',
        min: 1,
        max: 1000,
      },
      {
        key: 'rate_limit_concurrency',
        label: 'Soft rate-limit concurrency',
        min: 1,
        max: 100,
      },
      {
        key: 'rate_limit_ttl_minutes',
        label: 'Soft rate-limit duration (minutes)',
        min: 1,
        max: 1440,
      },
    ],
  },
]

const presets: Record<
  Exclude<DistributionRiskPreset, 'custom'>,
  Partial<DistributionRiskConfig>
> = {
  relaxed: {
    short_window_minutes: 5,
    ip_prefix_threshold: 8,
    concurrent_ip_prefix_threshold: 5,
    client_family_threshold: 5,
    model_diversity_threshold: 6,
    rpm_threshold: 120,
    concurrency_threshold: 30,
    active_hours_threshold: 22,
    baseline_min_days: 3,
    baseline_min_requests: 100,
    baseline_multiplier: 4,
    alert_score: 60,
    rate_limit_score: 75,
    hold_score: 90,
    rate_limit_rpm: 10,
    rate_limit_concurrency: 2,
    rate_limit_ttl_minutes: 15,
  },
  standard: {
    short_window_minutes: 5,
    ip_prefix_threshold: 4,
    concurrent_ip_prefix_threshold: 3,
    client_family_threshold: 3,
    model_diversity_threshold: 4,
    rpm_threshold: 60,
    concurrency_threshold: 15,
    active_hours_threshold: 20,
    baseline_min_days: 3,
    baseline_min_requests: 100,
    baseline_multiplier: 3,
    alert_score: 60,
    rate_limit_score: 75,
    hold_score: 90,
    rate_limit_rpm: 10,
    rate_limit_concurrency: 2,
    rate_limit_ttl_minutes: 15,
  },
  strict: {
    short_window_minutes: 5,
    ip_prefix_threshold: 3,
    concurrent_ip_prefix_threshold: 2,
    client_family_threshold: 2,
    model_diversity_threshold: 3,
    rpm_threshold: 30,
    concurrency_threshold: 8,
    active_hours_threshold: 18,
    baseline_min_days: 3,
    baseline_min_requests: 100,
    baseline_multiplier: 2,
    alert_score: 60,
    rate_limit_score: 75,
    hold_score: 90,
    rate_limit_rpm: 10,
    rate_limit_concurrency: 2,
    rate_limit_ttl_minutes: 15,
  },
}

type Props = {
  config: DistributionRiskConfig
  isSaving: boolean
  onSave: (update: DistributionRiskConfigUpdate) => void
}

export function DistributionRiskSettings(props: Props) {
  const { t } = useTranslation()
  const [draft, setDraft] = useState<DistributionRiskConfig>({
    ...props.config,
  })
  const [advancedOpen, setAdvancedOpen] = useState(false)
  const invalidSetting = groups
    .flatMap((group) => group.fields)
    .find((field) => {
      const value = draft[field.key]
      return !Number.isInteger(value) || value < field.min || value > field.max
    })
  const validScoreOrdering =
    1 <= draft.alert_score &&
    draft.alert_score < draft.rate_limit_score &&
    draft.rate_limit_score < draft.hold_score &&
    draft.hold_score <= 100

  const setMode = (mode: DistributionRiskMode) =>
    setDraft((current) => ({ ...current, mode, enabled: mode !== 'disabled' }))
  const choosePreset = (preset: DistributionRiskPreset) => {
    if (preset === 'custom') {
      setDraft((current) => ({ ...current, preset }))
      return
    }
    setDraft((current) => ({ ...current, ...presets[preset], preset }))
  }

  return (
    <section className='space-y-5 border-b pb-5'>
      <div className='flex flex-wrap items-end justify-between gap-4'>
        <div className='grid min-w-64 flex-1 gap-4 sm:grid-cols-2'>
          <Field className='gap-1.5'>
            <FieldLabel htmlFor='distribution-risk-mode'>
              {t('Running mode')}
            </FieldLabel>
            <Select
              value={draft.mode}
              onValueChange={(value) => setMode(value as DistributionRiskMode)}
            >
              <SelectTrigger id='distribution-risk-mode'>
                <SelectValue>{t(modeLabel(draft.mode))}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='disabled'>{t('Disabled')}</SelectItem>
                <SelectItem value='shadow'>{t('Shadow monitoring')}</SelectItem>
                <SelectItem value='enforce'>{t('Enforce')}</SelectItem>
              </SelectContent>
            </Select>
          </Field>
          <Field className='gap-1.5'>
            <FieldLabel htmlFor='distribution-risk-preset'>
              {t('Preset')}
            </FieldLabel>
            <Select
              value={draft.preset}
              onValueChange={(value) =>
                choosePreset(value as DistributionRiskPreset)
              }
            >
              <SelectTrigger id='distribution-risk-preset'>
                <SelectValue>{t(presetLabel(draft.preset))}</SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectItem value='relaxed'>{t('Relaxed')}</SelectItem>
                <SelectItem value='standard'>{t('Standard')}</SelectItem>
                <SelectItem value='strict'>{t('Strict')}</SelectItem>
                <SelectItem value='custom'>{t('Custom')}</SelectItem>
              </SelectContent>
            </Select>
          </Field>
        </div>
        <Button
          type='button'
          disabled={
            props.isSaving ||
            invalidSetting !== undefined ||
            !validScoreOrdering
          }
          onClick={() => props.onSave(draft)}
          size='sm'
        >
          {props.isSaving ? t('Saving...') : t('Save settings')}
        </Button>
      </div>

      <Collapsible
        open={advancedOpen}
        onOpenChange={setAdvancedOpen}
        className='rounded-lg border'
      >
        <CollapsibleTrigger
          className='flex w-full items-center justify-between px-4 py-3 text-left text-sm font-medium'
          aria-expanded={advancedOpen}
        >
          {t('Advanced parameters and graduated actions')}
          <ChevronDown
            className='size-4 transition-transform data-[state=open]:rotate-180'
            aria-hidden='true'
          />
        </CollapsibleTrigger>
        <CollapsibleContent className='space-y-5 border-t p-4'>
          {groups.map((group) => (
            <section key={group.title} className='space-y-3'>
              <h3 className='text-sm font-semibold'>{t(group.title)}</h3>
              <FieldGroup className='grid grid-cols-1 gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3'>
                {group.fields.map((field) => (
                  <Field
                    key={field.key}
                    data-invalid={invalidSetting?.key === field.key}
                    className='gap-1.5'
                  >
                    <FieldLabel
                      htmlFor={`distribution-risk-${field.key}`}
                      className='text-xs'
                    >
                      {t(field.label)}
                    </FieldLabel>
                    <Input
                      id={`distribution-risk-${field.key}`}
                      type='number'
                      min={field.min}
                      max={field.max}
                      step={1}
                      value={draft[field.key]}
                      aria-invalid={
                        invalidSetting?.key === field.key ||
                        (field.key === 'hold_score' && !validScoreOrdering)
                      }
                      onChange={(event) =>
                        setDraft((current) => ({
                          ...current,
                          [field.key]: Number(event.target.value),
                          preset: 'custom',
                        }))
                      }
                    />
                    {invalidSetting?.key === field.key && (
                      <FieldError className='text-xs'>
                        {t('Enter a value between {{min}} and {{max}}.', {
                          min: field.min,
                          max: field.max,
                        })}
                      </FieldError>
                    )}
                    {field.key === 'hold_score' && !validScoreOrdering && (
                      <FieldError className='text-xs'>
                        {t(
                          'Score thresholds must satisfy alert < rate limit < hold, with values from 1 to 100.'
                        )}
                      </FieldError>
                    )}
                  </Field>
                ))}
              </FieldGroup>
            </section>
          ))}
          <div className='flex items-start gap-2 text-sm'>
            <Checkbox
              id='distribution-risk-cascade-tokens'
              checked={draft.cascade_user_tokens}
              onCheckedChange={(checked) =>
                setDraft((current) => ({
                  ...current,
                  cascade_user_tokens: checked === true,
                  preset: 'custom',
                }))
              }
            />
            <FieldLabel
              htmlFor='distribution-risk-cascade-tokens'
              className='font-normal'
            >
              {t(
                'Apply enforcement to other tokens belonging to the same user'
              )}
            </FieldLabel>
          </div>
        </CollapsibleContent>
      </Collapsible>
    </section>
  )
}

function modeLabel(mode: DistributionRiskMode) {
  if (mode === 'disabled') return 'Disabled'
  if (mode === 'shadow') return 'Shadow monitoring'
  return 'Enforce'
}

function presetLabel(preset: DistributionRiskPreset) {
  if (preset === 'relaxed') return 'Relaxed'
  if (preset === 'standard') return 'Standard'
  if (preset === 'strict') return 'Strict'
  return 'Custom'
}
