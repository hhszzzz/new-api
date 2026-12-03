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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import {
  getOptionValue,
  useSystemOptions,
} from '@/features/system-settings/hooks/use-system-options'
import { ProtocolSettingsCard } from '@/features/system-settings/models/protocol-settings-card'
import { ClientPolicySettingsSection } from '@/features/system-settings/operations/client-policy-settings-section'

import {
  DEFAULT_CLIENT_POLICY_SETTINGS,
  DEFAULT_PROTOCOL_POLICY_SETTINGS,
} from './builtin-registry'

export function RequestProtocolSettingsDialogContent() {
  const { t } = useTranslation()
  const { data, isLoading, isError, refetch } = useSystemOptions()
  const settings = useMemo(
    () => getOptionValue(data?.data, DEFAULT_PROTOCOL_POLICY_SETTINGS),
    [data?.data]
  )

  if (isLoading) return <LoadingState />
  if (isError && !data) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void refetch()}
      />
    )
  }

  return (
    <ProtocolSettingsCard
      value={settings['global.protocol_policy'] || '{"version":1}'}
    />
  )
}

export function RequestClientPolicyDialogContent() {
  const { t } = useTranslation()
  const { data, isLoading, isError, refetch } = useSystemOptions()
  const defaultValues = useMemo(() => {
    const settings = getOptionValue(data?.data, DEFAULT_CLIENT_POLICY_SETTINGS)
    return {
      'client_policy_setting.enabled':
        settings['client_policy_setting.enabled'] ?? 'true',
      'client_policy_setting.rules':
        settings['client_policy_setting.rules'] ?? '[]',
      'client_policy_setting.group_policies':
        settings['client_policy_setting.group_policies'] ?? '{}',
    }
  }, [data?.data])

  if (isLoading) return <LoadingState />
  if (isError && !data) {
    return (
      <ErrorState
        title={t('Failed to load settings')}
        onRetry={() => void refetch()}
      />
    )
  }

  return (
    <ClientPolicySettingsSection defaultValues={defaultValues} layout='tabs' />
  )
}
