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
import { getLobeIcon } from '@/lib/lobe-icon'
import { resolveModelProvider } from '@/lib/model-provider'
import { resolveDefaultProviderIconKey } from '@/lib/provider-icon'
import { cn } from '@/lib/utils'

export type ModelIdentityCellProps = {
  modelName: string
  groupName?: string
  displayName?: string
  iconFramed?: boolean
}

export function ModelIdentityCell(props: ModelIdentityCellProps) {
  const provider = resolveModelProvider(props.modelName)
  const cleanGroup = props.groupName?.trim() || ''
  const cleanDisplay = props.displayName?.trim() || ''
  const primaryLabel = cleanGroup || cleanDisplay || props.modelName
  const showModelSubtitle = primaryLabel !== props.modelName
  const framed = Boolean(props.iconFramed)

  return (
    <div className='flex min-w-0 items-center gap-2.5'>
      {provider?.icon ? (
        <span
          className={cn(
            'flex shrink-0 items-center justify-center',
            framed
              ? 'bg-background size-9 rounded-lg border shadow-2xs'
              : 'size-5'
          )}
          aria-hidden='true'
        >
          {getLobeIcon(
            resolveDefaultProviderIconKey(provider.icon),
            framed ? 20 : 18
          )}
        </span>
      ) : (
        <span
          className={cn(
            'bg-muted text-muted-foreground flex shrink-0 items-center justify-center font-semibold',
            framed
              ? 'size-9 rounded-lg border text-xs'
              : 'size-5 rounded-full text-[10px]'
          )}
          aria-hidden='true'
        >
          {primaryLabel.charAt(0).toUpperCase()}
        </span>
      )}
      <div className='min-w-0'>
        <div
          className={cn(
            'truncate tracking-tight',
            framed ? 'text-[15px] font-semibold' : 'text-sm font-medium',
            !showModelSubtitle && 'font-mono'
          )}
          title={primaryLabel}
        >
          {primaryLabel}
        </div>
        {showModelSubtitle ? (
          <div
            className='text-muted-foreground truncate font-mono text-[11px]'
            title={props.modelName}
          >
            {props.modelName}
          </div>
        ) : null}
      </div>
    </div>
  )
}
