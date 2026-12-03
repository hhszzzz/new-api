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
import { RotateCcw, Save } from 'lucide-react'
import {
  createContext,
  useContext,
  useEffect,
  type ComponentProps,
  type ReactNode,
  type RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Spinner } from '@/components/ui/spinner'

type SettingsPageContextValue = {
  actionsContainer: HTMLDivElement | null
  footerStartContainer: HTMLDivElement | null
  titleStatusContainer: HTMLSpanElement | null
  suppressSectionHeader: boolean
  isDialog: boolean
  onSaveSuccess?: () => void
  onSavingChange?: (saving: boolean) => void
}

const SettingsPageContext = createContext<SettingsPageContextValue>({
  actionsContainer: null,
  footerStartContainer: null,
  titleStatusContainer: null,
  suppressSectionHeader: false,
  isDialog: false,
})

type SettingsPageProviderProps = {
  actionsContainer: HTMLDivElement | null
  footerStartContainer?: HTMLDivElement | null
  titleStatusContainer?: HTMLSpanElement | null
  children: ReactNode
  suppressSectionHeader?: boolean
  isDialog?: boolean
  onSaveSuccess?: () => void
  onSavingChange?: (saving: boolean) => void
}

export function SettingsPageProvider(props: SettingsPageProviderProps) {
  return (
    <SettingsPageContext.Provider
      value={{
        actionsContainer: props.actionsContainer,
        footerStartContainer: props.footerStartContainer ?? null,
        titleStatusContainer: props.titleStatusContainer ?? null,
        suppressSectionHeader: props.suppressSectionHeader ?? true,
        isDialog: props.isDialog ?? false,
        onSaveSuccess: props.onSaveSuccess,
        onSavingChange: props.onSavingChange,
      }}
    >
      {props.children}
    </SettingsPageContext.Provider>
  )
}

export function useSuppressSettingsSectionHeader() {
  return useContext(SettingsPageContext).suppressSectionHeader
}

export function useSettingsPageDialog() {
  const { isDialog, onSaveSuccess } = useContext(SettingsPageContext)
  return { isDialog, onSaveSuccess }
}

type SettingsPageFooterStartPortalProps = {
  children: ReactNode
}

export function SettingsPageFooterStartPortal(
  props: SettingsPageFooterStartPortalProps
) {
  const { footerStartContainer } = useContext(SettingsPageContext)

  if (!footerStartContainer) return null

  return createPortal(props.children, footerStartContainer)
}

type SettingsPageTitleStatusPortalProps = {
  children: ReactNode
}

export function SettingsPageTitleStatusPortal(
  props: SettingsPageTitleStatusPortalProps
) {
  const { titleStatusContainer } = useContext(SettingsPageContext)

  if (!titleStatusContainer) return null

  return createPortal(props.children, titleStatusContainer)
}

type SettingsPageActionsPortalProps = {
  children: ReactNode
}

export function SettingsPageActionsPortal(
  props: SettingsPageActionsPortalProps
) {
  const { actionsContainer } = useContext(SettingsPageContext)

  if (!actionsContainer) return null

  return createPortal(
    <div className='flex flex-wrap items-center justify-end gap-2'>
      {props.children}
    </div>,
    actionsContainer
  )
}

type SettingsPageFormActionsProps = {
  onSave: () => void
  onReset?: () => void
  isSaving?: boolean
  isSaveDisabled?: boolean
  isResetDisabled?: boolean
  saveLabel?: string
  savingLabel?: string
  resetLabel?: string
  resetVariant?: ComponentProps<typeof Button>['variant']
  saveButtonRef?: RefObject<HTMLButtonElement | null>
}

export function SettingsPageFormActions({
  onSave,
  onReset,
  isSaving,
  isSaveDisabled,
  isResetDisabled,
  saveLabel: saveLabelProp,
  savingLabel,
  resetLabel,
  resetVariant,
  saveButtonRef,
}: SettingsPageFormActionsProps) {
  const { t } = useTranslation()
  const { isDialog, onSavingChange } = useContext(SettingsPageContext)

  useEffect(() => {
    onSavingChange?.(Boolean(isSaving))
    return () => {
      onSavingChange?.(false)
    }
  }, [isSaving, onSavingChange])

  const defaultSaveLabel = isDialog ? 'Save' : 'Save Changes'
  const saveLabel = isSaving
    ? (savingLabel ?? 'Saving...')
    : (saveLabelProp ?? defaultSaveLabel)

  return (
    <SettingsPageActionsPortal>
      {onReset && (
        <Button
          type='button'
          size={isDialog ? 'default' : 'sm'}
          variant={resetVariant ?? 'outline'}
          onClick={onReset}
          disabled={isResetDisabled || isSaving}
        >
          <RotateCcw data-icon='inline-start' />
          <span>{t(resetLabel ?? 'Reset')}</span>
        </Button>
      )}
      <Button
        ref={saveButtonRef}
        type='button'
        size={isDialog ? 'default' : 'sm'}
        onClick={onSave}
        disabled={isSaving || isSaveDisabled}
      >
        {isDialog ? (
          isSaving && <Spinner aria-hidden='true' />
        ) : (
          <Save data-icon='inline-start' />
        )}
        <span>{t(saveLabel)}</span>
      </Button>
    </SettingsPageActionsPortal>
  )
}
