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

import { JsonCodeEditor } from '@/components/json-code-editor'

import type { ParamOverrideEditorState } from './param-override-state'
import { LEGACY_TEMPLATE, OPERATION_TEMPLATE } from './param-override-utils'

export function ParamOverrideLegacyEditor(props: {
  state: ParamOverrideEditorState
}) {
  const { t } = useTranslation()
  const state = props.state
  const { legacyValue, setLegacyValue } = state
  return (
    <div className='p-4'>
      <p className='text-muted-foreground mb-2 text-sm'>
        {t('Legacy Format (JSON Object)')}
      </p>
      <JsonCodeEditor
        value={legacyValue}
        onChange={setLegacyValue}
        placeholder={JSON.stringify(LEGACY_TEMPLATE, null, 2)}
        heightClassName='h-72 min-h-72 max-h-72'
        ariaLabel={t('Legacy Format (JSON Object)')}
      />
      <p className='text-muted-foreground mt-2 text-xs'>
        {t(
          'Edit JSON object directly. Suitable for simple parameter overrides.'
        )}
      </p>
    </div>
  )
}

export function ParamOverrideJsonPreview(props: {
  state: ParamOverrideEditorState
}) {
  const { t } = useTranslation()
  const state = props.state
  const { handleJsonChange, jsonError, jsonText } = state
  return (
    <div className='p-4'>
      <div className='mb-2 flex items-center gap-2'>
        <span className='text-muted-foreground text-xs'>
          {t('Advanced text editing')}
        </span>
      </div>
      <JsonCodeEditor
        value={jsonText}
        onChange={handleJsonChange}
        placeholder={JSON.stringify(OPERATION_TEMPLATE, null, 2)}
        heightClassName='h-[420px] min-h-[420px] max-h-[420px]'
        aria-invalid={Boolean(jsonError)}
        ariaLabel={t('Advanced text editing')}
      />
      <p className='text-muted-foreground mt-2 text-xs'>
        {t('Edit JSON text directly. Format will be validated on save.')}
      </p>
      {jsonError && (
        <p className='text-destructive mt-1 text-xs'>{jsonError}</p>
      )}
    </div>
  )
}
