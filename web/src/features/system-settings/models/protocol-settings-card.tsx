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
import { zodResolver } from '@hookform/resolvers/zod'
import { useEffect, useRef } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Form, FormField, FormItem, FormMessage } from '@/components/ui/form'
import { Switch } from '@/components/ui/switch'
import { parseProtocolPolicy } from '@/features/protocols/policy'
import { ProtocolPolicyEditor } from '@/features/protocols/protocol-policy-editor'

import { SettingsForm } from '../components/settings-form-layout'
import {
  SettingsPageFooterStartPortal,
  SettingsPageFormActions,
  useSettingsPageDialog,
  useSuppressSettingsSectionHeader,
} from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

const schema = z.object({
  policy: z
    .string()
    .refine(
      (value) => parseProtocolPolicy(value) !== null,
      'Invalid protocol policy JSON'
    ),
})

export function ProtocolSettingsCard(props: { value: string }) {
  const { t } = useTranslation()
  const suppressHeader = useSuppressSettingsSectionHeader()
  const { isDialog, onSaveSuccess } = useSettingsPageDialog()
  const updateOption = useUpdateOption()
  const previousConversionRef = useRef<'lossless' | 'safe' | 'lossy'>('safe')
  const form = useForm<z.infer<typeof schema>>({
    resolver: zodResolver(schema),
    defaultValues: { policy: props.value },
  })
  useEffect(() => {
    form.reset({ policy: props.value })
  }, [props.value, form])

  const watchedPolicyValue = useWatch({ control: form.control, name: 'policy' })
  const parsedPolicy = parseProtocolPolicy(watchedPolicyValue ?? props.value)
  const conversionEnabled = Boolean(
    parsedPolicy && parsedPolicy.conversion !== 'native_only'
  )

  function handleToggleConversion(checked: boolean) {
    if (!parsedPolicy) return
    if (
      !checked &&
      (parsedPolicy.conversion === 'lossless' ||
        parsedPolicy.conversion === 'safe' ||
        parsedPolicy.conversion === 'lossy')
    ) {
      previousConversionRef.current = parsedPolicy.conversion
    }
    const nextConversion = checked
      ? previousConversionRef.current
      : 'native_only'
    form.setValue(
      'policy',
      JSON.stringify({ ...parsedPolicy, conversion: nextConversion }, null, 2),
      { shouldDirty: true, shouldValidate: true }
    )
  }

  async function onSubmit(values: z.infer<typeof schema>) {
    const value = JSON.stringify(parseProtocolPolicy(values.policy))
    if (value === JSON.stringify(parseProtocolPolicy(props.value))) {
      if (isDialog) {
        onSaveSuccess?.()
        return
      }
      toast.info(t('No changes to save'))
      return
    }
    await updateOption.mutateAsync({ key: 'global.protocol_policy', value })
    onSaveSuccess?.()
  }

  return (
    <SettingsSection title={t('Protocol settings')}>
      {!suppressHeader && (
        <p className='text-muted-foreground text-sm leading-relaxed'>
          {t(
            'Manage protocol conversion and conversation continuity in one place. Channels can override these settings individually.'
          )}
        </p>
      )}
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          {isDialog && (
            <SettingsPageFooterStartPortal>
              <label className='flex items-center gap-2.5 text-sm'>
                <Switch
                  aria-label={t('Cross-protocol conversion')}
                  checked={conversionEnabled}
                  disabled={updateOption.isPending || !parsedPolicy}
                  onCheckedChange={handleToggleConversion}
                />
                {t('Enabled')}
              </label>
            </SettingsPageFooterStartPortal>
          )}
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />
          <FormField
            control={form.control}
            name='policy'
            render={({ field }) => (
              <FormItem data-settings-form-span='full'>
                <ProtocolPolicyEditor
                  value={field.value}
                  onChange={field.onChange}
                  disabled={updateOption.isPending}
                  hideConversionSwitch={isDialog}
                />
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
