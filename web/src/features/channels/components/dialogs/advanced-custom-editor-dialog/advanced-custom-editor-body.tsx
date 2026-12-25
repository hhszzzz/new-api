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
import {
  ChevronDown,
  ChevronRight,
  CircleDollarSign,
  Code2,
  ListTree,
} from 'lucide-react'

import { ErrorState } from '@/components/error-state'
import { JsonCodeEditor } from '@/components/json-code-editor'
import { LoadingState } from '@/components/loading-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Combobox } from '@/components/ui/combobox'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import {
  ADVANCED_CUSTOM_BALANCE_PATH,
  ADVANCED_CUSTOM_MODEL_LIST_PATH,
  ADVANCED_CUSTOM_TEMPLATE_OPTIONS,
  getAdvancedCustomIncomingPathLabel,
  getAdvancedCustomTemplateConfig,
  stringifyAdvancedCustomConfig,
  replaceAdvancedCustomManagementRoute,
} from '../../../lib/advanced-custom'
import type { AdvancedCustomEditorTab } from './advanced-custom-editor-dialog-utils'
import { AdvancedCustomEditorQuerySections } from './advanced-custom-editor-query'
import {
  RouteGroupEditor,
  RouteModeBadges,
} from './advanced-custom-editor-route-editors'
import type { AdvancedCustomEditorState } from './advanced-custom-editor-state'

