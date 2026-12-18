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
import { EmbeddedPage } from '@/components/embedded-page'
import { PublicLayout } from '@/components/layout'
import type { CustomHeaderNavItem } from '@/lib/nav-modules'

type CustomNavigationPageProps = {
  item: CustomHeaderNavItem
}

export function CustomNavigationPage(props: CustomNavigationPageProps) {
  return (
    <PublicLayout showMainContainer={false}>
      <main className='flex h-svh min-h-0 flex-col pt-16'>
        <EmbeddedPage
          src={props.item.url}
          title={props.item.title}
          className='min-h-0 flex-1'
        />
      </main>
    </PublicLayout>
  )
}
