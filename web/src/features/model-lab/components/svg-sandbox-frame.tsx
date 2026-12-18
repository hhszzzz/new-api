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
import { useMemo, useSyncExternalStore } from 'react'
import { useTranslation } from 'react-i18next'

import { cn } from '@/lib/utils'

function subscribeDarkTheme(callback: () => void): () => void {
  if (
    typeof document === 'undefined' ||
    typeof MutationObserver === 'undefined'
  ) {
    return () => {}
  }
  const observer = new MutationObserver(callback)
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class'],
  })
  return () => observer.disconnect()
}

function getIsDarkTheme(): boolean {
  if (typeof document === 'undefined') return false
  return document.documentElement.classList.contains('dark')
}

function useIsDarkTheme(): boolean {
  return useSyncExternalStore(subscribeDarkTheme, getIsDarkTheme, () => false)
}

export type SvgSandboxFrameProps = {
  svg: string
  title?: string
  className?: string
  heightClassName?: string
  compact?: boolean
  interactive?: boolean
}

/**
 * Wraps already server-sanitized SVG inside an isolated HTML document with a strict
 * Content-Security-Policy and renders it in an iframe with empty sandbox="" attribute
 * (no scripts, no same-origin access, no forms, no popups, no network requests).
 */
function buildSandboxedSvgSrcDoc(
  svg: string,
  compact: boolean,
  isDark: boolean
): string {
  const safeSvg = svg.trim()
  const padding = compact ? '0' : '10px'
  const colorScheme = isDark ? 'dark' : 'light'
  const background = isDark ? '#14171f' : '#f8fafc'
  return [
    '<!DOCTYPE html>',
    '<html>',
    '<head>',
    '<meta charset="utf-8" />',
    `<meta name="color-scheme" content="${colorScheme}" />`,
    `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:;" />`,
    '<style>',
    `html,body{margin:0;padding:${padding};width:100%;height:100%;box-sizing:border-box;display:flex;align-items:center;justify-content:center;background:${background};color-scheme:${colorScheme};overflow:hidden;}`,
    'svg{width:100%;height:100%;max-width:100%;max-height:100%;display:block;}',
    '</style>',
    '</head>',
    '<body>',
    safeSvg,
    '</body>',
    '</html>',
  ].join('')
}

export function SvgSandboxFrame(props: SvgSandboxFrameProps) {
  const { t } = useTranslation()
  const compact = Boolean(props.compact)
  const interactive = props.interactive !== false
  const isDark = useIsDarkTheme()
  const srcDoc = useMemo(
    () => buildSandboxedSvgSrcDoc(props.svg, compact, isDark),
    [props.svg, compact, isDark]
  )

  if (!props.svg.trim()) {
    return (
      <div
        className={cn(
          'bg-muted/40 text-muted-foreground flex items-center justify-center rounded-lg border text-xs',
          props.heightClassName ?? 'h-52',
          props.className
        )}
      >
        {t('No SVG output available')}
      </div>
    )
  }

  return (
    <div
      className={cn(
        'overflow-hidden rounded-lg border bg-slate-50 dark:bg-[#14171f]',
        props.heightClassName ?? 'h-52',
        props.className
      )}
    >
      <iframe
        title={props.title ?? t('Sandboxed SVG Preview')}
        sandbox=''
        referrerPolicy='no-referrer'
        loading='lazy'
        srcDoc={srcDoc}
        className={cn(
          'h-full w-full border-0 bg-transparent',
          !interactive && 'pointer-events-none'
        )}
      />
    </div>
  )
}
