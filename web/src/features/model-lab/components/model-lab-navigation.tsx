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

import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { canAccessResourceModule } from '@/lib/sidebar-resources-registry'
import { useAuthStore } from '@/stores/auth-store'

import type { ModelLabTab } from '../types'

export type ModelLabNavigationProps = {
  activeTab: ModelLabTab
  onTabChange: (tab: ModelLabTab) => void
}

export function ModelLabNavigation(props: ModelLabNavigationProps) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const canDegradation = canAccessResourceModule(user, 'degradation_test')
  const canFingerprint = canAccessResourceModule(user, 'fingerprint_test')

  return (
    <nav aria-label={t('Model Lab')}>
      <Tabs
        value={props.activeTab}
        onValueChange={(value) => props.onTabChange(value as ModelLabTab)}
      >
        <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
          {canDegradation ? (
            <TabsTrigger value='degradation'>
              {t('Degradation Test')}
            </TabsTrigger>
          ) : null}
          {canFingerprint ? (
            <TabsTrigger value='fingerprint'>
              {t('Fingerprint Detection')}
            </TabsTrigger>
          ) : null}
        </TabsList>
      </Tabs>
    </nav>
  )
}
