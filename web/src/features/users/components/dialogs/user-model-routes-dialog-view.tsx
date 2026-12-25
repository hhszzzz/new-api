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
import { Code, GitBranch, Loader2, Plus, Table } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Dialog } from '@/components/dialog'
import { JsonCodeEditor } from '@/components/json-code-editor'
import { Button } from '@/components/ui/button'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'

import type {
  UserModelRoutesDialogProps,
  useUserModelRoutesDialogController,
} from './use-user-model-routes-dialog-controller'
import { UserModelRouteDeleteDialog } from './user-model-route-delete-dialog'
import { UserModelRouteFormSection } from './user-model-route-form-section'
import { UserModelRouteList } from './user-model-route-list'

type UserModelRoutesDialogController = ReturnType<
  typeof useUserModelRoutesDialogController
>

export function UserModelRoutesDialogView(viewProps: {
  controller: UserModelRoutesDialogController
  dialog: UserModelRoutesDialogProps
}) {
  const props = viewProps.dialog
  const { t } = useTranslation()
  const {
    setDraft,
    editingId,
    setEditingId,
    saving,
    deleteTarget,
    setDeleteTarget,
    deleting,
    editorMode,
    jsonDraft,
    setJsonDraft,
    jsonSaving,
    routesQuery,
    routes,
    routesFailed,
    canSaveRoute,
    togglingRouteId,
    resetDraft,
    handleSave,
    handleDelete,
    handleRouteEnabledChange,
    handleClose,
    handleEditorModeChange,
    handleJsonSave,
    draftFromRoute,
  } = viewProps.controller
  return (
    <>
      <Dialog
        open={props.open}
        onOpenChange={handleClose}
        title={t('User Model Routes')}
        description={`${props.username || '-'} (ID: ${props.userId || '-'})`}
        contentClassName='sm:max-w-3xl'
        bodyClassName='space-y-5'
        footer={
          editorMode === 'json' ? (
            <>
              <Button
                variant='outline'
                onClick={() => handleClose(false)}
                disabled={jsonSaving}
              >
                {t('Close')}
              </Button>
              <Button
                onClick={handleJsonSave}
                disabled={jsonSaving || props.userId === null}
              >
                {jsonSaving ? <Loader2 className='animate-spin' /> : <Code />}
                {t('Save JSON')}
              </Button>
            </>
          ) : (
            <>
              <Button
                variant='outline'
                onClick={() => handleClose(false)}
                disabled={saving}
              >
                {t('Close')}
              </Button>
              <Button onClick={handleSave} disabled={!canSaveRoute}>
                {saving ? <Loader2 className='animate-spin' /> : <GitBranch />}
                {editingId ? t('Save route') : t('Add route')}
              </Button>
            </>
          )
        }
      >
        <div className='space-y-5'>
          <Tabs
            value={editorMode}
            onValueChange={handleEditorModeChange}
            className='space-y-2'
          >
            <TabsList>
              <TabsTrigger value='form'>
                <Table className='h-4 w-4' aria-hidden='true' />
                {t('Form')}
              </TabsTrigger>
              <TabsTrigger value='json'>
                <Code className='h-4 w-4' aria-hidden='true' />
                {t('JSON')}
              </TabsTrigger>
            </TabsList>
          </Tabs>
          {editorMode === 'json' ? (
            <div className='space-y-2'>
              <JsonCodeEditor
                value={jsonDraft}
                onChange={setJsonDraft}
                ariaLabel={t('User Model Routes')}
              />
              <p className='text-muted-foreground text-xs'>
                {t(
                  'Saving replaces the whole route set with this JSON array. Fields: source_model, target_model, execution_groups, all_groups, groups, channel_ids, inject_prompt, pool_name, enabled.'
                )}
              </p>
            </div>
          ) : (
            <>
              <UserModelRouteFormSection
                controller={viewProps.controller}
                onReset={resetDraft}
              />

              <section className='space-y-3'>
                <div className='flex items-center justify-between gap-3'>
                  <h3 className='text-sm font-medium'>
                    {t('Configured routes')}
                  </h3>
                  <span className='text-muted-foreground text-xs tabular-nums'>
                    {routes.length}
                  </span>
                </div>
                <UserModelRouteList
                  routes={routes}
                  loading={routesQuery.isLoading}
                  failed={routesFailed}
                  togglingRouteId={togglingRouteId}
                  onRetry={() => void routesQuery.refetch()}
                  onToggle={(route, enabled) => {
                    void handleRouteEnabledChange(route, enabled)
                  }}
                  onEdit={(route) => {
                    setEditingId(route.id)
                    setDraft(draftFromRoute(route))
                  }}
                  onDelete={setDeleteTarget}
                />
              </section>

              <Button
                variant='outline'
                className='w-full'
                onClick={resetDraft}
                disabled={saving}
              >
                <Plus />
                {t('Start a new route')}
              </Button>
            </>
          )}
        </div>
      </Dialog>

      <UserModelRouteDeleteDialog
        route={deleteTarget}
        pending={deleting}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        onConfirm={handleDelete}
      />
    </>
  )
}
