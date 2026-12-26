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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { DistributionRiskPage } from '..'
import {
  getDistributionRiskEvent,
  listDistributionRiskEvents,
  reviewDistributionRiskEvent,
} from '../api'
import { DistributionRiskEventDialog } from '../components/distribution-risk-event-dialog'
import type { DistributionRiskEvent } from '../types'

vi.mock('../api', () => ({
  getDistributionRiskEvent: vi.fn(),
  listDistributionRiskEvents: vi.fn(),
  reviewDistributionRiskEvent: vi.fn(),
}))

afterEach(() => {
  cleanup()
  vi.clearAllMocks()
  useAuthStore.getState().auth.reset()
  localStorage.clear()
})

const event = (id: number): DistributionRiskEvent => ({
  id,
  user_id: 17,
  username: 'alice',
  tokens: [{ id: 24, name: 'production' }],
  score: 88,
  level: 'high',
  category_scores: { network: 41, session: 47 },
  status: 'confirmed',
  created_at: 1_760_000_000,
  reviewed_at: 1_760_000_100,
  reviewer_id: 3,
  review_reason: '=HYPERLINK("https://example.invalid")',
  evidence: {
    ips: ['198.51.100.25'],
    user_agents: ['synthetic-browser'],
    session_hashes: ['session-hash-value'],
  },
})

describe('risk log listing', () => {
  function renderListing() {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'auditor',
      role: ROLE.ADMIN,
      permissions: {
        admin_permissions: { distribution_risk: { read: true } },
      },
    })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskPage />
      </QueryClientProvider>
    )
    return queryClient
  }

  it('searching with unchanged filters refreshes the results', async () => {
    vi.mocked(listDistributionRiskEvents).mockResolvedValue({
      items: [
        {
          ...event(42),
          action_taken: 'rate_limit',
          summary: 'Unusual client spread',
        },
      ],
      total: 1,
      pending_count: 0,
      page: 1,
      page_size: 20,
    })
    const user = userEvent.setup()
    renderListing()
    await screen.findByRole('button', { name: 'Details' })
    const page = within(document.body)
    expect(page.getByRole('columnheader', { name: 'User' })).toBeVisible()
    expect(page.getByRole('columnheader', { name: 'Token' })).toBeVisible()
    expect(page.getByRole('columnheader', { name: 'Risk' })).toBeVisible()
    expect(page.getByText('Confirmed')).toBeVisible()
    expect(page.queryByRole('columnheader', { name: 'Status' })).toBeNull()
    expect(
      page.queryByRole('columnheader', { name: 'Risk event ID' })
    ).toBeNull()
    expect(page.queryByRole('columnheader', { name: 'Scope' })).toBeNull()
    expect(
      page.queryByRole('columnheader', { name: 'Review reason' })
    ).toBeNull()
    expect(page.getByText('alice')).toBeVisible()
    expect(page.getByText('production')).toBeVisible()
    expect(page.getByText('Soft rate limit')).toBeVisible()
    expect(page.getByText('Unusual client spread')).toBeVisible()
    expect(page.queryByText('#17')).not.toBeInTheDocument()
    expect(
      page.getByRole('button', { name: /\d{4}-\d{2}-\d{2} 00:00:00 ~/ })
    ).toBeVisible()
    expect(listDistributionRiskEvents).toHaveBeenCalledWith(
      expect.objectContaining({
        start_timestamp: expect.any(Number),
        end_timestamp: expect.any(Number),
      }),
      1,
      20,
      expect.any(AbortSignal)
    )
    expect(page.queryByText('SYNTHETIC DEMO DATA')).not.toBeInTheDocument()
    vi.mocked(listDistributionRiskEvents).mockResolvedValue({
      items: [event(43)],
      total: 1,
      pending_count: 0,
      page: 1,
      page_size: 20,
    })
    await user.click(
      within(document.body).getByRole('button', {
        name: 'Search',
      })
    )
    expect(await screen.findByRole('button', { name: 'Details' })).toBeVisible()
  })

  it('shows a retryable error instead of an empty state when the first load fails', async () => {
    vi.mocked(listDistributionRiskEvents).mockRejectedValue(
      new Error('risk listing unavailable')
    )
    renderListing()

    expect(await screen.findByText('Failed to load risk events')).toBeVisible()
    expect(screen.getByText('risk listing unavailable')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Retry' })).toBeVisible()
    expect(screen.queryByText('No risk events')).not.toBeInTheDocument()
  })

  it('keeps the last result and pending count after a failed refresh', async () => {
    vi.mocked(listDistributionRiskEvents)
      .mockResolvedValueOnce({
        items: [event(42)],
        total: 1,
        pending_count: 2,
        page: 1,
        page_size: 20,
      })
      .mockRejectedValue(new Error('risk listing unavailable'))
    const user = userEvent.setup()
    renderListing()
    await screen.findByRole('button', { name: 'Details' })
    await user.click(
      within(document.body).getByRole('button', {
        name: 'Refresh',
      })
    )
    await waitFor(() =>
      expect(listDistributionRiskEvents).toHaveBeenCalledTimes(2)
    )
    expect(screen.getByRole('button', { name: 'Details' })).toBeVisible()
    expect(screen.getByText('Pending: 2')).toBeVisible()
    expect(
      screen.queryByText(/distribution risk events are waiting for review/)
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(
      screen.queryByText('risk listing unavailable')
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Retry' })
    ).not.toBeInTheDocument()
  })
})

