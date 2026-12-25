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

import {
  FieldDescription,
  FieldGroup,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field'
import { Separator } from '@/components/ui/separator'

import type { ChannelBatchEditValues } from '../../lib'
import { BatchRateLimitField } from './channel-batch-edit-field-controls'

export function ChannelBatchRequestLimitsFields() {
  const { t } = useTranslation()
  const form = useFormContext<ChannelBatchEditValues>()
  const rpmLimitMode = useWatch({ control: form.control, name: 'rpmLimitMode' })
  const rpmLimitValue = useWatch({
    control: form.control,
    name: 'rpmLimitValue',
  })
  const concurrencyLimitMode = useWatch({
    control: form.control,
    name: 'concurrencyLimitMode',
  })
  const concurrencyLimitValue = useWatch({
    control: form.control,
    name: 'concurrencyLimitValue',
  })
  return (
    <FieldSet>
      <FieldLegend>{t('Request Limits')}</FieldLegend>
      <FieldDescription>
        {t(
          'Channel limits are shared by all users, tokens, keys, and application nodes using the channel. Capacity-full channels are skipped automatically.'
        )}
      </FieldDescription>
      <FieldGroup className='gap-0'>
        <BatchRateLimitField
          id='batch-channel-rpm-limit'
          label={t('Requests per minute')}
          mode={rpmLimitMode}
          value={rpmLimitValue}
          onModeChange={(mode) =>
            form.setValue('rpmLimitMode', mode, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }
          onValueChange={(value) =>
            form.setValue('rpmLimitValue', value, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }
        />
        <Separator />
        <BatchRateLimitField
          id='batch-channel-concurrency-limit'
          label={t('Concurrent requests')}
          mode={concurrencyLimitMode}
          value={concurrencyLimitValue}
          onModeChange={(mode) =>
            form.setValue('concurrencyLimitMode', mode, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }
          onValueChange={(value) =>
            form.setValue('concurrencyLimitValue', value, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }
        />
      </FieldGroup>
    </FieldSet>
  )
}
