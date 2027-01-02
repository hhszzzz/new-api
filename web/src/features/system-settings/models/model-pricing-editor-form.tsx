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
import { AlertTriangle, Save } from 'lucide-react'
import type { ReactNode } from 'react'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Field,
  FieldDescription,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field'
import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { InputGroup, InputGroupAddon } from '@/components/ui/input-group'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { PricingAmountInput } from '@/features/model-pricing/pricing-amount-input'
import { PricingConversionDialog } from '@/features/model-pricing/pricing-conversion-dialog'
import { PricingCurrencySelector } from '@/features/model-pricing/pricing-currency-selector'
import { combineBillingExpr } from '@/features/pricing/lib/billing-expr'
import { cn } from '@/lib/utils'

import { hasValue, laneConfigs } from './model-pricing-core'
import { PriceInput, PriceLane } from './model-pricing-inputs'
import { TaskPluginPricingEditor } from './task-plugin-pricing-editor'
import type { useModelPricingEditor } from './use-model-pricing-editor'

type ModelPricingEditorFormProps = {
  state: ReturnType<typeof useModelPricingEditor>
  className?: string
  embedded?: boolean
  scrollHeader?: ReactNode
  onSave?: () => void | Promise<void>
  isSaving?: boolean
}

export function ModelPricingEditorForm(props: ModelPricingEditorFormProps) {
  const { state } = props
  const {
    t,
    promptPriceId,
    formElementRef,
    currency,
    siteCurrency,
    pricingMode,
    scoped,
    pricingEntry,
    hasModelPrice,
    showLegacy,
    setShowLegacy,
    needsOrdinaryRate,
    configuringOrdinary,
    promptPrice,
    lanePrices,
    laneEnabled,
    billingExpr,
    modelMultiplier,
    conversionReason,
    wasConverted,
    conversion,
    conversionPreview,
    requestRuleExpr,
    pluginExpressions,
    setPluginExpressions,
    pluginMultipliers,
    setPluginMultipliers,
    pluginVariants,
    editorReloadToken,
    isEditMode,
    form,
    watchedValues,
    effectivePreview,
    pricePreview,
    taskUsageSchema,
    usesTaskPricing,
    resolvedBillingExpr,
    handlePromptPriceChange,
    handleLanePriceChange,
    handleLaneToggle,
    handleModeChange,
    previewRows,
    warnings,
    convertPricing,
    applyConversion,
    cancelConversion,
    configureOrdinaryPricing,
    expressionEditor,
  } = state
  const { className, embedded = false, scrollHeader, onSave, isSaving } = props
  const showActions = Boolean(onSave)

  return (
    <div
      className={cn(
        'bg-background flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden rounded-xl border',
        className
      )}
    >
      {!embedded && (
        <div className='border-b p-4'>
          <div className='flex flex-wrap items-start justify-between gap-3'>
            <div className='min-w-0'>
              <h3 className='truncate text-base font-medium'>
                {isEditMode ? t('Edit model pricing') : t('Add model pricing')}
              </h3>
            </div>
          </div>
        </div>
      )}

      <Form {...form}>
        <form
          ref={formElementRef}
          onSubmit={(event) => event.preventDefault()}
          className='flex min-h-0 flex-1 flex-col'
          autoComplete='off'
        >
          <div
            role='region'
            aria-label={
              isEditMode ? t('Edit model pricing') : t('Add model pricing')
            }
            className='@container/pricing-editor min-h-0 flex-1 overflow-y-auto overscroll-contain p-4 pb-6'
          >
            {scrollHeader && (
              <div className='mb-4 space-y-3'>{scrollHeader}</div>
            )}
            <div
              className={cn(
                'grid min-w-0 items-start gap-4',
                !scoped &&
                  '@min-[960px]/pricing-editor:grid-cols-[minmax(0,1fr)_260px]'
              )}
            >
              <FieldGroup className='min-w-0'>
                {warnings.length > 0 && (
                  <Alert variant='destructive'>
                    <AlertTriangle data-icon='inline-start' />
                    <AlertDescription>
                      <div className='flex flex-col gap-1'>
                        {warnings.map((warning) => (
                          <span key={warning}>{warning}</span>
                        ))}
                      </div>
                    </AlertDescription>
                  </Alert>
                )}

                {scoped && isEditMode && !embedded && (
                  <span className='text-sm font-medium break-all'>
                    {watchedValues.name}
                  </span>
                )}
                {!embedded && (!scoped || !isEditMode) && (
                  <FormField
                    control={form.control}
                    name='name'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('Model name')}</FormLabel>
                        <FormControl>
                          <Input
                            placeholder={t('gpt-4')}
                            {...field}
                            disabled={isEditMode}
                          />
                        </FormControl>
                        <FormDescription>
                          {t(
                            'The exact model identifier as used in API requests.'
                          )}
                        </FormDescription>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                )}

                <PricingCurrencySelector siteCurrency={siteCurrency} />

                {scoped &&
                  pricePreview.isError &&
                  pricePreview.data === undefined && (
                    <Alert variant='destructive'>
                      <AlertDescription>
                        {t('Failed to load model pricing')}
                      </AlertDescription>
                    </Alert>
                  )}
                {needsOrdinaryRate && pricingMode === 'tiered_expr' && (
                  <Alert>
                    <AlertDescription>
                      {t(
                        'Enter an ordinary price before saving. The existing task prices will be kept.'
                      )}
                    </AlertDescription>
                  </Alert>
                )}

                <TaskPluginPricingEditor
                  key={`${editorReloadToken}:${watchedValues.name}`}
                  variants={pluginVariants ?? []}
                  expressions={pluginExpressions}
                  onChange={setPluginExpressions}
                  multipliers={pluginMultipliers}
                  onMultiplierChange={setPluginMultipliers}
                  modelName={watchedValues.name}
                  ordinaryChannelIds={pricingEntry?.ordinary_channel_ids}
                  ordinaryPriced={
                    effectivePreview?.ordinaryPriced ??
                    pricingEntry?.ordinary_priced
                  }
                  draftVariants={effectivePreview?.variants}
                  configuringOrdinary={configuringOrdinary}
                  hasModelPrice={hasModelPrice}
                  modelExpression={
                    scoped && !hasModelPrice
                      ? ''
                      : combineBillingExpr(
                          resolvedBillingExpr,
                          requestRuleExpr
                        )
                  }
                  modelMultiplier={modelMultiplier}
                  modelBillingMode={
                    pricingMode === 'tiered_expr' ? 'tiered_expr' : 'ratio'
                  }
                  perCallPrice={pricingMode === 'per-request'}
                  currency={currency}
                  ordinaryPricing={!usesTaskPricing}
                  onConfigureOrdinaryPricing={configureOrdinaryPricing}
                >
                  <Tabs
                    key={editorReloadToken}
                    value={pricingMode}
                    onValueChange={handleModeChange}
                    className='gap-4'
                  >
                    {(pricingEntry?.ordinary_channel_ids === undefined ||
                      pricingMode !== 'tiered_expr' ||
                      showLegacy) && (
                      <TabsList className='w-full flex-wrap group-data-horizontal/tabs:h-auto'>
                        <TabsTrigger value='tiered_expr'>
                          {t('Expression')}
                        </TabsTrigger>
                        <TabsTrigger value='per-token'>
                          {t('Per-token (deprecated)')}
                        </TabsTrigger>
                        <TabsTrigger value='per-request'>
                          {t('Per-request (deprecated)')}
                        </TabsTrigger>
                      </TabsList>
                    )}

                    {pricingMode !== 'tiered_expr' && (
                      <Alert className='border-amber-500/40 bg-amber-500/10 p-4 text-amber-900 dark:text-amber-100'>
                        <AlertTriangle aria-hidden='true' className='size-5' />
                        <AlertDescription className='space-y-3 text-sm text-inherit'>
                          <p className='font-medium'>
                            {t(
                              'Legacy pricing is deprecated. Convert the current prices to an expression draft, then save to apply it.'
                            )}
                          </p>
                          <Button
                            type='button'
                            className='w-full sm:w-auto'
                            disabled={
                              conversion.isPending ||
                              Boolean(billingExpr.trim())
                            }
                            onClick={() => void convertPricing()}
                          >
                            {conversion.isPending
                              ? t('Preparing conversion...')
                              : t('Convert to expression')}
                          </Button>
                          {billingExpr.trim() && (
                            <p>
                              {t(
                                'An expression draft already exists. Open the Expression tab to keep editing it.'
                              )}
                            </p>
                          )}
                          {conversionReason && (
                            <p role='status'>{t(conversionReason)}</p>
                          )}
                        </AlertDescription>
                      </Alert>
                    )}
                    {(pricingMode !== 'tiered_expr' || wasConverted) && (
                      <p className='text-muted-foreground text-xs'>
                        {t(
                          'After conversion, expression reservation and rounding rules apply. Effective unit prices are preserved; individual rounded charges may differ.'
                        )}
                      </p>
                    )}

                    <TabsContent
                      value='per-token'
                      className='@container/pricing-fields min-w-0 pt-0'
                    >
                      {taskUsageSchema &&
                        Object.keys(taskUsageSchema).length > 0 && (
                          <Alert className='mb-4'>
                            <AlertDescription className='flex flex-col gap-3 text-xs'>
                              <p>
                                {t(
                                  'This is a task model billed by usage (e.g. seconds, resolution). Prices entered here act as a per-call base rate, not per-token prices.'
                                )}
                              </p>
                              <p>
                                {t(
                                  'Tip: after configuring one model, select others in the table and use bulk copy.'
                                )}
                              </p>
                              <Button
                                type='button'
                                variant='outline'
                                size='sm'
                                className='w-fit'
                                onClick={() => handleModeChange('tiered_expr')}
                              >
                                {t('Configure task pricing')}
                              </Button>
                            </AlertDescription>
                          </Alert>
                        )}
                      <p className='text-muted-foreground mb-3 text-xs'>
                        {embedded && (
                          <>
                            {t('{{currency}} price per 1M tokens.', {
                              currency: currency.label,
                            })}{' '}
                          </>
                        )}
                        {t(
                          'Unset legacy prices use the billing engine defaults.'
                        )}
                      </p>
                      <div
                        className={cn(
                          'grid min-w-0 gap-3',
                          embedded && '@min-[560px]/pricing-fields:grid-cols-2'
                        )}
                      >
                        <Field
                          className={cn(
                            'min-w-0',
                            embedded && 'rounded-lg border p-3'
                          )}
                        >
                          <FieldLabel htmlFor={promptPriceId}>
                            {t('Input price')}
                          </FieldLabel>
                          <FieldDescription
                            id={`${promptPriceId}-description`}
                            className={embedded ? 'text-xs' : undefined}
                          >
                            {t('{{currency}} price per 1M input tokens.', {
                              currency: currency.label,
                            })}
                          </FieldDescription>
                          <PriceInput
                            currency={currency}
                            id={promptPriceId}
                            aria-describedby={`${promptPriceId}-description`}
                            value={promptPrice}
                            placeholder='3'
                            onChange={handlePromptPriceChange}
                          />
                        </Field>

                        {laneConfigs.map((lane) => {
                          const disabled =
                            lane.key === 'audioOutput' &&
                            (!laneEnabled.audioInput ||
                              !hasValue(lanePrices.audioInput))
                          return (
                            <PriceLane
                              currency={currency}
                              key={lane.key}
                              compact={embedded}
                              title={t(lane.titleKey)}
                              description={t(lane.descriptionKey)}
                              placeholder={lane.placeholder}
                              value={lanePrices[lane.key]}
                              enabled={laneEnabled[lane.key]}
                              disabled={disabled}
                              disabledReason={
                                disabled
                                  ? t(
                                      'Audio output price requires an audio input price.'
                                    )
                                  : undefined
                              }
                              onEnabledChange={(checked) =>
                                handleLaneToggle(lane.key, checked)
                              }
                              onChange={(value) =>
                                handleLanePriceChange(lane.key, value)
                              }
                            />
                          )
                        })}
                      </div>
                    </TabsContent>

                    <TabsContent value='per-request' className='pt-0'>
                      <FieldGroup className='gap-5'>
                        <FormField
                          control={form.control}
                          name='price'
                          render={({ field }) => (
                            <FormItem className='contents'>
                              <Field>
                                <FormLabel>{t('Fixed price')}</FormLabel>
                                <InputGroup className='has-[[data-pricing-error]]:h-auto has-[[data-pricing-error]]:flex-wrap'>
                                  <InputGroupAddon>
                                    {currency.symbol}
                                  </InputGroupAddon>
                                  <FormControl>
                                    <PricingAmountInput
                                      {...field}
                                      value={field.value ?? ''}
                                      currency={currency}
                                      grouped
                                      placeholder='0.01'
                                      onChange={field.onChange}
                                    />
                                  </FormControl>
                                  <InputGroupAddon align='inline-end'>
                                    {t('per request')}
                                  </InputGroupAddon>
                                </InputGroup>
                                <FormDescription>
                                  {t(
                                    'Cost in {{currency}} per request, regardless of tokens used.',
                                    { currency: currency.label }
                                  )}
                                </FormDescription>
                                <FormMessage />
                              </Field>
                            </FormItem>
                          )}
                        />
                      </FieldGroup>
                    </TabsContent>

                    <TabsContent value='tiered_expr' className='pt-0'>
                      <FieldGroup className='gap-5'>
                        {expressionEditor}
                      </FieldGroup>
                    </TabsContent>
                  </Tabs>
                  {pricingEntry?.ordinary_channel_ids !== undefined &&
                    pricingMode === 'tiered_expr' &&
                    !usesTaskPricing && (
                      <Button
                        type='button'
                        variant='ghost'
                        size='sm'
                        aria-expanded={showLegacy}
                        onClick={() => setShowLegacy(!showLegacy)}
                      >
                        {t('Legacy pricing modes')}
                      </Button>
                    )}
                </TaskPluginPricingEditor>
              </FieldGroup>

              {!scoped && (
                <aside
                  aria-label={t('Preview')}
                  className='bg-muted/20 min-w-0 rounded-lg border @min-[960px]/pricing-editor:sticky @min-[960px]/pricing-editor:top-0'
                >
                <div className='border-b px-3 py-2'>
                  <div className='text-sm font-medium'>
                    {!usesTaskPricing && pluginVariants?.length ? (
                      <>{t('Default price')} · </>
                    ) : null}
                    {t('Preview')}
                  </div>
                </div>
                <div className='divide-y'>
                  {pricingMode === 'per-token' && !effectivePreview && (
                    <p
                      className='text-muted-foreground px-3 py-2 text-xs'
                      role='status'
                    >
                      {pricePreview.isError
                        ? t('Failed to load model pricing')
                        : t('Loading...')}
                    </p>
                  )}
                  {(pricingMode !== 'per-token' || effectivePreview) &&
                    previewRows.map((row) => (
                      <div key={row.key} className='grid gap-1 px-3 py-2.5'>
                        <span className='text-muted-foreground text-xs'>
                          {row.label}
                        </span>
                        <span
                          className={cn(
                            'min-w-0 text-sm',
                            row.multiline
                              ? 'font-mono text-xs leading-5 break-words whitespace-pre-wrap'
                              : 'truncate'
                          )}
                        >
                          {row.value}
                        </span>
                      </div>
                    ))}
                </div>
                </aside>
              )}
            </div>
          </div>
          {showActions && (
            <div className='bg-background/95 supports-[backdrop-filter]:bg-background/80 shrink-0 border-t p-3 backdrop-blur'>
              <div className='flex flex-col-reverse gap-2 sm:flex-row sm:justify-end'>
                {onSave && (
                  <Button
                    type='button'
                    onClick={onSave}
                    disabled={
                      isSaving ||
                      (needsOrdinaryRate && pricingMode === 'tiered_expr')
                    }
                    className='w-full sm:w-auto'
                  >
                    <Save data-icon='inline-start' />
                    {isSaving ? t('Saving...') : t('Save model prices')}
                  </Button>
                )}
              </div>
            </div>
          )}
        </form>
      </Form>
      {conversionPreview && (
        <PricingConversionDialog
          preview={conversionPreview}
          currency={currency}
          onCancel={cancelConversion}
          onConfirm={applyConversion}
        />
      )}
    </div>
  )
}
