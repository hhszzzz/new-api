/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.
*/
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Field, FieldLabel } from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Textarea } from '@/components/ui/textarea'
import { formatTimestampToDate } from '@/lib/format'

import { createDistributionRiskExemption, deleteDistributionRiskExemption, listDistributionRiskExemptions } from '../api'
import type { DistributionRiskExemptionCreate } from '../types'

export function DistributionRiskExemptions() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const queryKey = ['distribution-risk', 'exemptions']
  const query = useQuery({ queryKey, queryFn: listDistributionRiskExemptions })
  const [scopeKind, setScopeKind] = useState<DistributionRiskExemptionCreate['scope_kind']>('user')
  const [target, setTarget] = useState('')
  const [reason, setReason] = useState('')
  const [days, setDays] = useState('')
  const createMutation = useMutation({
    mutationFn: createDistributionRiskExemption,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey })
      setTarget('')
      setReason('')
      setDays('')
      toast.success(t('Whitelist entry added'))
    },
    onError: (error) => toast.error(error.message || t('Failed to add whitelist entry')),
  })
  const deleteMutation = useMutation({
    mutationFn: deleteDistributionRiskExemption,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey })
      toast.success(t('Whitelist entry removed'))
    },
    onError: (error) => toast.error(error.message || t('Failed to remove whitelist entry')),
  })
  const validTarget = scopeKind === 'group' ? Boolean(target.trim()) : /^\d+$/.test(target.trim()) && Number(target) > 0
  const validDays = days === '' || (Number.isInteger(Number(days)) && Number(days) > 0 && Number(days) <= 3650)
  let entriesContent
  if (query.isPending) {
    entriesContent = <p className='text-muted-foreground text-sm'>{t('Loading...')}</p>
  } else if (query.data?.length) {
    entriesContent = (
      <ul className='divide-y rounded-lg border'>
        {query.data.map((item) => {
          const scopeLabel = exemptionScopeLabel(item.scope_kind)
          return (
            <li key={item.id} className='flex flex-wrap items-center justify-between gap-3 px-3 py-2.5 text-sm'>
              <div className='min-w-0 flex-1'>
                <div className='flex flex-wrap items-center gap-2 font-medium'>
                  <span>{t(scopeLabel)}</span>
                  <span className='font-mono'>{item.scope_key || item.scope_id}</span>
                  <span className='text-muted-foreground font-normal'>{item.expires_at ? t('Expires {{date}}', { date: formatTimestampToDate(item.expires_at) }) : t('Permanent')}</span>
                </div>
                <p className='text-muted-foreground mt-0.5 break-words'>{item.reason}</p>
              </div>
              <Button type='button' size='sm' variant='outline' disabled={deleteMutation.isPending} onClick={() => deleteMutation.mutate(item.id)}>{t('Remove')}</Button>
            </li>
          )
        })}
      </ul>
    )
  } else {
    entriesContent = <p className='text-muted-foreground text-sm'>{t('No whitelist entries')}</p>
  }

  const submit = () => {
    if (!validTarget || !reason.trim() || !validDays) return
    const request: DistributionRiskExemptionCreate = {
      scope_kind: scopeKind,
      reason: reason.trim(),
      ...(scopeKind === 'group' ? { scope_key: target.trim() } : { scope_id: Number(target) }),
      ...(days ? { expires_at: Math.floor(Date.now() / 1000) + Number(days) * 86400 } : {}),
    }
    createMutation.mutate(request)
  }

  return (
    <section className='space-y-4 border-b pb-5'>
      <div>
        <h2 className='text-base font-semibold'>{t('Whitelist')}</h2>
        <p className='text-muted-foreground mt-1 text-sm'>{t('Exempt selected users, groups, or tokens from distribution risk enforcement.')}</p>
      </div>
      <div className='grid gap-3 rounded-lg border p-3 sm:grid-cols-2 lg:grid-cols-4'>
        <Field className='gap-1.5'>
          <FieldLabel htmlFor='risk-exemption-scope'>{t('Scope')}</FieldLabel>
          <Select value={scopeKind} onValueChange={(value) => { setScopeKind(value as typeof scopeKind); setTarget('') }}>
            <SelectTrigger id='risk-exemption-scope'><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value='user'>{t('User')}</SelectItem>
              <SelectItem value='group'>{t('Group')}</SelectItem>
              <SelectItem value='token'>{t('Token')}</SelectItem>
            </SelectContent>
          </Select>
        </Field>
        <Field className='gap-1.5'>
          <FieldLabel htmlFor='risk-exemption-target'>{scopeKind === 'group' ? t('Group name or key') : t('{{scope}} ID', { scope: t(scopeKind === 'user' ? 'User' : 'Token') })}</FieldLabel>
          <Input id='risk-exemption-target' value={target} onChange={(event) => setTarget(event.target.value)} inputMode={scopeKind === 'group' ? 'text' : 'numeric'} />
        </Field>
        <Field className='gap-1.5'>
          <FieldLabel htmlFor='risk-exemption-days'>{t('Expires after (days)')}</FieldLabel>
          <Input id='risk-exemption-days' type='number' min='1' max='3650' value={days} placeholder={t('Permanent')} onChange={(event) => setDays(event.target.value)} aria-invalid={!validDays} />
        </Field>
        <Field className='gap-1.5 sm:col-span-2 lg:col-span-1'>
          <FieldLabel htmlFor='risk-exemption-reason'>{t('Reason')}</FieldLabel>
          <Textarea id='risk-exemption-reason' rows={1} value={reason} onChange={(event) => setReason(event.target.value)} />
        </Field>
        <div className='flex justify-end sm:col-span-2 lg:col-span-4'>
          <Button type='button' size='sm' disabled={!validTarget || !reason.trim() || !validDays || createMutation.isPending} onClick={submit}>{t('Add to whitelist')}</Button>
        </div>
      </div>
      {query.isError && <p className='text-destructive text-sm' role='alert'>{query.error.message || t('Failed to load whitelist')}</p>}
      {entriesContent}
    </section>
  )
}

function exemptionScopeLabel(scope: DistributionRiskExemptionCreate['scope_kind']) {
  if (scope === 'user') return 'User'
  if (scope === 'group') return 'Group'
  return 'Token'
}
