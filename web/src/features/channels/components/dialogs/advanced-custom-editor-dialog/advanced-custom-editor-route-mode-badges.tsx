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
import { ArrowRight, Send, Shuffle } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import type { ProtocolCatalog } from '@/features/protocols/types'

import { getAdvancedCustomTarget } from '../../../lib/advanced-custom'
import type { AdvancedCustomRoute } from '../../../types'

export function RouteModeBadges(props: {
  routes: AdvancedCustomRoute[]
  catalog?: ProtocolCatalog
}) {
  const { t } = useTranslation()
  const targets = [
    ...new Set(
      props.routes.map((route) => getAdvancedCustomTarget(route, props.catalog))
    ),
  ]
  const badges = targets.map((target) => (
    <Badge
      key={target}
      variant={target === 'native' ? 'secondary' : 'outline'}
      className='max-w-full'
    >
      {target === 'native' ? (
        <ArrowRight aria-hidden='true' />
      ) : (
        <Shuffle aria-hidden='true' />
      )}
      <span className='truncate'>
        {target === 'native'
          ? t('Native forwarding')
          : props.catalog?.protocols.find((protocol) => protocol.id === target)
              ?.name || t('Protocol conversion')}
      </span>
    </Badge>
  ))
  return (
    <>
      {badges}
      {props.routes.some((route) => route.pass_through_body_enabled) && (
        <Badge variant='outline' className='max-w-full'>
          <Send aria-hidden='true' />
          <span className='truncate'>{t('Pass-through')}</span>
        </Badge>
      )}
    </>
  )
}
