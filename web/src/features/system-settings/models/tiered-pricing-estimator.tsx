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

import { useId, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  formatPricingAmount,
  type PricingCurrency,
} from '@/features/model-pricing/currency'
import { useBillingTime } from '@/features/pricing/hooks/use-billing-time'
import {
  BILLING_EXTRA_VARS,
  localizedTierLabel,
} from '@/features/pricing/lib/billing-expr'
import { compileBillingExpression } from '@/features/pricing/lib/billing-expression/parser'
import {
  CACHE_PRICING_MODES,
  getCachePriceLabels,
  getCachePricingMode,
} from '@/features/pricing/lib/cache-pricing'
import {
  evalExprLocally,
  buildEstimatorTokens,
  type ExtraTokenValues,
} from '@/features/pricing/lib/tier-expr'
import { cn } from '@/lib/utils'

import { DraftNumberInput } from './draft-number-input'
import { RequestSimulation } from './request-simulation'

type EstimatorProps = {
  modelName?: string
  currency: PricingCurrency
  effectiveExpr: string
  fullExpr: string
  modelMultiplier: number
}

export function CostEstimator({
  modelName,
  effectiveExpr,
  fullExpr,
  modelMultiplier,
  currency,
}: EstimatorProps) {
  const { t } = useTranslation()
  const inputId = useId()
  const outputId = useId()
  const lengthId = useId()
  const [lengthOverride, setLengthOverride] = useState('')
  const billingTime = useBillingTime(effectiveExpr)
  const [promptTokens, setPromptTokens] = useState(0)
  const [completionTokens, setCompletionTokens] = useState(0)
  const [extras, setExtras] = useState<ExtraTokenValues>({
    cacheReadTokens: 0,
    cacheCreateTokens: 0,
    cacheCreate1hTokens: 0,
    cacheCreate12hTokens: 0,
    imageTokens: 0,
    imageCacheTokens: 0,
    imageOutputTokens: 0,
    audioInputTokens: 0,
    audioOutputTokens: 0,
  })

  const compiled = useMemo(
    () => compileBillingExpression(effectiveExpr),
    [effectiveExpr]
  )
  const usedVariables: ReadonlySet<string> =
    compiled.status === 'ready' ? compiled.variables : new Set()
  const usesExtras = BILLING_EXTRA_VARS.some((variable) =>
    usedVariables.has(variable.key)
  )
  const cacheMode = getCachePricingMode(usedVariables, modelName)
  const activeExtras = useMemo(() => {
    const values = { ...extras }
    for (const variable of BILLING_EXTRA_VARS) {
      if (
        variable.field &&
        (!usesExtras ||
          (CACHE_PRICING_MODES.custom.variables.includes(variable.key) &&
            !CACHE_PRICING_MODES[cacheMode].variables.includes(variable.key)))
      ) {
        values[
          variable.field.replace('Price', 'Tokens') as keyof ExtraTokenValues
        ] = 0
      }
    }
    return values
  }, [extras, cacheMode, usesExtras])

  const tokens = useMemo(() => {
    const values = buildEstimatorTokens(
      promptTokens,
      completionTokens,
      activeExtras,
      effectiveExpr
    )
    if (lengthOverride.trim()) values.len = Number(lengthOverride)
    return values
  }, [
    promptTokens,
    completionTokens,
    activeExtras,
    lengthOverride,
    effectiveExpr,
  ])

  const result = useMemo(
    () =>
      evalExprLocally(
        effectiveExpr,
        promptTokens,
        completionTokens,
        activeExtras,
        {
          tokens,
          now: billingTime === undefined ? undefined : new Date(billingTime),
        }
      ),
    [
      effectiveExpr,
      promptTokens,
      completionTokens,
      activeExtras,
      tokens,
      billingTime,
    ]
  )

  if (result.error === 'task usage') {
    return (
      <Alert>
        <AlertDescription>
          {t(
            "Task usage data is required to estimate this expression. Check the model's task plugin configuration."
          )}
        </AlertDescription>
      </Alert>
    )
  }

  return (
    <div
      role='group'
      aria-label={t('Token estimator')}
      className='bg-muted/30 space-y-3 rounded-md border p-3'
    >
      <div className='space-y-1'>
        <h4 className='text-sm font-medium'>{t('Token estimator')}</h4>
        <p className='text-muted-foreground text-xs'>
          {t(
            'Enter token counts to preview the estimated cost (excluding group multipliers).'
          )}
        </p>
      </div>
      <div className='grid grid-cols-2 gap-3'>
        <div className='space-y-1'>
          <Label htmlFor={inputId} className='text-xs'>
            {t('Input tokens')}
          </Label>
          <DraftNumberInput
            id={inputId}
            min={0}
            value={promptTokens}
            onValueChange={setPromptTokens}
          />
        </div>
        <div className='space-y-1'>
          <Label htmlFor={outputId} className='text-xs'>
            {t('Output tokens')}
          </Label>
          <DraftNumberInput
            id={outputId}
            min={0}
            value={completionTokens}
            onValueChange={setCompletionTokens}
          />
        </div>
      </div>
      <Field>
        <FieldLabel htmlFor={lengthId}>
          {t('Full input length override')}
        </FieldLabel>
        <Input
          id={lengthId}
          type='number'
          min={0}
          value={lengthOverride}
          onChange={(event) => setLengthOverride(event.target.value)}
          placeholder={t('Use the existing token total')}
        />
      </Field>
      {usesExtras && (
        <div className='grid grid-cols-2 gap-3'>
          {BILLING_EXTRA_VARS.map((variable) => {
            // BILLING_EXTRA_VARS only contains pricing variables; they are
            // guaranteed to have a non-null `field` (the `len` condition-only
            // variable is filtered out). Narrow the type here for safety.
            if (!variable.field) return null
            if (
              CACHE_PRICING_MODES.custom.variables.includes(variable.key) &&
              !CACHE_PRICING_MODES[cacheMode].variables.includes(variable.key)
            ) {
              return null
            }
            const stateKey = variable.field.replace(
              'Price',
              'Tokens'
            ) as keyof ExtraTokenValues
            return (
              <div key={variable.key} className='space-y-1'>
                <Label
                  htmlFor={`${inputId}-${variable.key}`}
                  className='text-xs'
                >
                  {t(getCachePriceLabels(variable, cacheMode).shortLabel)}
                </Label>
                <DraftNumberInput
                  id={`${inputId}-${variable.key}`}
                  min={0}
                  value={extras[stateKey]}
                  onValueChange={(value) =>
                    setExtras((prev) => ({
                      ...prev,
                      [stateKey]: value,
                    }))
                  }
                />
              </div>
            )
          })}
        </div>
      )}
      <div
        className={cn(
          'rounded-md border p-3 text-sm',
          result.error
            ? 'border-destructive/50 bg-destructive/10 text-destructive'
            : 'border-primary/50 bg-primary/10'
        )}
      >
        {result.error ? (
          <span>
            {t('Expression error')}: {result.error}
          </span>
        ) : (
          <div className='flex items-center gap-2'>
            <span className='font-medium'>
              {t('Estimated cost')}:{' '}
              {formatPricingAmount(
                (result.cost * modelMultiplier) / 1_000_000,
                currency
              )}
              {result.billingUnit === 'request' && `/${t('request')}`}
            </span>
            {result.matchedTier && (
              <Badge variant='outline' className='text-xs'>
                {t('Hit tier')}: {localizedTierLabel(result.matchedTier, t)}
              </Badge>
            )}
          </div>
        )}
      </div>
      <RequestSimulation
        expression={fullExpr}
        tokens={tokens}
        currency={currency}
        mode='token'
      />
    </div>
  )
}

// ---------------------------------------------------------------------------
// LLM prompt helper
// ---------------------------------------------------------------------------
