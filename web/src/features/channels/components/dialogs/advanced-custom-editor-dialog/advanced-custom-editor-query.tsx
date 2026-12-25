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

import { TabsContent } from '@/components/ui/tabs'

import {
  ADVANCED_CUSTOM_BALANCE_LABEL,
  ADVANCED_CUSTOM_BALANCE_PATH,
  ADVANCED_CUSTOM_MODEL_LIST_LABEL,
  ADVANCED_CUSTOM_MODEL_LIST_PATH,
} from '../../../lib/advanced-custom'
import type { AdvancedCustomRoute } from '../../../types'
import { ManagementRouteEditor } from './advanced-custom-editor-route-editors'

export function AdvancedCustomEditorQuerySections(props: {
  modelListRoute: AdvancedCustomRoute | undefined
  balanceRoute: AdvancedCustomRoute | undefined
  onModelListChange: (route: AdvancedCustomRoute | null) => void
  onBalanceChange: (route: AdvancedCustomRoute | null) => void
}) {
  const { t } = useTranslation()
  return (
    <>
      <TabsContent value='models' className='p-4'>
        <ManagementRouteEditor
          route={props.modelListRoute}
          path={ADVANCED_CUSTOM_MODEL_LIST_PATH}
          title={ADVANCED_CUSTOM_MODEL_LIST_LABEL}
          description={t(
            'This route is used only by channel management to discover upstream models.'
          )}
          onChange={props.onModelListChange}
        />
      </TabsContent>
      <TabsContent value='balance' className='p-4'>
        <ManagementRouteEditor
          route={props.balanceRoute}
          path={ADVANCED_CUSTOM_BALANCE_PATH}
          title={ADVANCED_CUSTOM_BALANCE_LABEL}
          description={t(
            'This route is used only by channel management to query the upstream balance.'
          )}
          onChange={props.onBalanceChange}
        />
      </TabsContent>
    </>
  )
}
