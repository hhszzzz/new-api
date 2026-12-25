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
import { ErrorState } from '@/components/error-state'
import { Skeleton } from '@/components/ui/skeleton'
import { AdminSelfTestPanel } from '@/features/model-lab/components/admin-self-test-panel'
import { CaseEditorDialog } from '@/features/model-lab/components/case-editor-dialog'

import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { ModelLabAdminCasesCard } from './model-lab-admin-cases-card'
import { ModelLabAccessSettings } from './model-lab/model-lab-access-settings'
import { ModelLabInspectionRunner } from './model-lab/model-lab-inspection-runner'
import { ModelLabInspectionTargets } from './model-lab/model-lab-inspection-targets'
import { ModelLabReferenceBankStatus } from './model-lab/model-lab-reference-bank-status'
import { ModelLabScheduleSettings } from './model-lab/model-lab-schedule-settings'
import { useModelLabSettings } from './model-lab/use-model-lab-settings'

export function ModelLabSettingsSection() {
  const { t } = useTranslation()
  const state = useModelLabSettings()

  if (!state.draft && state.settingsQuery.isError) {
    return (
      <SettingsSection title={t('Model Lab')}>
        <ErrorState
          title={t('Failed to load Model Lab settings')}
          onRetry={() => void state.settingsQuery.refetch()}
          className='min-h-0 py-6'
        />
      </SettingsSection>
    )
  }

  if (state.settingsQuery.isLoading || !state.draft) {
    return (
      <SettingsSection title={t('Model Lab')}>
        <div className='space-y-4'>
          <Skeleton className='h-24 w-full rounded-xl' />
          <Skeleton className='h-72 w-full rounded-xl' />
        </div>
      </SettingsSection>
    )
  }

  const editor = { ...state, draft: state.draft }
  const cases = state.casesQuery.data ?? []

  return (
    <SettingsSection title={t('Model Lab')}>
      <SettingsPageFormActions
        onSave={state.handleSaveSettings}
        isSaving={state.saveSettingsMutation.isPending}
        isSaveDisabled={!state.isDirty}
        saveLabel='Save Model Lab settings'
      />

      <div className='space-y-6'>
        {/* Runtime status & quick actions */}
        <div className='grid gap-4 md:grid-cols-2'>
          <ModelLabReferenceBankStatus editor={editor} />

          <ModelLabInspectionRunner editor={editor} />
        </div>

        {/* Module toggles & visibility */}
        <ModelLabAccessSettings editor={editor} />

        {/* Self-test guardrails, scheduling, fingerprint & judge */}
        <ModelLabScheduleSettings editor={editor} />

        {/* Inspection Targets */}
        <ModelLabInspectionTargets editor={editor} />

        <ModelLabAdminCasesCard
          cases={cases}
          loading={state.casesQuery.isLoading}
          failed={state.casesQuery.isError}
          onRetry={() => void state.casesQuery.refetch()}
          onCreate={() => {
            state.setEditingCase(null)
            state.setCaseDialogOpen(true)
          }}
          onEdit={(item) => {
            state.setEditingCase(item)
            state.setCaseDialogOpen(true)
          }}
          onDelete={state.setDeletingCase}
        />

        <AdminSelfTestPanel
          settings={state.settingsQuery.data?.settings ?? null}
        />
      </div>

      <CaseEditorDialog
        key={`${state.editingCase?.id ?? 'new'}-${state.caseDialogOpen ? 'open' : 'closed'}`}
        open={state.caseDialogOpen}
        editingCase={state.editingCase}
        saving={state.saveCaseMutation.isPending}
        onOpenChange={state.setCaseDialogOpen}
        onSave={(payload, id) => state.saveCaseMutation.mutate({ payload, id })}
      />

      <ConfirmDialog
        open={state.deletingCase !== null}
        onOpenChange={(open) => {
          if (!open) state.setDeletingCase(null)
        }}
        title={t('Delete Degradation Case')}
        desc={t('This custom degradation case will be permanently removed.')}
        destructive
        isLoading={state.deleteCaseMutation.isPending}
        handleConfirm={() => {
          if (state.deletingCase) {
            state.deleteCaseMutation.mutate(state.deletingCase.id)
          }
        }}
      />
    </SettingsSection>
  )
}
