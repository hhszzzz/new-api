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
  ArrowLeft,
  ChevronDown,
  ClipboardPaste,
  Loader2,
  Server,
} from 'lucide-react'
import type { ReactNode } from 'react'

import {
  sideDrawerContentClassName,
  sideDrawerFooterClassName,
  sideDrawerFormClassName,
  sideDrawerHeaderClassName,
} from '@/components/drawer-layout'
import { ErrorState } from '@/components/error-state'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Form } from '@/components/ui/form'
import { IconBadge } from '@/components/ui/icon-badge'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet'
import { SecureVerificationDialog } from '@/features/auth/secure-verification'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { CHANNEL_STATUS_LABELS } from '../../constants'
import { channelsQueryKeys } from '../../lib'
import type { Channel } from '../../types'
import { ChannelQuickOptions } from '../channel-quick-options'
import { ChannelTypeLogo } from '../channel-type-badge'
import { AdvancedCustomEditorDialog } from '../dialogs/advanced-custom-editor-dialog'
import { ChannelDisabledModelsDialog } from '../dialogs/channel-disabled-models-dialog'
import { ConfigureModelsDialog } from '../dialogs/configure-models-dialog'
import { MissingModelsConfirmationDialog } from '../dialogs/missing-models-confirmation-dialog'
import { ParamOverrideEditorDialog } from '../dialogs/param-override-editor-dialog'
import { PassthroughWarningDialog } from '../dialogs/passthrough-warning-dialog'
import { PluginLoginDialog } from '../dialogs/plugin-login-dialog'
import { StatusCodeRiskDialog } from '../dialogs/status-code-risk-dialog'
import { ChannelAdmissionRatelimitSection } from '../editor/channel-admission-ratelimit-section'
import { ChannelBasicFields } from '../editor/channel-basic-fields'
import { ChannelConnectionAuthSection } from '../editor/channel-connection-auth-section'
import { ChannelModelsEditorSection } from '../editor/channel-models-section'
import { ChannelPolicyPluginsSection } from '../editor/channel-policy-plugins-section'
import { ChannelRoutingProtocolSection } from '../editor/channel-routing-protocol-section'
import { ModelMappingBatchDialog } from '../model-mapping-batch-dialog'
import { ModelRedirectPanel } from '../model-redirect-panel'
import { ChannelConfiguration } from './channel-configuration'
import { ChannelProviderPicker } from './channel-provider-picker'
import { ChannelEditorLoadingState } from './sections'
import { useChannelEditorController } from './use-channel-editor-form'

type ChannelMutateDrawerProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: Channel | null
}

