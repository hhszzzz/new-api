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

import { promptAuditScoreLabel, promptAuditScoreRows } from '../lib'

export function PromptAuditScorePanel({
  scores,
}: {
  scores?: Record<string, number>
}) {
  const { t } = useTranslation()
  const rows = promptAuditScoreRows(scores)
  if (rows.length === 0) return null

  return (
    <div className='border-border/60 border-t pt-3'>
      <p className='text-muted-foreground text-xs font-medium'>
        {t('Audit model scores')}
      </p>
      <div className='mt-1 flex flex-col gap-1'>
        {rows.map(([scoreKey, score]) => (
          <div
            key={scoreKey}
            className='flex items-center justify-between gap-3 text-xs'
          >
            <span className='truncate'>
              {t(promptAuditScoreLabel(scoreKey))}
            </span>
            <span className='font-mono tabular-nums'>{score.toFixed(2)}</span>
          </div>
        ))}
      </div>
    </div>
  )
}
