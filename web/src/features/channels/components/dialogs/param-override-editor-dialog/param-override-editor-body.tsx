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
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'

import {
  ParamOverrideLegacyEditor,
  ParamOverrideJsonPreview,
} from './param-override-json-preview'
import { ParamOverrideRuleEditorPanel } from './param-override-rule-editors'
import { ParamOverrideRuleList } from './param-override-rule-list'
import type { ParamOverrideEditorState } from './param-override-state'
import { ParamOverrideEditorToolbar } from './param-override-toolbar'
import type { ParamOverrideEditorDialogProps } from './param-override-utils'

export function ParamOverrideEditorBody(props: {
  dialog: ParamOverrideEditorDialogProps
  state: ParamOverrideEditorState
}) {
  const { t } = useTranslation()
  const state = props.state
  const { editMode, handleSave, visualMode, visualValidationError } = state
  return (
    <Dialog
      open={props.dialog.open}
      onOpenChange={props.dialog.onOpenChange}
      title={t('Parameter Override')}
      description={t(
        'Create request parameter override rules with a visual editor or raw JSON.'
      )}
      contentClassName='flex max-h-[min(90dvh,var(--dialog-available-height))] flex-col gap-0 p-0 sm:max-w-5xl'
      headerClassName='border-b px-6 py-4'
      footerClassName='border-t px-6 py-4'
      contentHeight='min(72vh, 720px)'
      bodyClassName='space-y-4'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.dialog.onOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button type='button' onClick={handleSave}>
            {t('Save')}
          </Button>
        </>
      }
    >
      <ParamOverrideEditorToolbar state={state} />
      <div className='min-h-0 flex-1 overflow-hidden'>
        {editMode === 'visual' && visualMode === 'legacy' && (
          <ParamOverrideLegacyEditor state={state} />
        )}
        {editMode === 'visual' && visualMode !== 'legacy' && (
          <div className='flex h-full'>
            <ParamOverrideRuleList state={state} />
            <div className='flex min-w-0 flex-1 flex-col overflow-y-auto'>
              <ParamOverrideRuleEditorPanel state={state} />
              {visualValidationError && (
                <div className='border-t px-4 py-2'>
                  <p className='text-destructive text-xs'>
                    {visualValidationError}
                  </p>
                </div>
              )}
            </div>
          </div>
        )}
        {editMode !== 'visual' && <ParamOverrideJsonPreview state={state} />}
      </div>
    </Dialog>
  )
}