export function ChannelMutateDrawer({
  open,
  onOpenChange,
  currentRow,
}: ChannelMutateDrawerProps) {
  const controller = useChannelEditorController({
    open,
    onOpenChange,
    currentRow,
  })
  const {
    t,
    queryClient,
    canEditSensitive,
    canBindTaskPlugin,
    disabledModelsDialogOpen,
    setDisabledModelsDialogOpen,
    statusCodeRiskOpen,
    statusCodeRiskDetailItems,
    passthroughWarningKind,
    missingModelsDialogOpen,
    missingModelsList,
    channelFormRef,
    modelConfiguration,
    setModelConfiguration,
    paramOverrideEditorOpen,
    setParamOverrideEditorOpen,
    advancedCustomEditorOpen,
    setAdvancedCustomEditorOpen,
    clipboardConnectionInfo,
    setClipboardConnectionInfo,
    loginRequest,
    setLoginRequest,
    isEditing,
    drawerSide,
    channelId,
    sensitiveLocked,
    providerTarget,
    setChoosingProvider,
    configurationSection,
    setConfigurationSection,
    mappingDraftRequest,
    setMappingDraftRequest,
    batchMapping,
    setBatchMapping,
    redirectSyncModels,
    setRedirectSyncModels,
    viewportWide,
    redirectPanelPlacement,
    redirectPanelActive,
    showProviderPicker,
    providerControlRef,
    channelData,
    isChannelError,
    channelError,
    refetchChannel,
    verification,
    form,
    formValues,
    currentType,
    currentStatus,
    applyConnectionInfo,
    pasteConnectionInfoFromClipboard,
    isChannelDetailLoading,
    currentModelsArray,
    taskPluginOptionsQuery,
    pluginExtensions,
    boundTaskPlugin,
    providerLabel,
    pluginLogin,
    pluginLoginBindingChanged,
    responsesWebsocketSupported,
    selectProvider,
    configuration,
    mappingCount,
    modelOptions,
    modelFetchable,
    upstreamModelList,
    batchMappingSource,
    handleModelsChange,
    requestMappingDraft,
    handleBatchMappingApply,
    handlePanelMappingChange,
    handlePanelMappingCommit,
    closeRedirectPanel,
    handleMissingModelsAction,
    handleStatusCodeRiskAction,
    confirmEnablePassthrough,
    handlePassthroughWarningAction,
    isSubmitting,
    onSubmit,
    onInvalid,
    handleOpenChange,
  } = controller

  const editor = controller

  let submitLabel = t('Create Channel')
  if (isEditing && pluginLogin && pluginLoginBindingChanged) {
    submitLabel = t('Save and log in')
  } else if (isEditing) {
    submitLabel = t('Update Channel')
  } else if (pluginLogin) {
    submitLabel = t('Save and log in')
  }

  let formContent: ReactNode
  if (!isEditing && !providerTarget) {
    formContent = null
  } else if (isEditing && isChannelError && !channelData?.data) {
    formContent = (
      <ErrorState
        title={t('Failed to load channel')}
        description={getServerErrorMessage(
          channelError,
          t('Failed to load channel')
        )}
        onRetry={() => {
          void refetchChannel()
        }}
      />
    )
  } else if (isChannelDetailLoading) {
    formContent = <ChannelEditorLoadingState />
  } else {
    formContent = (
      <ChannelConfiguration
        section={configurationSection}
        onSectionChange={setConfigurationSection}
        statuses={configuration.sections}
        badges={{
          routing: {
            count: mappingCount,
            label: t('{{count}} model mapping(s)', { count: mappingCount }),
          },
        }}
        connection={
          <>
            <ChannelBasicFields
              form={form}
              isEditing={isEditing}
              currentType={currentType}
              sensitiveLocked={sensitiveLocked}
            />
            <ChannelConnectionAuthSection {...editor} />
          </>
        }
        models={<ChannelModelsEditorSection {...editor} />}
        quickOptions={
          viewportWide ? null : (
            <ChannelQuickOptions
              channelType={currentType}
              modelFetchable={modelFetchable}
              responsesWebsocket={responsesWebsocketSupported}
              sensitiveLocked={sensitiveLocked}
              disabled={isSubmitting}
              confirmEnablePassthrough={confirmEnablePassthrough}
            />
          )
        }
        routing={
          <>
            <ChannelRoutingProtocolSection {...editor} />
            <ChannelAdmissionRatelimitSection {...editor} />
          </>
        }
        request={<ChannelPolicyPluginsSection {...editor} area='request' />}
        other={<ChannelPolicyPluginsSection {...editor} area='other' />}
      />
    )
  }
  let description = t(
    'Configure the connection and models, then create the channel.'
  )
  if (showProviderPicker && providerTarget) {
    description = `${t('Current:')} ${providerLabel}`
  } else if (isEditing) {
    description = t(
      "Update channel configuration and click save when you're done."
    )
  } else if (showProviderPicker) {
    description = t('Choose a provider or plugin to configure your channel.')
  }

  const loginDialog = loginRequest &&
    loginRequest.placement !== 'waiting-for-drawer' && (
      <PluginLoginDialog
        open
        onOpenChange={(nextOpen) => {
          if (!nextOpen) setLoginRequest(null)
        }}
        channelId={loginRequest.channelId}
        keyIndex={loginRequest.keyIndex}
        add={loginRequest.add}
        plugin={loginRequest.plugin}
        onDone={() => {
          // A login can enable the channel, so the list refreshes too.
          void queryClient.invalidateQueries({
            queryKey: channelsQueryKeys.detail(loginRequest.channelId),
          })
          void queryClient.invalidateQueries({
            queryKey: channelsQueryKeys.pluginCredentials(
              loginRequest.channelId
            ),
          })
          void queryClient.invalidateQueries({
            queryKey: channelsQueryKeys.lists(),
          })
        }}
      />
    )

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={handleOpenChange}
        onOpenChangeComplete={(nextOpen) => {
          if (!nextOpen) {
            setLoginRequest((current) =>
              current?.placement === 'waiting-for-drawer'
                ? { ...current, placement: 'standalone' }
                : null
            )
          }
        }}
      >
        <SheetContent
          side={drawerSide}
          className={sideDrawerContentClassName(
            isEditing ? 'sm:max-w-[min(96vw,1800px)]' : 'sm:max-w-7xl'
          )}
        >
          <SheetHeader className={sideDrawerHeaderClassName('pr-12 sm:pr-14')}>
            <div className='flex flex-col gap-2'>
              <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                <div className='flex min-w-0 items-center gap-2 sm:gap-3'>
                  <SheetTitle className='flex shrink-0 items-center gap-2 sm:gap-3'>
                    <IconBadge tone='info' size='title'>
                      <Server className='size-5' />
                    </IconBadge>
                    <span>
                      {isEditing ? t('Edit Channel') : t('Create Channel')}
                    </span>
                  </SheetTitle>
                  {(!showProviderPicker || providerTarget) && (
                    <Button
                      ref={providerControlRef}
                      type='button'
                      variant='outline'
                      aria-label={
                        showProviderPicker
                          ? t('Back to configuration')
                          : t('Change provider')
                      }
                      aria-description={providerLabel}
                      title={providerLabel}
                      className='min-w-0 shrink gap-2 sm:max-w-md'
                      disabled={
                        isSubmitting ||
                        (!showProviderPicker &&
                          (!canEditSensitive ||
                            (isEditing && !channelData?.data)))
                      }
                      onClick={() => setChoosingProvider(!showProviderPicker)}
                    >
                      {showProviderPicker ? (
                        <>
                          <ArrowLeft className='size-4' aria-hidden='true' />
                          <span className='shrink-0 sm:hidden'>
                            {t('Back')}
                          </span>
                          <span className='hidden shrink-0 sm:inline'>
                            {t('Back to configuration')}
                          </span>
                        </>
                      ) : (
                        <ChannelTypeLogo
                          type={currentType}
                          plugin={boundTaskPlugin}
                          size={18}
                        />
                      )}
                      <span className='min-w-0 truncate'>{providerLabel}</span>
                      {!showProviderPicker && (
                        <>
                          <span className='hidden shrink-0 sm:inline'>
                            {t('Change provider')}
                          </span>
                          <ChevronDown className='size-4' aria-hidden='true' />
                        </>
                      )}
                    </Button>
                  )}
                </div>
                {!isEditing && !showProviderPicker && (
                  <Button
                    type='button'
                    variant='outline'
                    size='sm'
                    className='shrink-0'
                    onClick={pasteConnectionInfoFromClipboard}
                  >
                    <ClipboardPaste className='size-4' />
                    <span>{t('Paste Connection Info')}</span>
                  </Button>
                )}
              </div>
              <div className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                <div className='flex min-w-0 flex-wrap items-center gap-2 sm:flex-1'>
                  {isEditing && channelData?.data && (
                    <Badge variant='secondary' className='shrink-0'>
                      {t(
                        CHANNEL_STATUS_LABELS[
                          currentStatus as keyof typeof CHANNEL_STATUS_LABELS
                        ] || 'Unknown'
                      )}
                    </Badge>
                  )}
                  <SheetDescription
                    className={cn(
                      showProviderPicker && providerTarget && 'truncate'
                    )}
                    title={
                      showProviderPicker && providerTarget
                        ? description
                        : undefined
                    }
                  >
                    {description}
                  </SheetDescription>
                </div>
                {viewportWide &&
                  !showProviderPicker &&
                  !channelError &&
                  !isChannelDetailLoading && (
                    <ChannelQuickOptions
                      form={form}
                      layout='inline'
                      channelType={currentType}
                      modelFetchable={modelFetchable}
                      responsesWebsocket={responsesWebsocketSupported}
                      sensitiveLocked={sensitiveLocked}
                      disabled={isSubmitting}
                      className='sm:justify-end'
                      confirmEnablePassthrough={confirmEnablePassthrough}
                    />
                  )}
              </div>
            </div>
          </SheetHeader>

          {showProviderPicker && (
            <ChannelProviderPicker
              isCreating={!isEditing}
              plugins={taskPluginOptionsQuery.data ?? []}
              currentProvider={providerTarget}
              canBindPlugin={canBindTaskPlugin}
              loading={taskPluginOptionsQuery.isLoading}
              failed={taskPluginOptionsQuery.isError}
              disabled={isSubmitting || !canEditSensitive}
              onRetry={() => {
                void taskPluginOptionsQuery.refetch()
              }}
              onSelect={selectProvider}
            />
          )}

          {sensitiveLocked && (
            <Alert className='border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-500/40 dark:bg-amber-500/10 dark:text-amber-50'>
              <AlertDescription>
                {t(
                  'Sensitive channel settings are read-only for your account.'
                )}{' '}
                {t(
                  'You can still edit non-sensitive operations fields such as models, groups, priority, and weight.'
                )}
              </AlertDescription>
            </Alert>
          )}

          {!isEditing && !showProviderPicker && clipboardConnectionInfo && (
            <Alert>
              <AlertDescription className='flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between'>
                <span>{t('Connection info detected in clipboard')}</span>
                <span className='flex shrink-0 gap-2'>
                  <Button
                    type='button'
                    size='sm'
                    onClick={() => applyConnectionInfo(clipboardConnectionInfo)}
                  >
                    {t('Fill in')}
                  </Button>
                  <Button
                    type='button'
                    variant='ghost'
                    size='sm'
                    onClick={() => setClipboardConnectionInfo(null)}
                  >
                    {t('Ignore')}
                  </Button>
                </span>
              </AlertDescription>
            </Alert>
          )}

          <Form {...form}>
            <form
              id='channel-form'
              ref={channelFormRef}
              onSubmit={form.handleSubmit(onSubmit, onInvalid)}
              className={sideDrawerFormClassName(
                cn(
                  'gap-5',
                  (!isEditing ||
                    (!isChannelDetailLoading && channelData?.data)) &&
                    'overflow-hidden',
                  showProviderPicker && 'hidden'
                )
              )}
              hidden={showProviderPicker}
            >
              {formContent}
            </form>
          </Form>

          <SheetFooter className={sideDrawerFooterClassName()}>
            {showProviderPicker && providerTarget ? (
              <Button
                type='button'
                variant='outline'
                disabled={isSubmitting}
                onClick={() => setChoosingProvider(false)}
              >
                {t('Cancel')}
              </Button>
            ) : (
              <SheetClose
                render={<Button variant='outline' disabled={isSubmitting} />}
              >
                {t('Cancel')}
              </SheetClose>
            )}
            {!showProviderPicker && (
              <Button
                form='channel-form'
                type='submit'
                disabled={
                  isSubmitting ||
                  (!isEditing && !canEditSensitive) ||
                  (isEditing && !channelData?.data)
                }
              >
                {isSubmitting && (
                  <Loader2 className='mr-2 h-4 w-4 animate-spin' />
                )}
                {submitLabel}
              </Button>
            )}
          </SheetFooter>
          <SecureVerificationDialog {...verification.dialogProps} />
          {loginRequest?.placement === 'drawer' && open && loginDialog}
          {redirectPanelActive && redirectPanelPlacement && (
            <ModelRedirectPanel
              defaultPosition={{
                x: redirectPanelPlacement.x,
                y: redirectPanelPlacement.y,
              }}
              width={redirectPanelPlacement.width}
              onClose={closeRedirectPanel}
              mappingCount={mappingCount}
              mappingValue={formValues.model_mapping || ''}
              onMappingChange={handlePanelMappingChange}
              onMappingCommit={handlePanelMappingCommit}
              onBatchAdd={() =>
                setBatchMapping({
                  source: batchMappingSource,
                })
              }
              syncModels={redirectSyncModels}
              onSyncModelsChange={setRedirectSyncModels}
              sourceModelOptions={modelOptions.map((option) => option.value)}
              targetModelOptions={[
                ...new Set([
                  ...upstreamModelList,
                  ...modelOptions.map((option) => option.value),
                ]),
              ]}
              draftRequest={mappingDraftRequest}
              onDraftRequestHandled={() => setMappingDraftRequest(null)}
              disabled={isSubmitting}
            />
          )}
        </SheetContent>
      </Sheet>

      {open && modelConfiguration && (
        <ConfigureModelsDialog
          open
          models={currentModelsArray}
          plugins={pluginExtensions}
          initialPluginKey={modelConfiguration.pluginKey}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setModelConfiguration(null)
          }}
          onApply={handleModelsChange}
          onRedirect={(model) => requestMappingDraft(model, '')}
        />
      )}

      {open && batchMapping && (
        <ModelMappingBatchDialog
          open
          upstreamModels={upstreamModelList}
          channelModels={currentModelsArray}
          initialSource={batchMapping.source}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setBatchMapping(null)
          }}
          onApply={handleBatchMappingApply}
        />
      )}

      {paramOverrideEditorOpen && !sensitiveLocked && (
        <ParamOverrideEditorDialog
          open={paramOverrideEditorOpen}
          value={formValues.param_override || ''}
          onOpenChange={setParamOverrideEditorOpen}
          onSave={(nextValue) => {
            form.setValue('param_override', nextValue, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }}
        />
      )}

      {advancedCustomEditorOpen && !sensitiveLocked && (
        <AdvancedCustomEditorDialog
          open={advancedCustomEditorOpen}
          value={formValues.advanced_custom || ''}
          onOpenChange={setAdvancedCustomEditorOpen}
          onSave={(nextValue) => {
            form.setValue('advanced_custom', nextValue, {
              shouldDirty: true,
              shouldValidate: true,
            })
          }}
        />
      )}

      {/* Disabled Models Dialog */}
      <ChannelDisabledModelsDialog
        open={disabledModelsDialogOpen}
        onOpenChange={setDisabledModelsDialogOpen}
        channel={channelData?.data ?? null}
        onChanged={async () => {
          await queryClient.invalidateQueries({
            queryKey: channelsQueryKeys.detail(channelId || 0),
          })
          await queryClient.invalidateQueries({
            queryKey: channelsQueryKeys.lists(),
          })
        }}
      />

      {/* Missing Models Confirmation Dialog */}
      <MissingModelsConfirmationDialog
        open={missingModelsDialogOpen}
        missingModels={missingModelsList}
        onConfirm={handleMissingModelsAction}
        onOpenChange={(v) => {
          if (!v) handleMissingModelsAction('cancel')
        }}
      />

      <StatusCodeRiskDialog
        open={statusCodeRiskOpen}
        onOpenChange={(v) => {
          if (!v) handleStatusCodeRiskAction(false)
        }}
        detailItems={statusCodeRiskDetailItems}
        onConfirm={() => handleStatusCodeRiskAction(true)}
      />
      <PassthroughWarningDialog
        channelType={currentType}
        open={passthroughWarningKind !== null}
        kind={passthroughWarningKind}
        onOpenChange={(v) => {
          if (!v) handlePassthroughWarningAction(false)
        }}
        handleConfirm={() => handlePassthroughWarningAction(true)}
      />

      {loginRequest?.placement === 'standalone' && loginDialog}
    </>
  )
}
