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
import { Database, Loader2, RefreshCw } from 'lucide-react'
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
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { ModelLabSettingsEditor } from './use-model-lab-settings'

export function ModelLabReferenceBankStatus(props: {
  editor: Pick<ModelLabSettingsEditor, 'refreshBankMutation' | 'bankStatus'>
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  return (
    <Card>
      <CardHeader className='pb-3'>
        <div className='flex items-center justify-between gap-2'>
          <div className='flex items-center gap-2'>
            <Database className='text-muted-foreground size-4' />
            <CardTitle className='text-sm'>
              {t('LMFP Reference Bank')}
            </CardTitle>
          </div>
          <Button
            size='sm'
            variant='outline'
            disabled={props.editor.refreshBankMutation.isPending}
            onClick={() => props.editor.refreshBankMutation.mutate()}
          >
            {props.editor.refreshBankMutation.isPending ? (
              <Loader2 className='mr-1.5 size-3.5 animate-spin' />
            ) : (
              <RefreshCw className='mr-1.5 size-3.5' />
            )}
            {t('Refresh Bank')}
          </Button>
        </div>
        <CardDescription>
          {props.editor.bankStatus?.built_at
            ? t('Bank built at {{time}}', {
                time: props.editor.bankStatus.built_at,
              })
            : t('Not loaded yet — will download automatically on first run')}
        </CardDescription>
      </CardHeader>
      <CardContent className='space-y-1 text-xs'>
        <div className='flex items-center gap-2'>
          <Badge
            variant={props.editor.bankStatus?.loaded ? 'default' : 'secondary'}
          >
            {props.editor.bankStatus?.loaded ? t('Loaded') : t('Unloaded')}
          </Badge>
          {props.editor.bankStatus?.cache_size_bytes ? (
            <span className='text-muted-foreground'>
              {formatNumber(
                Math.round(props.editor.bankStatus.cache_size_bytes / 1024),
                locale
              )}{' '}
              KB
            </span>
          ) : null}
        </div>
        {props.editor.bankStatus?.last_error ? (
          <p className='text-destructive'>
            {props.editor.bankStatus.last_error}
          </p>
        ) : null}
      </CardContent>
    </Card>
  )
}
