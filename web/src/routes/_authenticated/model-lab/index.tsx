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
import { createFileRoute, redirect, useNavigate } from '@tanstack/react-router'
import { useEffect } from 'react'
import z from 'zod'

import { DegradationTestPage } from '@/features/model-lab/degradation'
import { FingerprintTestPage } from '@/features/model-lab/fingerprint'
import type { ModelLabTab } from '@/features/model-lab/types'
import { canAccessResourceModule } from '@/lib/sidebar-resources-registry'
import { useAuthStore } from '@/stores/auth-store'

export const modelLabSearchSchema = z.object({
  tab: z.enum(['degradation', 'fingerprint']).optional().catch(undefined),
})

export function ensureModelLabAccess() {
  const { auth } = useAuthStore.getState()
  if (
    !canAccessResourceModule(auth.user, 'degradation_test') &&
    !canAccessResourceModule(auth.user, 'fingerprint_test')
  ) {
    throw redirect({ to: '/403' })
  }
}

function firstAccessibleTab(): ModelLabTab {
  const user = useAuthStore.getState().auth.user
  if (canAccessResourceModule(user, 'degradation_test')) return 'degradation'
  return 'fingerprint'
}

function ModelLabPage() {
  const navigate = useNavigate()
  const search = Route.useSearch()
  const user = useAuthStore((state) => state.auth.user)
  const canDegradation = canAccessResourceModule(user, 'degradation_test')
  const requestedTab = search.tab
  let activeTab: ModelLabTab = firstAccessibleTab()
  if (requestedTab === 'degradation' && canDegradation) {
    activeTab = requestedTab
  } else if (
    requestedTab === 'fingerprint' &&
    canAccessResourceModule(user, 'fingerprint_test')
  ) {
    activeTab = requestedTab
  }

  useEffect(() => {
    if (search.tab === activeTab) return
    void navigate({
      to: '/model-lab',
      search: { tab: activeTab },
      replace: true,
    })
  }, [activeTab, navigate, search.tab])

  const onTabChange = (tab: ModelLabTab) => {
    void navigate({ to: '/model-lab', search: { tab } })
  }

  if (activeTab === 'fingerprint') {
    return (
      <FingerprintTestPage activeTab={activeTab} onTabChange={onTabChange} />
    )
  }

  return <DegradationTestPage activeTab={activeTab} onTabChange={onTabChange} />
}

export const Route = createFileRoute('/_authenticated/model-lab/')({
  beforeLoad: ensureModelLabAccess,
  validateSearch: modelLabSearchSchema,
  component: ModelLabPage,
})
