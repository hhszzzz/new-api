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
import type { TFunction } from 'i18next'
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
  Settings2,
  Headphones,
  Monitor,
  Cloud,
  ShieldCheck,
  UserCog,
  Info,
  LogIn,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Dialog } from '@/components/dialog'
import { StatusBadge, type StatusBadgeProps } from '@/components/status-badge'
import { Label } from '@/components/ui/label'
import { DynamicPricingBreakdown } from '@/features/pricing/components/dynamic-pricing-breakdown'
import { usePricingData } from '@/features/pricing/hooks/use-pricing-data'
import { pluginUsageSchema } from '@/features/pricing/lib/plugin-pricing'
import { PolicyDecisionRecord } from '@/features/system-settings/request-policies/decision-record'
import { formatTokens } from '@/lib/format'
import { cn } from '@/lib/utils'

import { AuditDetailFields } from '../../audit/components/audit-detail-fields'
import type { UsageLog } from '../../data/schema'
import {
  parseLogOther,
  decodeBillingExprB64,
  getParamOverrideActionLabel,
  parseAuditLine,
  isViolationFeeLog,
  resolveLogTimingMetrics,
  getReasoningEffortVariant,
  getReasoningEffortAutoPolicyLabel,
  getReasoningEffortAutoSkipLabel,
  renderAuditContent,
  hasAnyCacheTokens,
} from '../../lib/format'
import { buildQuotaAuditOperation } from '../../lib/quota-audit-operation'
import { getLogTypeConfig, isTimingLogType } from '../../lib/utils'
import { USAGE_BILLING_PATH, type LogOtherData } from '../../types'
import { ResponseModelDetails } from '../model-badge'
import { RequestPluginRecord } from '../request-plugin-record'
import { BillingBreakdown, TokenBreakdown } from './billing-details-panels'
import {
  CollapsibleDetailSection,
  DetailRow,
  DetailSection,
} from './log-detail-layout'
import { PluginExecutionDiagnosticsPanel } from './plugin-execution-diagnostics-panel'
import { ProtocolConversionDetails } from './protocol-conversion-details'
import { RequestMetadataPanel } from './request-metadata-panel'
import { SubscriptionBillingPanel } from './subscription-billing-panel'

// Maps a channel-update changed-field token (as recorded by the backend audit)
// to its i18n label key for display in the audit details.
const CHANNEL_FIELD_LABELS: Record<string, string> = {
  status: 'Status',
  models: 'Models',
  group: 'Group',
  type: 'Type',
  base_url: 'Base URL',
  key: 'Key',
}

function getUsageBillingPathLabel(
  t: TFunction,
  adminInfo: LogOtherData['admin_info']
): string {
  switch (adminInfo?.usage_billing_path) {
    case USAGE_BILLING_PATH.LOCAL:
      return t('Local Billing')
    case USAGE_BILLING_PATH.OPENAI:
      return t('Upstream Response (billing-usage-openai)')
    case USAGE_BILLING_PATH.OPENAI_ESTIMATED:
      return t('Upstream Response (billing-usage-openai-estimated)')
    case USAGE_BILLING_PATH.ANTHROPIC:
      return t('Upstream Response (billing-usage-anthropic)')
    case USAGE_BILLING_PATH.ANTHROPIC_ESTIMATED:
      return t('Upstream Response (billing-usage-anthropic-estimated)')
    case USAGE_BILLING_PATH.GEMINI:
      return t('Upstream Response (billing-usage-gemini)')
    case USAGE_BILLING_PATH.GEMINI_ESTIMATED:
      return t('Upstream Response (billing-usage-gemini-estimated)')
    case USAGE_BILLING_PATH.UPSTREAM:
      return t('Upstream Response')
    default:
      return adminInfo?.local_count_tokens
        ? t('Local Billing')
        : t('Upstream Response')
  }
}

function isUsageBillingPathLocal(
  adminInfo: LogOtherData['admin_info']
): boolean {
  if (adminInfo?.usage_billing_path) {
    return adminInfo.usage_billing_path === USAGE_BILLING_PATH.LOCAL
  }
  return adminInfo?.local_count_tokens === true
}

