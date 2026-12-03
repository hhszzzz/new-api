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
import { ArrowLeft } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { DistributionRiskSettingsDialogContent } from '@/features/distribution-risk/settings-section'
import { PromptAuditSettingsDialogContent } from '@/features/prompt-audit/settings'
import { PromptWordlistsDialogContent } from '@/features/prompt-audit/wordlists'
import { SettingsPageProvider } from '@/features/system-settings/components/settings-page-context'
import { REQUEST_PLUGIN_STAGE_LABELS } from '@/features/task-plugins/lib/request-plugins'
import { cn } from '@/lib/utils'

import type {
  BuiltinRequestProcessingId,
  BuiltinRequestProcessingItem,
} from './builtin-registry'
import {
  RequestClientPolicyDialogContent,
  RequestProtocolSettingsDialogContent,
} from './policy-pages'

type BuiltinProcessorDialogProps = {
  item: BuiltinRequestProcessingItem | null
  fromPicker: boolean
  onOpenChange: (open: boolean) => void
  onBackToPicker?: () => void
}

function BuiltinProcessorBody(props: { id: BuiltinRequestProcessingId }) {
  switch (props.id) {
    case 'protocols':
      return <RequestProtocolSettingsDialogContent />
    case 'client-policy':
      return <RequestClientPolicyDialogContent />
    case 'prompt-audit':
      return <PromptAuditSettingsDialogContent />
    case 'wordlists':
      return <PromptWordlistsDialogContent />
    case 'risk-detection':
      return <DistributionRiskSettingsDialogContent />
  }
}

export function BuiltinProcessorDialog(props: BuiltinProcessorDialogProps) {
  const { t } = useTranslation()
  const [actionsContainer, setActionsContainer] =
    useState<HTMLDivElement | null>(null)
  const [footerStartContainer, setFooterStartContainer] =
    useState<HTMLDivElement | null>(null)
  const [saving, setSaving] = useState(false)
  const { item } = props

  if (!item) return null

  const Icon = item.icon
  const title = (
    <span className='flex items-center gap-3.5'>
      <span
        aria-hidden='true'
        className='bg-muted/70 ring-foreground/5 grid size-12 shrink-0 place-items-center rounded-xl ring-1'
      >
        <Icon className={cn('size-6', item.iconClassName)} />
      </span>
      <span className='flex min-w-0 flex-1 flex-col gap-1'>
        <span className='flex min-w-0 items-center gap-2'>
          <span className='truncate text-lg font-semibold'>
            {t(item.titleKey)}
          </span>
          <Badge variant='secondary' className='shrink-0'>
            {t('Built-in')}
          </Badge>
        </span>
        <span className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs font-normal'>
          {item.stages.map((stage, index) => (
            <span
              key={stage}
              className={cn(
                index < item.stages.length - 1 &&
                  "after:ml-2 after:content-['·']"
              )}
            >
              {t(REQUEST_PLUGIN_STAGE_LABELS[stage] ?? stage)}
            </span>
          ))}
        </span>
      </span>
    </span>
  )

  return (
    <SettingsPageProvider
      actionsContainer={actionsContainer}
      footerStartContainer={footerStartContainer}
      suppressSectionHeader
      isDialog
      onSaveSuccess={() => props.onOpenChange(false)}
      onSavingChange={setSaving}
    >
      <Dialog
        open
        onOpenChange={(open) => {
          if (!saving) props.onOpenChange(open)
        }}
        scrollResetKey={item.id}
        title={title}
        description={t(item.descriptionKey)}
        contentClassName={item.dialogClassName}
        contentHeight={item.dialogHeight}
        footer={
          <div className='flex w-full flex-wrap items-center justify-between gap-3'>
            <div className='flex flex-wrap items-center gap-3'>
              {props.fromPicker && props.onBackToPicker && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  disabled={saving}
                  onClick={props.onBackToPicker}
                >
                  <ArrowLeft aria-hidden='true' />
                  {t('Other plugins')}
                </Button>
              )}
              <div
                ref={setFooterStartContainer}
                className='flex flex-wrap items-center gap-3'
              />
            </div>
            <div className='flex flex-wrap items-center justify-end gap-2'>
              <Button
                type='button'
                variant='outline'
                disabled={saving}
                onClick={() => props.onOpenChange(false)}
              >
                {item.saveMode === 'immediate' ? t('Close') : t('Cancel')}
              </Button>
              <div
                ref={setActionsContainer}
                className='flex flex-wrap items-center justify-end gap-2'
              />
            </div>
          </div>
        }
      >
        <BuiltinProcessorBody key={item.id} id={item.id} />
      </Dialog>
    </SettingsPageProvider>
  )
}
