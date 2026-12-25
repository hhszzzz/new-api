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

import { FieldGroup, FieldLegend, FieldSet } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Separator } from '@/components/ui/separator'

import type { ChannelBatchEditValues } from '../../lib'
import { WeeklyScheduleEditor } from '../channel-schedule-editor'
import { BatchField } from './channel-batch-edit-field-controls'

export function ChannelBatchScheduleFields() {
  const { t } = useTranslation()
  const form = useFormContext<ChannelBatchEditValues>()
  const applyStartsAt = useWatch({
    control: form.control,
    name: 'applyStartsAt',
  })
  const applyExpiresAt = useWatch({
    control: form.control,
    name: 'applyExpiresAt',
  })
  const applyPausedUntil = useWatch({
    control: form.control,
    name: 'applyPausedUntil',
  })
  const applyWeeklySchedule = useWatch({
    control: form.control,
    name: 'applyWeeklySchedule',
  })
  const weeklyEnabled = useWatch({
    control: form.control,
    name: 'weeklyEnabled',
  })
  const weeklyWindows = useWatch({
    control: form.control,
    name: 'weeklyWindows',
  })
  return (
    <FieldSet>
      <FieldLegend>{t('Scheduled access')}</FieldLegend>
      <FieldGroup className='gap-0'>
        <BatchField
          id='batch-apply-starts-at'
          label={t('Enable from')}
          checked={applyStartsAt}
          onCheckedChange={(checked) =>
            form.setValue('applyStartsAt', checked, {
              shouldValidate: true,
            })
          }
        >
          <Input type='datetime-local' {...form.register('startsAt')} />
        </BatchField>
        <Separator />
        <BatchField
          id='batch-apply-expires-at'
          label={t('Disable after')}
          checked={applyExpiresAt}
          onCheckedChange={(checked) =>
            form.setValue('applyExpiresAt', checked, {
              shouldValidate: true,
            })
          }
        >
          <Input type='datetime-local' {...form.register('expiresAt')} />
        </BatchField>
        <Separator />
        <BatchField
          id='batch-apply-paused-until'
          label={t('Pause until')}
          checked={applyPausedUntil}
          onCheckedChange={(checked) =>
            form.setValue('applyPausedUntil', checked, {
              shouldValidate: true,
            })
          }
        >
          <Input type='datetime-local' {...form.register('pausedUntil')} />
        </BatchField>
        <Separator />
        <BatchField
          id='batch-apply-weekly-schedule'
          label={t('Weekly availability')}
          checked={applyWeeklySchedule}
          onCheckedChange={(checked) =>
            form.setValue('applyWeeklySchedule', checked, {
              shouldValidate: true,
            })
          }
        >
          <WeeklyScheduleEditor
            enabled={weeklyEnabled}
            windows={weeklyWindows}
            onChange={(enabled, windows) => {
              form.setValue('weeklyEnabled', enabled, {
                shouldValidate: true,
              })
              form.setValue('weeklyWindows', windows, {
                shouldValidate: true,
              })
            }}
          />
        </BatchField>
      </FieldGroup>
    </FieldSet>
  )
}
