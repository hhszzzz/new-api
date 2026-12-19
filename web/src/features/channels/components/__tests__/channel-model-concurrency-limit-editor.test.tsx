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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test, vi } from 'vitest'

import type { ChannelModelConcurrencyLimit } from '../../types'
import { ChannelModelConcurrencyLimitEditor } from '../channel-model-concurrency-limit-editor'

function StatefulEditor() {
  const [value, setValue] = useState<ChannelModelConcurrencyLimit[]>([
    { model_name: 'gpt-4.1', concurrency_limit: 2 },
  ])

  return (
    <ChannelModelConcurrencyLimitEditor value={value} onChange={setValue} />
  )
}

test('adds a model-specific concurrency cap from the channel editor', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()

  render(<ChannelModelConcurrencyLimitEditor value={[]} onChange={onChange} />)

  await user.click(screen.getByRole('button', { name: 'Add model' }))

  expect(onChange).toHaveBeenCalledWith([
    expect.objectContaining({ model_name: '', concurrency_limit: 1 }),
  ])
})

test('keeps the model name field focused while editing its value', async () => {
  const user = userEvent.setup()

  render(<StatefulEditor />)

  const modelName = screen.getByRole('textbox', { name: 'Model name' })
  await user.clear(modelName)
  await user.type(modelName, 'claude-sonnet-4')

  expect(modelName).toHaveValue('claude-sonnet-4')
  expect(modelName).toHaveFocus()
})

test('keeps model field labels unique across editors and disables add at 500 limits', () => {
  const onChange = vi.fn()
  const configuredLimits = Array.from({ length: 500 }, (_, index) => ({
    model_name: `model-${index}`,
    concurrency_limit: 1,
  }))

  const { container } = render(
    <>
      <ChannelModelConcurrencyLimitEditor
        value={[{ model_name: 'gpt-4.1', concurrency_limit: 1 }]}
        onChange={onChange}
      />
      <ChannelModelConcurrencyLimitEditor
        value={configuredLimits}
        onChange={onChange}
      />
    </>
  )

  const modelNameFields = container.querySelectorAll('input[id$="-model-name"]')
  const ids = [...modelNameFields].map((field) => field.id)
  expect(new Set(ids).size).toBe(501)
  const addButtons = [...container.querySelectorAll('button')].filter(
    (button) => button.textContent?.includes('Add model')
  )
  expect(addButtons[1]).toBeDisabled()
})
