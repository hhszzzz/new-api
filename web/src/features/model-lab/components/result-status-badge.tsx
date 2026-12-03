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

import { Badge } from '@/components/ui/badge'
import { cn } from '@/lib/utils'

export function ResultStatusBadge(props: {
  status: string
  className?: string
}) {
  const { t } = useTranslation()

  if (props.status === 'passed') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
          props.className
        )}
      >
        {t('Test Passed')}
      </Badge>
    )
  }
  if (props.status === 'failed') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-destructive/40 bg-destructive/10 text-destructive',
          props.className
        )}
      >
        {t('Failed')}
      </Badge>
    )
  }
  if (props.status === 'inconclusive') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300',
          props.className
        )}
      >
        {t('Inconclusive')}
      </Badge>
    )
  }
  if (props.status === 'error') {
    return (
      <Badge variant='destructive' className={props.className}>
        {t('Error')}
      </Badge>
    )
  }
  if (props.status === 'canceled') {
    return (
      <Badge variant='secondary' className={props.className}>
        {t('Canceled')}
      </Badge>
    )
  }
  return (
    <Badge variant='secondary' className={props.className}>
      {t('Unscored')}
    </Badge>
  )
}

export function FingerprintVerdictBadge(props: {
  verdict?: string
  className?: string
}) {
  const { t } = useTranslation()

  if (props.verdict === 'match') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-emerald-500/40 bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
          props.className
        )}
      >
        {t('Match')}
      </Badge>
    )
  }
  if (props.verdict === 'family_match') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-sky-500/40 bg-sky-500/10 text-sky-700 dark:text-sky-300',
          props.className
        )}
      >
        {t('Same Family')}
      </Badge>
    )
  }
  if (props.verdict === 'tier_downgrade') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-orange-500/40 bg-orange-500/10 text-orange-700 dark:text-orange-300',
          props.className
        )}
      >
        {t('Tier Downgrade')}
      </Badge>
    )
  }
  if (props.verdict === 'mismatch') {
    return (
      <Badge
        variant='outline'
        className={cn(
          'border-destructive/40 bg-destructive/10 text-destructive',
          props.className
        )}
      >
        {t('Suspected Mismatch')}
      </Badge>
    )
  }
  if (props.verdict === 'insufficient_data') {
    return (
      <Badge variant='secondary' className={props.className}>
        {t('Insufficient Data')}
      </Badge>
    )
  }
  return (
    <Badge
      variant='outline'
      className={cn(
        'border-amber-500/40 bg-amber-500/10 text-amber-700 dark:text-amber-300',
        props.className
      )}
    >
      {t('Inconclusive')}
    </Badge>
  )
}
