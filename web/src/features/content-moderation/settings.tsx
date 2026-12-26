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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { getGroups } from '@/features/users/api'

import { getPromptAuditCategories, getPromptAuditConfig } from './api'
import { PromptAuditNavigation } from './components/prompt-audit-navigation'
import { PromptAuditSettingsForm } from './settings-form'

function usePromptAuditSettingsData() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const configQuery = useQuery({
    queryKey: ['prompt-audit', 'config'],
    queryFn: async () => {
      const result = await getPromptAuditConfig()
      if (!result.success || !result.data) {
        throw new Error(
          result.message || t('Failed to load content moderation settings')
        )
      }
      return result
    },
  })
  const categoriesQuery = useQuery({
    queryKey: ['prompt-audit', 'categories'],
    queryFn: async () => {
      const result = await getPromptAuditCategories()
      if (!result.success || !result.data) {
        throw new Error(result.message || t('Failed to load risk categories'))
      }
      return result.data
    },
    staleTime: 5 * 60 * 1000,
  })
  const groupsQuery = useQuery({
    queryKey: ['groups', 'prompt-audit-settings'],
    queryFn: async () => {
      const result = await getGroups()
      return result.success ? (result.data ?? []) : []
    },
    staleTime: 5 * 60 * 1000,
  })

  return {
    t,
    queryClient,
    configQuery,
    categoriesQuery,
    groupsQuery,
  }
}

export function PromptAuditSettingsDialogContent() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()

  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return <LoadingState />
  }

  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <ErrorState
        description={
          error?.message || t('Content moderation settings are unavailable')
        }
        onRetry={() =>
          void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
        }
      />
    )
  }

  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
      layout='dialog'
    />
  )
}

export function PromptAuditSettingsInlineContent() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()
  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return <LoadingState />
  }
  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <ErrorState
        description={
          error?.message || t('Content moderation settings are unavailable')
        }
        onRetry={() =>
          void queryClient.invalidateQueries({ queryKey: ['prompt-audit'] })
        }
      />
    )
  }
  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
      layout='embedded'
    />
  )
}

export function PromptAuditSettings() {
  const { t, queryClient, configQuery, categoriesQuery, groupsQuery } =
    usePromptAuditSettingsData()

  if (
    configQuery.isLoading ||
    categoriesQuery.isLoading ||
    groupsQuery.isLoading
  ) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Content moderation settings')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='flex w-full flex-col gap-6'>
            <PromptAuditNavigation />
            <LoadingState />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const error = configQuery.error || categoriesQuery.error || groupsQuery.error
  if (error || !configQuery.data?.data) {
    return (
      <SectionPageLayout>
        <SectionPageLayout.Title>
          {t('Content moderation settings')}
        </SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className='flex w-full flex-col gap-6'>
            <PromptAuditNavigation />
            <ErrorState
              description={
                error?.message ||
                t('Content moderation settings are unavailable')
              }
              onRetry={() =>
                void queryClient.invalidateQueries({
                  queryKey: ['prompt-audit'],
                })
              }
            />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>
    )
  }

  const config = configQuery.data.data
  return (
    <PromptAuditSettingsForm
      key={config.config_version}
      initialConfig={config}
      categories={categoriesQuery.data ?? []}
      availableGroups={groupsQuery.data ?? []}
    />
  )
}
