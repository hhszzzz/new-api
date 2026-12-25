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
import { Check } from 'lucide-react'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { useProtocolCatalog } from '@/features/protocols/api'
import type { ProtocolCatalog } from '@/features/protocols/types'

import { AdvancedCustomEditorBody } from './advanced-custom-editor-dialog/advanced-custom-editor-body'
import type { AdvancedCustomEditorDialogProps } from './advanced-custom-editor-dialog/advanced-custom-editor-dialog-utils'
import { getAdvancedCustomEditorHeader } from './advanced-custom-editor-dialog/advanced-custom-editor-header'
import { useAdvancedCustomEditorState } from './advanced-custom-editor-dialog/advanced-custom-editor-state'

export function AdvancedCustomEditorDialog(
  props: AdvancedCustomEditorDialogProps
) {
  const catalogQuery = useProtocolCatalog(props.open)
  const catalog = catalogQuery.data?.catalog
  return (
    <AdvancedCustomEditorDialogSession
      key={`${props.open}:${props.value}`}
      props={props}
      catalog={catalog}
      catalogQuery={catalogQuery}
    />
  )
}

function AdvancedCustomEditorDialogSession(props: {
  props: AdvancedCustomEditorDialogProps
  catalog?: ProtocolCatalog
  catalogQuery: ReturnType<typeof useProtocolCatalog>
}) {
  const state = useAdvancedCustomEditorState({
    ...props.props,
    catalog: props.catalog,
  })
  const catalogQuery = props.catalogQuery
  const header = getAdvancedCustomEditorHeader(state.t)
  const {
    applySelectedTemplate,
    routeRows,
    selectedTemplate,
    setTemplateConfirmOpen,
    templateConfirmOpen,
    t,
  } = state

  return (
    <Dialog
      open={props.props.open}
      onOpenChange={props.props.onOpenChange}
      title={header.title}
      description={header.description}
      contentClassName='flex max-h-[min(90dvh,var(--dialog-available-height))] flex-col gap-0 p-0 sm:max-w-5xl'
      headerClassName={header.className}
      footerClassName='border-t px-6 py-4'
      contentHeight='70vh'
      footer={
        <>
          <Button
            type='button'
            variant='outline'
            onClick={() => props.props.onOpenChange(false)}
          >
            {state.t('Cancel')}
          </Button>
          <Button
            type='button'
            onClick={state.saveConfig}
            disabled={!props.catalog || catalogQuery.isError}
          >
            <Check data-icon='inline-start' />
            {state.t('Save changes')}
          </Button>
        </>
      }
    >
      <AdvancedCustomEditorBody
        state={state}
        catalogPending={catalogQuery.isPending}
        catalogError={catalogQuery.isError}
        onRetry={() => void catalogQuery.refetch()}
      />
      <ConfirmDialog
        open={templateConfirmOpen}
        onOpenChange={setTemplateConfirmOpen}
        title={t('Replace forwarding routes?')}
        desc={t(
          'This will remove {{removed}} forwarding routes and replace them with the {{template}} template ({{created}} routes). Model list and balance routes will be preserved.',
          {
            removed: routeRows.length,
            created: selectedTemplate?.config.advanced_routes?.length || 0,
            template: selectedTemplate?.label || '',
          }
        )}
        confirmText={t('Replace')}
        handleConfirm={applySelectedTemplate}
      />
    </Dialog>
  )
}

export { RouteModeBadges } from './advanced-custom-editor-dialog/advanced-custom-editor-route-editors'
