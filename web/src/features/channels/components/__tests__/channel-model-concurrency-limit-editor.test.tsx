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
import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { ChannelModelConcurrencyLimitEditor } from '../channel-model-concurrency-limit-editor'

test('adds a model-specific concurrency cap from the channel editor', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()

  render(
    <ChannelModelConcurrencyLimitEditor
      value={[]}
      onChange={onChange}
      availableModels={['gpt-4.1', 'claude-sonnet-4']}
    />
  )

  await user.click(screen.getByRole('combobox', { name: 'Add model' }))
  await user.click(screen.getByRole('option', { name: 'gpt-4.1' }))

  expect(onChange).toHaveBeenCalledWith([
    expect.objectContaining({ model_name: 'gpt-4.1', concurrency_limit: 1 }),
  ])
})

test('limits model choices to those configured on the channel', async () => {
  const user = userEvent.setup()
  const onChange = vi.fn()

  render(
    <ChannelModelConcurrencyLimitEditor
      value={[{ model_name: 'gpt-4.1', concurrency_limit: 2 }]}
      onChange={onChange}
      availableModels={['gpt-4.1', 'claude-sonnet-4']}
    />
  )

  await user.click(screen.getByRole('combobox', { name: 'Add model' }))
  expect(
    screen.queryByRole('option', { name: 'gpt-4.1' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('option', { name: 'claude-sonnet-4' }))

  expect(onChange).toHaveBeenCalledWith([
    expect.objectContaining({ model_name: 'gpt-4.1', concurrency_limit: 2 }),
    expect.objectContaining({
      model_name: 'claude-sonnet-4',
      concurrency_limit: 1,
    }),
  ])
})

test('updates the cap while keeping its selected model', () => {
  const onChange = vi.fn()

  render(
    <ChannelModelConcurrencyLimitEditor
      value={[{ model_name: 'gpt-4.1', concurrency_limit: 2 }]}
      onChange={onChange}
      availableModels={['gpt-4.1']}
    />
  )

  fireEvent.change(
    screen.getByRole('spinbutton', { name: 'Concurrent requests' }),
    {
      target: { value: '5' },
    }
  )

  expect(onChange).toHaveBeenCalledWith([
    { model_name: 'gpt-4.1', concurrency_limit: 5 },
  ])
})

test('disables adding model limits when the channel has no unconfigured models', () => {
  render(
    <ChannelModelConcurrencyLimitEditor
      value={[]}
      onChange={vi.fn()}
      availableModels={[]}
    />
  )

  expect(screen.getByRole('combobox', { name: 'Add model' })).toBeDisabled()
})

test('keeps concurrency inputs uniquely labeled and disables adding at 500 limits', () => {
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
        availableModels={['gpt-4.1']}
      />
      <ChannelModelConcurrencyLimitEditor
        value={configuredLimits}
        onChange={onChange}
        availableModels={configuredLimits.map((limit) => limit.model_name)}
      />
    </>
  )

  const concurrencyInputs = container.querySelectorAll(
    'input[id$="-concurrency-limit"]'
  )
  const ids = [...concurrencyInputs].map((field) => field.id)
  expect(new Set(ids).size).toBe(501)
  const addControls = screen.getAllByRole('combobox', { name: 'Add model' })
  expect(addControls).toHaveLength(2)
  expect(addControls[1]).toBeDisabled()
})
