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
import { Play } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { modelLabRunStatusLabel } from '@/features/model-lab/lib/display'

import type { ModelLabSettingsEditor } from './use-model-lab-settings'

export function ModelLabInspectionRunner(props: {
  editor: Pick<ModelLabSettingsEditor, 'inspectMutation' | 'activeTask'>
}) {
  const { t } = useTranslation()
  return (
    <Card>
      <CardHeader className='pb-3'>
        <div className='flex items-center justify-between gap-2'>
          <CardTitle className='text-sm'>
            {t('Site Inspection Runner')}
          </CardTitle>
          {props.editor.activeTask ? (
            <Badge variant='secondary'>
              {modelLabRunStatusLabel(props.editor.activeTask.status, t)} (
              {props.editor.activeTask.processed}/
              {props.editor.activeTask.total})
            </Badge>
          ) : null}
        </div>
        <CardDescription>
          {t(
            'Trigger an immediate background inspection task for configured targets.'
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className='flex flex-wrap gap-2'>
        <Button
          size='sm'
          disabled={props.editor.inspectMutation.isPending}
          onClick={() => props.editor.inspectMutation.mutate('all')}
        >
          <Play className='mr-1.5 size-3.5' />
          {t('Inspect All')}
        </Button>
        <Button
          size='sm'
          variant='outline'
          disabled={props.editor.inspectMutation.isPending}
          onClick={() => props.editor.inspectMutation.mutate('degradation')}
        >
          {t('Inspect Degradation')}
        </Button>
        <Button
          size='sm'
          variant='outline'
          disabled={props.editor.inspectMutation.isPending}
          onClick={() => props.editor.inspectMutation.mutate('fingerprint')}
        >
          {t('Inspect Fingerprint')}
        </Button>
      </CardContent>
    </Card>
  )
}
