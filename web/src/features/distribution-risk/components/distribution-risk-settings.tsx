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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import {
  SettingsPageFooterStartPortal,
  SettingsPageFormActions,
} from '@/features/system-settings/components/settings-page-context'
import { cn } from '@/lib/utils'

import type {
  DistributionRiskConfig,
  DistributionRiskConfigUpdate,
} from '../types'

type NumericSetting = {
  key: keyof Pick<
    DistributionRiskConfigUpdate,
    | 'ip_floor'
    | 'user_agent_floor'
    | 'session_floor'
    | 'requests_per_minute_floor'
    | 'concurrency_floor'
    | 'min_requests'
    | 'min_active_days'
  >
  label: string
  min: number
  max: number
}

const numericSettings: NumericSetting[] = [
  { key: 'ip_floor', label: 'IP diversity floor', min: 2, max: 1000 },
  {
    key: 'user_agent_floor',
    label: 'User-agent diversity floor',
    min: 2,
    max: 1000,
  },
  {
    key: 'session_floor',
    label: 'Session diversity floor',
    min: 2,
    max: 10000,
  },
  {
    key: 'requests_per_minute_floor',
    label: 'Requests per minute floor',
    min: 10,
    max: 100000,
  },
  {
    key: 'concurrency_floor',
    label: 'Concurrent requests floor',
    min: 2,
    max: 10000,
  },
  {
    key: 'min_requests',
    label: 'Minimum baseline requests',
    min: 100,
    max: 1000000,
  },
  {
    key: 'min_active_days',
    label: 'Minimum active baseline days',
    min: 3,
    max: 30,
  },
]

type Props = {
  config: DistributionRiskConfig
  isSaving: boolean
  onSave: (update: DistributionRiskConfigUpdate) => void
  layout?: 'page' | 'dialog'
}

export function DistributionRiskSettings(props: Props) {
  const { t } = useTranslation()
  const isDialog = props.layout === 'dialog'
  const [draft, setDraft] = useState<DistributionRiskConfigUpdate>({
    enabled: props.config.enabled,
    ip_floor: props.config.ip_floor,
    user_agent_floor: props.config.user_agent_floor,
    session_floor: props.config.session_floor,
    requests_per_minute_floor: props.config.requests_per_minute_floor,
    concurrency_floor: props.config.concurrency_floor,
    min_requests: props.config.min_requests,
    min_active_days: props.config.min_active_days,
  })
  const invalidSetting = numericSettings.find((field) => {
    const value = draft[field.key]
    return !Number.isInteger(value) || value < field.min || value > field.max
  })
  return (
    <section
      className={cn('space-y-5', !isDialog && 'space-y-4 border-b pb-5')}
    >
      {isDialog ? (
        <>
          <SettingsPageFooterStartPortal>
            <div className='flex items-center gap-3'>
              <label className='flex items-center gap-2.5 text-sm'>
                <Switch
                  id='distribution-risk-enabled'
                  aria-label={t('Enable distribution risk detection')}
                  checked={draft.enabled}
                  disabled={props.isSaving}
                  onCheckedChange={(enabled) =>
                    setDraft((current) => ({ ...current, enabled }))
                  }
                />
                {t('Enabled')}
              </label>
              <Badge variant={props.config.enabled ? 'default' : 'secondary'}>
                {t('Mode')}: {t(modeLabel(props.config.mode))}
              </Badge>
            </div>
          </SettingsPageFooterStartPortal>
          <SettingsPageFormActions
            onSave={() => props.onSave(draft)}
            isSaving={props.isSaving}
            isSaveDisabled={invalidSetting !== undefined}
          />
          <p className='text-muted-foreground text-sm'>
            {t('Enabling starts a seven-day shadow period before enforcement.')}
          </p>
        </>
      ) : (
        <div className='flex flex-wrap items-center justify-between gap-3'>
          <Field
            orientation='horizontal'
            className='w-auto min-w-0 flex-1 items-start gap-3'
          >
            <Switch
              id='distribution-risk-enabled'
              checked={draft.enabled}
              onCheckedChange={(enabled) =>
                setDraft((current) => ({ ...current, enabled }))
              }
            />
            <FieldContent>
              <FieldLabel
                htmlFor='distribution-risk-enabled'
                className='text-sm font-semibold'
              >
                {t('Enable distribution risk detection')}
              </FieldLabel>
              <FieldDescription className='text-xs'>
                {t(
                  'Enabling starts a seven-day shadow period before enforcement.'
                )}
              </FieldDescription>
            </FieldContent>
          </Field>
          <div className='flex items-center gap-2'>
            <span className='text-muted-foreground text-sm'>
              {t('Mode')}: {t(modeLabel(props.config.mode))}
            </span>
            <Button
              disabled={props.isSaving || invalidSetting !== undefined}
              onClick={() => props.onSave(draft)}
              size='sm'
            >
              {props.isSaving ? t('Saving...') : t('Save settings')}
            </Button>
          </div>
        </div>
      )}
      <FieldGroup
        className={cn(
          'grid grid-cols-1 gap-x-5 sm:grid-cols-2',
          isDialog ? 'gap-y-4 lg:grid-cols-3' : 'gap-y-3 lg:grid-cols-4'
        )}
      >
        {numericSettings.map((field) => (
          <Field
            key={field.key}
            data-invalid={invalidSetting?.key === field.key}
            className='gap-1.5'
          >
            <FieldLabel
              htmlFor={`distribution-risk-${field.key}`}
              className='text-xs font-medium'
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
              aria-invalid={invalidSetting?.key === field.key}
              aria-describedby={
                invalidSetting?.key === field.key
                  ? `${field.key}-error`
                  : undefined
              }
              onChange={(event) =>
                setDraft((current) => ({
                  ...current,
                  [field.key]: Number(event.target.value),
                }))
              }
            />
            {invalidSetting?.key === field.key && (
              <FieldError id={`${field.key}-error`} className='text-xs'>
                {t('Enter a whole number between {{min}} and {{max}}.', {
                  min: field.min,
                  max: field.max,
                })}
              </FieldError>
            )}
          </Field>
        ))}
      </FieldGroup>
    </section>
  )
}

function modeLabel(mode: DistributionRiskConfig['mode']) {
  if (mode === 'enforce') return 'Enforcing'
  if (mode === 'shadow') return 'Shadow'
  return 'Disabled'
}