interface DetailsDialogProps {
  log: UsageLog
  isAdminView: boolean
  canViewModelRoute: boolean
  isRoot: boolean
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function DetailsDialog(props: DetailsDialogProps) {
  const { t } = useTranslation()
  const other = parseLogOther(props.log.other)
  const diagnostics = other?.diagnostics
  const timing = resolveLogTimingMetrics({
    other,
    useTimeSeconds: props.log.use_time,
    completionTokens: props.log.completion_tokens,
    isStream: props.log.is_stream,
    requestId: props.log.request_id,
  })
  const transport = timing.transport
  let transportLabel = 'HTTP'
  if (transport === 'websocket') {
    transportLabel = 'WebSocket'
  } else if (transport === 'sse') {
    transportLabel = 'SSE'
  }
  const responseModel = props.canViewModelRoute
    ? (other?.admin_info?.response_model ?? other?.response_model)
    : undefined
  const typeConfig = getLogTypeConfig(props.log.type, other)

  const isViolation = isViolationFeeLog(other)
  const isRefund = props.log.type === 6
  const isConsume = props.log.type === 2
  const isTopup = props.log.type === 1
  const isManage = props.log.type === 3
  const isSubscription = other?.billing_source === 'subscription'
  const isTieredBilling =
    isConsume &&
    !isViolation &&
    other?.billing_mode === 'tiered_expr' &&
    Boolean(other.expr_b64)
  const pricingData = usePricingData(props.open && isTieredBilling)
  const billingUsageSchema = pluginUsageSchema(
    pricingData.models.find(
      (model) => model.model_name === props.log.model_name
    ),
    other?.admin_info?.task_plugin?.key
  )
  const hasAudioTokens = other?.ws || other?.audio
  const showTiming = isTimingLogType(props.log.type)
  const diagnosticIp = diagnostics?.ip || props.log.ip
  const showAdminIp =
    Boolean(diagnosticIp) && (showTiming || props.isAdminView || isTopup)
  const adminInfo = other?.admin_info
  const requestHeaderEntries = adminInfo?.request_headers
    ? Object.entries(adminInfo.request_headers)
    : []
  const userAgentHeader = requestHeaderEntries.find(
    ([name]) => name.toLowerCase() === 'user-agent'
  )
  const hiddenRequestHeaders = requestHeaderEntries.filter(
    ([name]) => name.toLowerCase() !== 'user-agent'
  )
  const paramOverrides = props.canViewModelRoute
    ? (adminInfo?.po ?? other?.po)
    : undefined
  const topupAuditFields =
    isTopup && props.isAdminView && adminInfo
      ? ([
          adminInfo.payment_method && {
            label: t('Order Payment Method'),
            value: adminInfo.payment_method,
          },
          adminInfo.callback_payment_method && {
            label: t('Callback Payment Method'),
            value: adminInfo.callback_payment_method,
          },
          adminInfo.caller_ip && {
            label: t('Callback Caller IP'),
            value: adminInfo.caller_ip,
          },
          adminInfo.server_ip && {
            label: t('Server IP'),
            value: adminInfo.server_ip,
          },
          adminInfo.node_name && {
            label: t('Node Name'),
            value: adminInfo.node_name,
          },
          adminInfo.version && {
            label: t('System Version'),
            value: adminInfo.version,
          },
        ].filter(Boolean) as Array<{ label: string; value: string }>)
      : []
  const showLegacyTopupWarning = isTopup && props.isAdminView && !adminInfo
  const showTopupAuditSection =
    isTopup &&
    props.isAdminView &&
    (topupAuditFields.length > 0 || showLegacyTopupWarning)
  const manageOperator = (() => {
    if (!isManage || !props.isAdminView || !adminInfo) return null
    const username = adminInfo.admin_username
    const id = adminInfo.admin_id
    const hasUsername = username != null && String(username).trim() !== ''
    const hasId = id != null && String(id).trim() !== ''
    if (!hasUsername && !hasId) return null
    if (hasUsername && hasId) return `${username} (ID: ${id})`
    if (hasUsername) return String(username)
    return `ID: ${id}`
  })()
  const authMethodLabel = (() => {
    if (!isManage || !props.isAdminView || !adminInfo?.auth_method) return ''
    if (adminInfo.auth_method === 'access_token') return t('Access Token')
    if (adminInfo.auth_method === 'session') return t('Session')
    return String(adminInfo.auth_method)
  })()

  // Top-up, audit, and login logs share the language-independent descriptor.
  const quotaOperation = isTopup
    ? buildQuotaAuditOperation(
        other?.op?.action ?? '',
        other?.op?.params ?? {},
        true,
        t
      )
    : null
  const operationText = renderAuditContent(other, t)
  const details = (isTopup ? operationText : null) ?? props.log.content ?? ''
  const auditRoute =
    isManage && props.isAdminView ? other?.audit_info : undefined
  // Channel update records which fields changed (stable field tokens); render
  // them with their localized labels for admins.
  const changedFieldTokens =
    isManage &&
    props.isAdminView &&
    Array.isArray(other?.op?.params?.changed_fields)
      ? (other.op.params.changed_fields as string[])
      : []
  const changedFieldsText = changedFieldTokens
    .map((field) => t(CHANNEL_FIELD_LABELS[field] ?? field))
    .join(', ')
  const showManageAuditSection =
    isManage &&
    props.isAdminView &&
    (operationText != null || auditRoute != null)

  // Login audit (type=7); visible to the log owner, not admin-only.
  const isLogin = props.log.type === 7
  const loginAuditFields = isLogin
    ? ([
        other?.login_method && {
          label: t('Login Method'),
          value: String(other.login_method),
        },
        props.log.ip && {
          label: t('IP Address'),
          value: props.log.ip,
          highlight: true,
        },
        other?.user_agent && {
          label: t('User Agent'),
          value: String(other.user_agent),
        },
      ].filter(Boolean) as Array<{
        label: string
        value: string
        highlight?: boolean
      }>)
    : []

  const useChannel = adminInfo?.retry_chain ?? other?.admin_info?.use_channel
  const channelChain =
    useChannel && useChannel.length > 0 ? useChannel.join(' → ') : undefined
  const reasoningEffortVariant = getReasoningEffortVariant(
    other?.reasoning_effort
  )
  const autoEffort = other?.reasoning_effort_auto
  const autoEffortApplied = Boolean(autoEffort?.applied)
  const autoEffortFrom = autoEffort?.from?.trim()
  const autoEffortTo = autoEffort?.to?.trim()
  const autoEffortPolicyLabel = getReasoningEffortAutoPolicyLabel(
    autoEffort?.policy
  )
  // A skipped decision keeps the client's tier, so it has no direction to show;
  // surface only the reasons the reader cannot infer, such as stale radar data.
  const autoEffortSkipLabel = autoEffortApplied
    ? undefined
    : getReasoningEffortAutoSkipLabel(autoEffort?.reason)
  const showAutoEffort = autoEffortApplied || Boolean(autoEffortSkipLabel)
  // Show the original tier only when it differs from the chosen one, so the row
  // reads as a direction. The final tier always renders, otherwise the row would
  // name the client's discarded tier and leave the replacement opaque.
  const showAutoEffortFrom =
    autoEffortApplied &&
    Boolean(autoEffortFrom) &&
    autoEffortFrom?.toLowerCase() !==
      (autoEffortTo || other?.reasoning_effort)?.toLowerCase()

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={
        <>
          {t('Log Details')}
          <StatusBadge
            label={t(typeConfig.label)}
            variant={typeConfig.color as StatusBadgeProps['variant']}
            size='sm'
            copyable={false}
          />
        </>
      }
      description={t('View the complete details for this log entry')}
      contentClassName={cn(
        'min-w-0 overflow-hidden',
        'max-sm:max-h-(--dialog-available-height) max-sm:w-[calc(100vw-1.5rem)] max-sm:max-w-[calc(100vw-1.5rem)] max-sm:p-4',
        'sm:max-w-xl'
      )}
      headerClassName='max-sm:gap-1'
      titleClassName='flex items-center gap-2 text-base'
      descriptionClassName='sr-only'
      contentHeight='min(72dvh, 720px)'
      bodyClassName='pr-2 sm:pr-4'
      scrollResetKey={props.log.id}
    >
      <div className='w-full max-w-full min-w-0 space-y-2.5 overflow-x-hidden py-1 sm:space-y-3'>
        {(other?.is_channel_test ||
          (props.log.token_id === 0 && props.log.token_name === 'Model test')) && (
          <p role='note' className='bg-muted rounded-md px-3 py-2 text-sm'>
            {t('Channel test estimate. No account balance was deducted.')}
          </p>
        )}
        {/* Overview section - key identifiers */}
        <RequestMetadataPanel
          log={props.log}
          other={other}
          diagnostics={diagnostics}
          isAdminView={props.isAdminView}
          adminInfo={adminInfo}
          channelChain={channelChain}
          showAdminIp={showAdminIp}
          diagnosticIp={diagnosticIp}
          userAgentHeader={userAgentHeader as [string, string] | undefined}
          reasoningEffortVariant={reasoningEffortVariant}
          showAutoEffort={showAutoEffort}
          autoEffortApplied={autoEffortApplied}
          showAutoEffortFrom={showAutoEffortFrom}
          autoEffortFrom={autoEffortFrom}
          autoEffortTo={autoEffortTo}
          autoEffort={autoEffort}
          autoEffortPolicyLabel={autoEffortPolicyLabel}
          autoEffortSkipLabel={autoEffortSkipLabel}
          timing={timing}
          showTiming={showTiming}
          transportLabel={transportLabel}
        />

        {props.isAdminView && adminInfo?.request_policy?.length ? (
          <CollapsibleDetailSection
            key={`request-policy-${props.log.id}-${props.open}`}
            label={t('Request policy decisions')}
            count={adminInfo.request_policy.length}
          >
            <PolicyDecisionRecord events={adminInfo.request_policy} />
          </CollapsibleDetailSection>
        ) : null}

        <ProtocolConversionDetails
          key={`conversion-${props.log.id}`}
          other={other}
          logType={props.log.type}
          isAdminView={props.isAdminView}
        />

        <PluginExecutionDiagnosticsPanel
          log={props.log}
          other={other}
          isAdminView={props.isAdminView}
          isRoot={props.isRoot}
          isViolation={isViolation}
          isRefund={isRefund}
        />

        {/* Top-up audit info (type=1, admin only) */}
        {showTopupAuditSection && (
          <DetailSection
            icon={<ShieldCheck className='size-3.5' aria-hidden='true' />}
            iconTone='success'
            label={t('Top-up Audit Info')}
          >
            {topupAuditFields.map((field) => (
              <DetailRow
                key={field.label}
                label={field.label}
                value={field.value}
                mono
              />
            ))}
            {showLegacyTopupWarning && (
              <div className='flex items-start gap-1.5 text-xs text-amber-600 dark:text-amber-400'>
                <Info className='mt-0.5 size-3.5 shrink-0' aria-hidden='true' />
                <span>
                  {t(
                    'This historical record predates audit-info tracking and cannot be backfilled. The current instance already records server IP, callback IP, payment method, and system version for new top-ups going forward.'
                  )}
                </span>
              </div>
            )}
          </DetailSection>
        )}

        {quotaOperation && (
          <DetailSection label={t('Quota adjustment details')}>
            <AuditDetailFields fields={quotaOperation.fields} />
          </DetailSection>
        )}

        {/* Manage operator (type=3, admin only) */}
        {manageOperator && (
          <DetailRow
            label={
              <span className='flex items-center gap-1.5'>
                <UserCog
                  className='text-muted-foreground size-3.5'
                  aria-hidden='true'
                />
                {t('Operator Admin')}
              </span>
            }
            value={manageOperator}
            mono
          />
        )}

        {/* Operation audit info (type=3, admin only) */}
        {showManageAuditSection && (
          <DetailSection
            icon={<ShieldCheck className='size-3.5' aria-hidden='true' />}
            iconTone='info'
            label={t('Operation Audit Info')}
          >
            {operationText != null && (
              <DetailRow label={t('Operation')} value={operationText} />
            )}
            {authMethodLabel !== '' && (
              <DetailRow
                label={t('Authentication Method')}
                value={authMethodLabel}
              />
            )}
            {changedFieldsText !== '' && (
              <DetailRow
                label={t('Changed Fields')}
                value={changedFieldsText}
              />
            )}
            {auditRoute?.method && auditRoute?.route && (
              <DetailRow
                label={t('Request')}
                value={`${auditRoute.method} ${auditRoute.route}`}
                mono
              />
            )}
            {auditRoute?.status != null && (
              <DetailRow
                label={t('Result')}
                value={
                  auditRoute.success
                    ? `${t('Success')} (${auditRoute.status})`
                    : `${t('Failed')} (${auditRoute.status})`
                }
                mono
              />
            )}
          </DetailSection>
        )}

        {/* Login audit info (type=7) */}
        {isLogin && loginAuditFields.length > 0 && (
          <DetailSection
            icon={<LogIn className='size-3.5' aria-hidden='true' />}
            iconTone='info'
            label={t('Login Info')}
          >
            {operationText != null && (
              <DetailRow label={t('Operation')} value={operationText} />
            )}
            {loginAuditFields.map((field) => (
              <DetailRow
                key={field.label}
                label={field.label}
                value={field.value}
                mono
                highlight={field.highlight}
              />
            ))}
          </DetailSection>
        )}

        {/* Audio/WebSocket token breakdown */}
        {hasAudioTokens && other && (
          <DetailSection
            icon={<Headphones className='size-3.5' aria-hidden='true' />}
            iconTone='chart-4'
            label={t('Audio Tokens')}
          >
            {other.audio_input != null && other.audio_input > 0 && (
              <DetailRow
                label={t('Audio Input')}
                value={formatTokens(other.audio_input)}
                mono
              />
            )}
            {other.audio_output != null && other.audio_output > 0 && (
              <DetailRow
                label={t('Audio Output')}
                value={formatTokens(other.audio_output)}
                mono
              />
            )}
            {other.text_input != null && other.text_input > 0 && (
              <DetailRow
                label={t('Text Input')}
                value={formatTokens(other.text_input)}
                mono
              />
            )}
            {other.text_output != null && other.text_output > 0 && (
              <DetailRow
                label={t('Text Output')}
                value={formatTokens(other.text_output)}
                mono
              />
            )}
          </DetailSection>
        )}

        {responseModel && (
          <DetailSection label={t('Response Model')}>
            <ResponseModelDetails observation={responseModel} />
          </DetailSection>
        )}

        {/* Token breakdown (for consume/error types with token data) */}
        {isDisplayableType(props.log.type) && other && (
          <TokenBreakdown log={props.log} other={other} />
        )}

        {/* Billing breakdown (consume type) */}
        {isConsume && other && !isViolation && (
          <BillingBreakdown
            log={props.log}
            other={other}
            isAdmin={props.isAdminView}
          />
        )}

        {isConsume && !isTieredBilling && other?.image_count !== undefined && (
          <DetailRow
            label={t('Billable image count')}
            value={other.image_count}
          />
        )}

        {/* Tiered pricing breakdown (when billing_mode is tiered_expr) */}
        {isTieredBilling && other?.expr_b64 && (
          <DetailSection label={t('Dynamic Pricing')}>
            {other.image_count !== undefined && (
              <DetailRow
                label={t('Billable image count')}
                value={other.image_count}
              />
            )}
            <DynamicPricingBreakdown
              modelName={props.log.model_name}
              compact
              billingExpr={decodeBillingExprB64(other.expr_b64)}
              matchedTierLabel={other.matched_tier}
              matchedBillingUnit={other.billing_unit}
              matchedFixedPrice={other.fixed_price}
              requestRules={other.request_rules}
              hideCacheColumns={!hasAnyCacheTokens(other)}
              usageSchema={billingUsageSchema}
              usageFacts={other.usage_facts}
            />
          </DetailSection>
        )}
        {/* Admin billing mode indicator for non-consume */}
        {props.isAdminView &&
          !isConsume &&
          props.log.type !== 6 &&
          other?.admin_info && (
            <DetailRow
              label={t('Usage source')}
              value={
                <span className='flex items-center gap-1'>
                  {isUsageBillingPathLocal(other.admin_info) ? (
                    <Monitor className='size-3 text-blue-500' />
                  ) : (
                    <Cloud className='size-3 text-emerald-500' />
                  )}
                  <span className='text-xs'>
                    {getUsageBillingPathLabel(t, other.admin_info)}
                  </span>
                </span>
              }
            />
          )}

        {/* Stream status details */}
        {other?.stream_status && other.stream_status.status !== 'ok' && (
          <DetailSection label={t('Stream Status')}>
            <DetailRow
              label={t('Status')}
              value={
                <StatusBadge
                  label={other.stream_status.status || t('Error')}
                  variant='red'
                  size='sm'
                  copyable={false}
                />
              }
            />
            {other.stream_status.end_reason && (
              <DetailRow
                label={t('End Reason')}
                value={other.stream_status.end_reason}
              />
            )}
            {(other.stream_status.error_count ?? 0) > 0 && (
              <DetailRow
                label={t('Soft Errors')}
                value={String(other.stream_status.error_count)}
              />
            )}
            {other.stream_status.end_error && (
              <DetailRow
                label={t('End Error')}
                value={other.stream_status.end_error}
              />
            )}
            {Array.isArray(other.stream_status.errors) &&
              other.stream_status.errors.length > 0 && (
                <pre className='bg-background/60 mt-1 max-h-32 overflow-y-auto rounded border p-2 font-mono text-[11px] leading-relaxed wrap-break-word whitespace-pre-wrap'>
                  {other.stream_status.errors.join('\n')}
                </pre>
              )}
          </DetailSection>
        )}

        <SubscriptionBillingPanel
          log={props.log}
          other={other}
          isSubscription={isSubscription}
        />

        {other?.request_plugins?.length ? (
          <DetailSection
            icon={<Workflow className='size-3.5' aria-hidden='true' />}
            iconTone='chart-3'
            label={t('Request processing')}
          >
            <RequestPluginRecord
              items={other.request_plugins}
              loadIcons={props.isRoot}
            />
          </DetailSection>
        ) : null}

        {/* Param override */}
        {Array.isArray(paramOverrides) && paramOverrides.length > 0 ? (
          <DetailSection
            icon={<Settings2 className='size-3.5' aria-hidden='true' />}
            iconTone='chart-3'
            label={`${t('Param Override')} (${paramOverrides.length})`}
          >
            {paramOverrides.filter(Boolean).map((line) => {
              const parsed = parseAuditLine(line)
              if (!parsed) return null
              return (
                <div
                  key={`${parsed.action}-${parsed.content}`}
                  className='bg-background/60 flex min-w-0 flex-col gap-1.5 rounded border p-2 sm:flex-row sm:items-start sm:gap-2'
                >
                  <StatusBadge
                    variant='neutral'
                    label={getParamOverrideActionLabel(parsed.action, t)}
                    className='shrink-0 font-medium'
                    copyable={false}
                  />
                  <span className='min-w-0 font-mono text-[11px] leading-relaxed break-all sm:wrap-break-word'>
                    {parsed.content}
                  </span>
                </div>
              )
            })}
          </DetailSection>
        ) : null}

        {/* Content */}
        {details && (
          <div className='space-y-1.5'>
            <Label className='text-xs font-semibold'>{t('Content')}</Label>
            <div className='bg-muted/30 relative min-w-0 overflow-hidden rounded-md border p-2.5'>
              <CopyButton
                value={details}
                className='absolute top-1.5 right-1.5 size-5'
                iconClassName='size-3'
              />
              <p className='min-w-0 pr-6 text-xs leading-relaxed break-all whitespace-pre-wrap sm:wrap-break-word'>
                {details}
              </p>
            </div>
          </div>
        )}

        {/* Safe request headers (admin only, collapsed at the bottom) */}
        {props.isAdminView && hiddenRequestHeaders.length > 0 && (
          <CollapsibleDetailSection
            key={`headers-${props.log.id}-${props.open}`}
            label={t('Safe Request Headers')}
            count={hiddenRequestHeaders.length}
          >
            {hiddenRequestHeaders.map(([name, value]) => (
              <DetailRow key={name} label={name} value={value} mono />
            ))}
          </CollapsibleDetailSection>
        )}
      </div>
    </Dialog>
  )
}

function isDisplayableType(type: number): boolean {
  return [0, 2, 5, 6].includes(type)
}
