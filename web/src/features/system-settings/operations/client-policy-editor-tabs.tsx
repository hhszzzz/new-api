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
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

type Props = {
  groups: ReactNode
  rules: ReactNode
  restrictedGroupCount?: number
  ruleCount?: number
  showCounts?: boolean
}

export function ClientPolicyEditorTabs(props: Props) {
  const { t } = useTranslation()
  return (
    <Tabs defaultValue='groups' className='w-full gap-4 lg:col-span-2'>
      <TabsList>
        <TabsTrigger value='groups' className='px-3'>
          <span>{t('Group client policies')}</span>
          {props.showCounts && (props.restrictedGroupCount ?? 0) > 0 && (
            <Badge variant='secondary' className='h-4 px-1.5 text-[11px]'>
              {props.restrictedGroupCount}
            </Badge>
          )}
        </TabsTrigger>
        <TabsTrigger value='rules' className='px-3'>
          <span>{t('Custom client identification rules')}</span>
          {props.showCounts && (props.ruleCount ?? 0) > 0 && (
            <Badge variant='secondary' className='h-4 px-1.5 text-[11px]'>
              {props.ruleCount}
            </Badge>
          )}
        </TabsTrigger>
      </TabsList>
      <TabsContent value='groups'>{props.groups}</TabsContent>
      <TabsContent value='rules'>{props.rules}</TabsContent>
    </Tabs>
  )
}
