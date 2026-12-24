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
import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

export function ModelMultiplierControl(props: {
  value: number
  label?: 'Model multiplier' | 'Provider multiplier'
  onApply: (value: number) => void
}) {
  return <ModelMultiplierControlInput key={props.value} {...props} />
}

function ModelMultiplierControlInput(props: {
  value: number
  label?: 'Model multiplier' | 'Provider multiplier'
  onApply: (value: number) => void
}) {
  const { t } = useTranslation()
  const inputId = useId()
  const descriptionId = `${inputId}-description`
  const [draft, setDraft] = useState(String(props.value))
  const multiplier = Number(draft)
  const canApply =
    draft.trim() !== '' &&
    Number.isFinite(multiplier) &&
    multiplier >= 0 &&
    multiplier !== props.value

  return (
    <div className='bg-muted/30 flex flex-wrap items-end gap-3 rounded-lg border p-3'>
      <div className='grid min-w-0 gap-1.5'>
        <Label htmlFor={inputId}>{t(props.label ?? 'Model multiplier')}</Label>
        <div className='flex items-center gap-2'>
          <Input
            id={inputId}
            aria-describedby={descriptionId}
            type='number'
            min='0'
            step='any'
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            className='w-32'
          />
          <span aria-hidden='true' className='text-muted-foreground'>
            ×
          </span>
          <Button
            type='button'
            size='sm'
            disabled={!canApply}
            onClick={() => {
              if (!canApply) return
              props.onApply(multiplier)
              setDraft(String(multiplier))
            }}
          >
            {t('Set multiplier')}
          </Button>
        </div>
        <p
          id={descriptionId}
          className='text-muted-foreground max-w-xl text-xs'
        >
          {t(
            'The multiplier applies to every pricing tier. Set it to 1 to clear the model multiplier.'
          )}
        </p>
      </div>
    </div>
  )
}
