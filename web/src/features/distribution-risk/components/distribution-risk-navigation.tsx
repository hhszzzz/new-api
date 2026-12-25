import { useNavigate } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { useAuthStore } from '@/stores/auth-store'

export function DistributionRiskNavigation() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const user = useAuthStore((state) => state.auth.user)
  const canRead = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.READ
  )
  const canManage = hasPermission(
    user,
    ADMIN_PERMISSION_RESOURCES.DISTRIBUTION_RISK,
    ADMIN_PERMISSION_ACTIONS.MANAGE
  )
  const active =
    (typeof window !== 'undefined' ? window.location.pathname : '') ===
    '/distribution-risk/settings'
      ? 'settings'
      : 'logs'

  return (
    <nav aria-label={t('Distribution risk')}>
      <Tabs
        value={active}
        onValueChange={(value) => {
          void navigate({
            to:
              value === 'settings'
                ? '/distribution-risk/settings'
                : '/distribution-risk',
          })
        }}
      >
        <TabsList className='max-w-full flex-wrap justify-start group-data-horizontal/tabs:h-auto'>
          {canRead && <TabsTrigger value='logs'>{t('Risk logs')}</TabsTrigger>}
          {canManage && (
            <TabsTrigger value='settings'>
              {t('Detection settings')}
            </TabsTrigger>
          )}
        </TabsList>
      </Tabs>
    </nav>
  )
}
