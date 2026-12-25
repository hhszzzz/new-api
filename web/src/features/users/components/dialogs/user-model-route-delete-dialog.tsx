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

import { ConfirmDialog } from '@/components/confirm-dialog'

import type { UserModelRoute } from '../../types'

export function UserModelRouteDeleteDialog(props: {
  route: UserModelRoute | null
  pending: boolean
  onOpenChange: (open: boolean) => void
  onConfirm: () => void
}) {
  const { t } = useTranslation()
  if (!props.route) return null

  return (
    <ConfirmDialog
      open
      onOpenChange={props.onOpenChange}
      title={t('Delete model route')}
      desc={t('Delete the route from {{source}} to {{target}}?', {
        source: props.route.source_model,
        target: props.route.target_model,
      })}
      confirmText={t('Delete')}
      destructive
      handleConfirm={props.onConfirm}
      isLoading={props.pending}
    />
  )
}
