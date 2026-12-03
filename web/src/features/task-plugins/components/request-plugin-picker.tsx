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
import type { LucideIcon } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import {
  Item,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from '@/components/ui/item'
import type { TaskPluginOption } from '@/features/channels/api'
import { resolveLocalizedText } from '@/lib/localized-text'
import { cn } from '@/lib/utils'

import { localizedPluginName } from '../lib/plugin-name'
import { REQUEST_PLUGIN_STAGE_LABELS } from '../lib/request-plugins'
import {
  RequestPluginIconTile,
  RequestPluginRunLine,
} from './request-plugin-summary'

export type RequestProcessingBuiltinOption = {
  id: string
  title: string
  description: string
  icon: LucideIcon
  iconClassName?: string
  stages: readonly string[]
  enabled?: boolean
}

type RequestPluginPickerProps = {
  plugins: TaskPluginOption[]
  /** How many instances each plugin already has, by plugin key. */
  instanceCounts: Record<string, number>
  builtinItems?: readonly RequestProcessingBuiltinOption[]
  onPick: (key: string) => void
  onPickBuiltin?: (id: string) => void
}

/** The first step of adding an instance: one card per plugin or built-in processor. */
export function RequestPluginPicker(props: RequestPluginPickerProps) {
  const { t, i18n } = useTranslation()
  const builtinItems = props.builtinItems ?? []

  if (props.plugins.length === 0 && builtinItems.length === 0) {
    return (
      <p className='text-muted-foreground py-10 text-center text-sm'>
        {t('No request processing plugins installed')}
      </p>
    )
  }

  return (
    <div className='grid gap-3 sm:grid-cols-2'>
      {props.plugins.map((plugin) => {
        const count = props.instanceCounts[plugin.key] ?? 0
        return (
          <Item
            key={plugin.key}
            variant='outline'
            render={<button type='button' />}
            className='hover:bg-muted/40 hover:border-foreground/15 items-start gap-4 p-4 text-left'
            onClick={() => props.onPick(plugin.key)}
          >
            <RequestPluginIconTile plugin={plugin} />
            <ItemContent className='min-w-0 gap-1'>
              <ItemTitle className='w-full justify-between'>
                {localizedPluginName(plugin, i18n.language)}
                {count > 0 && (
                  <span className='text-muted-foreground text-xs font-normal'>
                    {t('{{count}} added', { count })}
                  </span>
                )}
              </ItemTitle>
              <ItemDescription className='line-clamp-2 text-[13px]'>
                {resolveLocalizedText(plugin.description, i18n.language)}
              </ItemDescription>
              <RequestPluginRunLine plugin={plugin} className='pt-1.5' />
            </ItemContent>
          </Item>
        )
      })}
      {builtinItems.map((item) => {
        const Icon = item.icon
        return (
          <Item
            key={item.id}
            variant='outline'
            render={<button type='button' />}
            className='hover:bg-muted/40 hover:border-foreground/15 items-start gap-4 p-4 text-left'
            onClick={() => props.onPickBuiltin?.(item.id)}
          >
            <span
              aria-hidden='true'
              className='bg-muted/70 ring-foreground/5 grid size-11 shrink-0 place-items-center rounded-xl ring-1'
            >
              <Icon className={cn('size-5', item.iconClassName)} />
            </span>
            <ItemContent className='min-w-0 gap-1'>
              <ItemTitle className='w-full justify-between'>
                <span>{item.title}</span>
                <span className='text-muted-foreground inline-flex shrink-0 items-center gap-1.5 text-xs font-normal'>
                  {item.enabled !== undefined && (
                    <span
                      aria-hidden='true'
                      className={cn(
                        'size-1.5 rounded-full',
                        item.enabled
                          ? 'bg-emerald-500'
                          : 'bg-muted-foreground/40'
                      )}
                    />
                  )}
                  {t('Built-in')}
                </span>
              </ItemTitle>
              <ItemDescription className='line-clamp-2 text-[13px]'>
                {item.description}
              </ItemDescription>
              <span className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-0.5 pt-1.5 text-xs font-normal'>
                {item.stages.map((stage, index) => (
                  <span
                    key={stage}
                    className={cn(
                      index < item.stages.length - 1 &&
                        "after:ml-2 after:content-['·']"
                    )}
                  >
                    {t(REQUEST_PLUGIN_STAGE_LABELS[stage] ?? stage)}
                  </span>
                ))}
              </span>
            </ItemContent>
          </Item>
        )
      })}
    </div>
  )
}