export function AdvancedCustomEditorBody(props: {
  state: AdvancedCustomEditorState
  catalogPending: boolean
  catalogError: boolean
  onRetry: () => void
}) {
  const {
    activeTab,
    addRoute,
    addRouteForIncomingPath,
    availableIncomingPathOptions,
    balanceRoute,
    canFixCatchAllOrder,
    expandedRouteGroups,
    fixCatchAllOrder,
    handleJsonChange,
    jsonError,
    jsonText,
    modelListRoute,
    moveRouteToGroupEnd,
    moveRouteWithinGroup,
    removeRoute,
    routeGroups,
    routeRows,
    selectTemplate,
    setConfig,
    setExpandedRouteGroups,
    switchTab,
    templateKey,
    updateGroupIncomingPath,
    updateRoute,
    usedIncomingPaths,
    validationError,
  } = props.state
  const catalog = props.state.catalog
  const t = props.state.t
  return (
    <Tabs
      value={activeTab}
      onValueChange={(value) => switchTab(value as AdvancedCustomEditorTab)}
      className='min-w-0 gap-0'
    >
      {props.catalogPending && <LoadingState className='min-h-0 py-4' />}
      {props.catalogError && (
        <ErrorState className='min-h-0 py-4' onRetry={props.onRetry} />
      )}
      <div className='border-b px-4 py-3'>
        <TabsList className='grid h-auto w-full grid-cols-2 gap-1 sm:grid-cols-4'>
          <TabsTrigger value='forwarding'>
            <ListTree className='size-4' aria-hidden='true' />
            {t('Forwarding Routes')}
            <Badge variant='outline'>{routeRows.length}</Badge>
          </TabsTrigger>
          <TabsTrigger value='models'>
            <ListTree className='size-4' aria-hidden='true' />
            {t('Model List')}
            <Badge variant='outline'>
              {modelListRoute ? t('Configured') : t('Not configured')}
            </Badge>
          </TabsTrigger>
          <TabsTrigger value='balance'>
            <CircleDollarSign className='size-4' aria-hidden='true' />
            {t('Balance Query')}
            <Badge variant='outline'>
              {balanceRoute ? t('Configured') : t('Not configured')}
            </Badge>
          </TabsTrigger>
          <TabsTrigger value='json'>
            <Code2 className='size-4' aria-hidden='true' />
            {t('Full JSON')}
          </TabsTrigger>
        </TabsList>
      </div>

      <TabsContent value='forwarding' className='flex flex-col gap-4 p-4'>
        <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
          <div>
            <p className='font-medium'>{t('Forwarding Routes')}</p>
            <p className='text-muted-foreground text-xs'>
              {t('Add routes individually or replace them from a template.')}
            </p>
          </div>
          <div className='flex flex-wrap gap-2'>
            <Combobox
              options={availableIncomingPathOptions}
              value=''
              onValueChange={(incomingPath) => {
                if (typeof incomingPath === 'string') addRoute(incomingPath)
              }}
              disabled={availableIncomingPathOptions.length === 0}
              className='w-full'
              placeholder={t('Add route')}
            />
            <Select
              value={null}
              onValueChange={(value) => {
                if (typeof value === 'string') selectTemplate(value)
              }}
            >
              <SelectTrigger size='sm'>
                <SelectValue placeholder={t('Add template')} />
              </SelectTrigger>
              <SelectContent align='end' alignItemWithTrigger={false}>
                <SelectGroup>
                  {ADVANCED_CUSTOM_TEMPLATE_OPTIONS.map((template) => (
                    <SelectItem key={template.value} value={template.value}>
                      {t(template.label)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() => setExpandedRouteGroups(new Set())}
            >
              {t('Collapse all')}
            </Button>
            <Button
              type='button'
              variant='outline'
              size='sm'
              onClick={() =>
                setExpandedRouteGroups(
                  new Set(routeGroups.map((group) => group.incomingPath))
                )
              }
            >
              {t('Expand all')}
            </Button>
          </div>
        </div>

        {validationError ? (
          <Alert variant='destructive'>
            <AlertDescription className='flex flex-col gap-2 sm:flex-row sm:items-center sm:justify-between'>
              <span>
                {validationError.routeIndex !== undefined
                  ? `${t('Route')} ${validationError.routeIndex + 1}: `
                  : ''}
                {t(validationError.message)}
              </span>
              {canFixCatchAllOrder ? (
                <Button
                  type='button'
                  variant='outline'
                  size='sm'
                  onClick={fixCatchAllOrder}
                >
                  {t('Fix order')}
                </Button>
              ) : null}
            </AlertDescription>
          </Alert>
        ) : null}

        <div className='flex flex-col gap-3'>
          {routeGroups.map((routeGroup) => (
            <Collapsible
              key={routeGroup.incomingPath || 'advanced-custom-empty-path'}
              open={expandedRouteGroups.has(routeGroup.incomingPath)}
              onOpenChange={(expanded) =>
                setExpandedRouteGroups((current) => {
                  const next = new Set(current)
                  if (expanded) next.add(routeGroup.incomingPath)
                  else next.delete(routeGroup.incomingPath)
                  return next
                })
              }
              className='rounded-md border'
            >
              <CollapsibleTrigger
                render={
                  <button
                    type='button'
                    className='hover:bg-muted/50 focus-visible:ring-ring/50 flex min-h-11 w-full items-center gap-3 rounded-md px-3 py-2 text-left outline-none focus-visible:ring-3'
                  />
                }
              >
                {expandedRouteGroups.has(routeGroup.incomingPath) ? (
                  <ChevronDown className='size-4 shrink-0' aria-hidden='true' />
                ) : (
                  <ChevronRight
                    className='size-4 shrink-0'
                    aria-hidden='true'
                  />
                )}
                <span className='min-w-0 flex-1'>
                  <span className='flex min-w-0 flex-wrap items-center gap-2'>
                    <span className='truncate font-medium'>
                      {getAdvancedCustomIncomingPathLabel(
                        routeGroup.incomingPath
                      )}
                    </span>
                    <RouteModeBadges
                      catalog={catalog}
                      routes={routeGroup.routeRows.map(
                        (routeRow) => routeRow.route
                      )}
                    />
                  </span>
                  <span className='text-muted-foreground block truncate font-mono text-xs'>
                    {routeGroup.incomingPath}
                  </span>
                </span>
                <Badge variant='outline'>
                  {routeGroup.routeRows.length} {t('Routes')}
                </Badge>
              </CollapsibleTrigger>
              <CollapsibleContent className='border-t'>
                <RouteGroupEditor
                  catalog={catalog}
                  group={routeGroup}
                  usedIncomingPaths={usedIncomingPaths}
                  validationError={validationError}
                  hideHeader
                  onAddRoute={() =>
                    addRouteForIncomingPath(routeGroup.incomingPath)
                  }
                  onIncomingPathChange={(nextIncomingPath) =>
                    updateGroupIncomingPath(routeGroup, nextIncomingPath)
                  }
                  onMoveRoute={(index, direction) =>
                    moveRouteWithinGroup(index, direction)
                  }
                  onMoveRouteToEnd={moveRouteToGroupEnd}
                  onRemoveRoute={removeRoute}
                  onRouteChange={updateRoute}
                />
              </CollapsibleContent>
            </Collapsible>
          ))}
        </div>
      </TabsContent>

      <AdvancedCustomEditorQuerySections
        modelListRoute={modelListRoute}
        balanceRoute={balanceRoute}
        onModelListChange={(route) =>
          setConfig((current) =>
            replaceAdvancedCustomManagementRoute(
              current,
              ADVANCED_CUSTOM_MODEL_LIST_PATH,
              route
            )
          )
        }
        onBalanceChange={(route) =>
          setConfig((current) =>
            replaceAdvancedCustomManagementRoute(
              current,
              ADVANCED_CUSTOM_BALANCE_PATH,
              route
            )
          )
        }
      />

      <TabsContent value='json' className='p-4'>
        <JsonCodeEditor
          value={jsonText}
          onChange={handleJsonChange}
          placeholder={stringifyAdvancedCustomConfig(
            getAdvancedCustomTemplateConfig(templateKey)
          )}
          heightClassName='h-[420px] min-h-[420px] max-h-[420px]'
          aria-invalid={Boolean(jsonError)}
          ariaLabel={t('Advanced text editing')}
        />
        <p className='text-muted-foreground mt-2 text-xs'>
          {t('Edit JSON text directly. Format will be validated on save.')}
        </p>
        {jsonError ? (
          <p className='text-destructive mt-1 text-xs'>{jsonError}</p>
        ) : null}
      </TabsContent>
    </Tabs>
  )
}
