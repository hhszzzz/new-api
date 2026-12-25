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
import { Loader2, Pencil, RefreshCw } from 'lucide-react'
import { FormProvider } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { FieldLegend, FieldSet } from '@/components/ui/field'
import { Separator } from '@/components/ui/separator'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'

import { ChannelBatchGeneralFields } from './channel-batch-edit-general-fields'
import { ChannelBatchRequestLimitsFields } from './channel-batch-edit-limits-fields'
import { ChannelBatchPolicyFields } from './channel-batch-edit-policy-fields'
import { ChannelBatchScheduleFields } from './channel-batch-edit-schedule-fields'
import type { ChannelBatchEditDialogProps } from './channel-batch-edit-types'
import { useChannelBatchEditController } from './use-channel-batch-edit-controller'

export function ChannelBatchEditDialog(props: ChannelBatchEditDialogProps) {
  const { t } = useTranslation()
  const controller = useChannelBatchEditController(props)

  return (
    <Dialog
      open={props.open}
      onOpenChange={(open) => !open && controller.handleClose()}
      title={t('Batch Edit Channels')}
      description={t('Only checked fields will be changed.')}
      contentHeight='min(70vh, 720px)'
      contentClassName='sm:max-w-4xl'
      bodyClassName='pr-1'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={controller.handleClose}
            disabled={controller.isSaving}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='channel-batch-edit-form'
            disabled={!controller.canApply}
          >
            {controller.isSaving ? (
              <Loader2
                data-icon='inline-start'
                className='animate-spin'
                aria-hidden='true'
              />
            ) : (
              <Pencil data-icon='inline-start' aria-hidden='true' />
            )}
            {t('Apply Changes')}
          </Button>
        </>
      }
    >
      <FormProvider {...controller.form}>
        <form
          id='channel-batch-edit-form'
          onSubmit={controller.form.handleSubmit(
            controller.handleSubmit,
            controller.handleInvalid
          )}
          className='flex flex-col gap-5'
        >
          <FieldSet>
            <FieldLegend>{t('Apply to')}</FieldLegend>
            <ToggleGroup
              value={[controller.targetMode]}
              onValueChange={controller.handleTargetModeChange}
              variant='outline'
              spacing={2}
              className='grid w-full grid-cols-2'
              aria-label={t('Batch edit target')}
            >
              <ToggleGroupItem
                value='selected'
                className='w-full'
                disabled={props.selectedIds.length === 0}
              >
                {t('Selected ({{count}})', { count: props.selectedIds.length })}
              </ToggleGroupItem>
              <ToggleGroupItem value='filtered' className='w-full'>
                {t('All filtered channels')}
              </ToggleGroupItem>
            </ToggleGroup>

            {controller.targetMode === 'filtered' && (
              <Alert>
                {controller.isPreviewLoading ? (
                  <Loader2 className='animate-spin' aria-hidden='true' />
                ) : (
                  <RefreshCw aria-hidden='true' />
                )}
                <AlertTitle>{t('Filtered target preview')}</AlertTitle>
                <AlertDescription className='flex items-center justify-between gap-3'>
                  <span>
                    {controller.preview
                      ? t('{{count}} channels match the current filters', {
                          count: controller.preview.count,
                        })
                      : t('Preview required')}
                  </span>
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    onClick={() => void controller.loadPreview()}
                    disabled={controller.isPreviewLoading}
                  >
                    <RefreshCw data-icon='inline-start' aria-hidden='true' />
                    {t('Refresh Preview')}
                  </Button>
                </AlertDescription>
              </Alert>
            )}
            {typeof controller.targetCount === 'number' &&
              controller.targetMode === 'selected' && (
                <Badge variant='outline' className='w-fit'>
                  {t('{{count}} target channels', {
                    count: controller.targetCount,
                  })}
                </Badge>
              )}
          </FieldSet>

          <Separator />
          <ChannelBatchGeneralFields open={props.open} />
          <Separator />
          <ChannelBatchRequestLimitsFields />
          <Separator />
          <ChannelBatchPolicyFields />
          <Separator />
          <ChannelBatchScheduleFields />
        </form>
      </FormProvider>
    </Dialog>
  )
}