describe('risk event details', () => {
  it('discloses when event evidence is a bounded sample', async () => {
    vi.mocked(getDistributionRiskEvent).mockResolvedValueOnce({
      ...event(42),
      evidence: {
        ips: ['198.51.100.25'],
        ip_prefixes: ['198.51.100.0/24'],
        user_agents: ['synthetic-browser'],
        client_families: ['Synthetic Client'],
        models: ['model-a'],
        active_hours: ['02:00', '11:00', '20:00'],
        session_hashes: ['session-hash-value'],
        truncated: true,
        sample_limit: 100,
        token_ids_truncated: true,
      },
      action_taken: 'hold',
      window_seconds: 600,
      summary: 'Several network indicators matched',
      rule_hits: [
        {
          rule: 'ip_prefix_diversity',
          category: 'network',
          label: 'IP prefix diversity',
          value: 7,
          threshold: 4,
          score: 22,
          detail: 'Multiple distinct prefixes',
        },
      ],
    })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={42}
          canManage={false}
          onOpenChange={vi.fn()}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByText(
        'This event shows a sample of up to 100 values per evidence type.'
      )
    ).toBeVisible()
    expect(
      await screen.findByText(
        'Additional contributing tokens were omitted after the storage limit was reached.'
      )
    ).toBeVisible()
    expect(screen.getByText('IP prefix diversity')).toBeVisible()
    expect(screen.getByText('198.51.100.0/24')).toBeVisible()
    expect(screen.getByText('Synthetic Client')).toBeVisible()
    expect(screen.getByText('model-a')).toBeVisible()
    expect(screen.getByText('20:00')).toBeVisible()
  })

  it('shows review attribution and handles an event whose detailed evidence expired', async () => {
    vi.mocked(getDistributionRiskEvent).mockResolvedValueOnce({
      ...event(42),
      category_scores: null,
      evidence: { ips: null, user_agents: null, session_hashes: null },
    })
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={42}
          canManage={false}
          onOpenChange={vi.fn()}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByRole('heading', { name: 'Risk event' })
    ).toBeVisible()
    expect(
      await screen.findByText('Detailed evidence has expired after 30 days.')
    ).toBeVisible()
    expect(screen.getByText('Reviewer ID').parentElement).toHaveTextContent('3')
    expect(screen.getByText('Reviewed at').parentElement).toHaveTextContent(
      '2025'
    )
  })

  it('keeps the event identifier hidden and offers copy actions for useful IDs', async () => {
    vi.mocked(getDistributionRiskEvent).mockResolvedValueOnce(event(42))
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })

    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={42}
          canManage={false}
          onOpenChange={vi.fn()}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    expect(
      await screen.findByRole('button', { name: 'Copy User ID' })
    ).toBeVisible()
    expect(screen.getByRole('button', { name: 'Copy Token' })).toBeVisible()
    expect(
      screen.getByRole('button', { name: 'Copy Reviewer ID' })
    ).toBeVisible()
    expect(screen.getByText('Username').parentElement).toHaveTextContent(
      'alice'
    )
    expect(screen.getByText('User ID').parentElement).toHaveTextContent('17')
    expect(screen.getByText('production (#24)')).toBeVisible()
    expect(screen.queryByText('Risk event #42')).not.toBeInTheDocument()
  })

  it('lets an administrator retry when event details fail to load', async () => {
    vi.mocked(getDistributionRiskEvent)
      .mockRejectedValueOnce(new Error('temporary failure'))
      .mockResolvedValueOnce(event(42))
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = userEvent.setup()

    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={42}
          canManage={false}
          onOpenChange={vi.fn()}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    await user.click(await screen.findByRole('button', { name: 'Retry' }))
    expect(
      await screen.findByRole('heading', { name: 'Risk event' })
    ).toBeVisible()
    expect(getDistributionRiskEvent).toHaveBeenCalledTimes(2)
  })

  it('clears a review reason when closing before opening another event', async () => {
    vi.mocked(getDistributionRiskEvent).mockImplementation(async (id) => ({
      ...event(id),
      status: 'pending',
      reviewed_at: 0,
      reviewer_id: 0,
      review_reason: '',
    }))
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const onOpenChange = vi.fn()
    const user = userEvent.setup()
    const view = (eventID: number) => (
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={eventID}
          canManage
          onOpenChange={onOpenChange}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    const rendered = render(view(42))
    const reason = await screen.findByRole('textbox', { name: 'Review reason' })
    await user.type(reason, 'Reviewed the first event')
    await user.keyboard('{Escape}')

    expect(onOpenChange).toHaveBeenCalledWith(false)
    rendered.rerender(view(43))
    expect(
      await screen.findByRole('textbox', { name: 'Review reason' })
    ).toHaveValue('')
  })

  it('submits the selected temporary exemption action and duration for a false positive', async () => {
    vi.mocked(getDistributionRiskEvent).mockResolvedValueOnce({
      ...event(42),
      status: 'pending',
      reviewed_at: 0,
      reviewer_id: 0,
      review_reason: '',
    })
    vi.mocked(reviewDistributionRiskEvent).mockResolvedValueOnce()
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const user = userEvent.setup()
    render(
      <QueryClientProvider client={queryClient}>
        <DistributionRiskEventDialog
          eventID={42}
          canManage
          onOpenChange={vi.fn()}
          onReviewed={vi.fn()}
        />
      </QueryClientProvider>
    )

    await user.type(
      await screen.findByRole('textbox', { name: 'Review reason' }),
      'Known shared office'
    )
    await user.click(
      screen.getByRole('button', { name: 'Temporary whitelist' })
    )
    const days = screen.getByRole('spinbutton', {
      name: 'Exemption duration (days)',
    })
    await user.clear(days)
    await user.type(days, '14')
    await user.click(screen.getByRole('button', { name: 'False positive' }))
    await user.click(
      await screen.findByRole('button', {
        name: 'Release and exempt temporarily',
      })
    )

    await waitFor(() =>
      expect(reviewDistributionRiskEvent).toHaveBeenCalledWith(42, {
        decision: 'false_positive',
        reason: 'Known shared office',
        false_positive_action: 'exempt_temp',
        exempt_days: 14,
      })
    )
  })
})
