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
import { useChannelEditorBaseState } from './use-channel-editor-form-base'
import { useChannelEditorComputedState } from './use-channel-editor-form-computed'
import { useChannelEditorModelActions } from './use-channel-editor-form-models'
import { useChannelEditorSubmission } from './use-channel-editor-form-submission'

export function useChannelEditorController(props: {
  open: boolean
  onOpenChange: (open: boolean) => void
  currentRow?: import('../../types').Channel | null
}) {
  const base = useChannelEditorBaseState(props)
  const computed = useChannelEditorComputedState(base)
  const models = useChannelEditorModelActions({ ...base, ...computed })
  const submission = useChannelEditorSubmission({
    ...base,
    ...computed,
    ...models,
  })

  return { ...base, ...computed, ...models, ...submission }
}
