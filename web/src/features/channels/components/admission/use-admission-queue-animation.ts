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
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'

import { newlyAdmittedUserIds } from '../../lib/admission'
import type { ChannelAdmissionStats } from '../../types'

export function useAdmissionQueueAnimation(
  live: ChannelAdmissionStats | undefined
) {
  const activeUsers = live?.active_user_list ?? []
  const waitingUsers = live?.waiting_users ?? []
  const waitingRequests = useMemo(() => live?.waiting_requests ?? [], [live])
  const waitingCount = live?.waiting ?? 0
  const activeSignature = activeUsers
    .map((user) => `${user.user_id}:${user.count}`)
    .join(',')
  const previousActiveRef = useRef<Map<number, number>>(new Map())
  const activeInitializedRef = useRef(false)
  const [admittedPills, setAdmittedPills] = useState<ReadonlySet<string>>(
    () => new Set()
  )
  useEffect(() => {
    const next = new Map<number, number>()
    for (const entry of activeSignature.split(',')) {
      if (!entry) {
        continue
      }
      const [userId, count] = entry.split(':').map(Number)
      next.set(userId, count)
    }
    const previous = previousActiveRef.current
    previousActiveRef.current = next
    if (!activeInitializedRef.current) {
      activeInitializedRef.current = true
      return
    }
    const increased = newlyAdmittedUserIds(
      previous,
      Array.from(next, ([user_id, count]) => ({ user_id, count }))
    )
    const pillKeys: string[] = []
    for (const userId of increased) {
      const before = previous.get(userId) ?? 0
      const after = next.get(userId) ?? 0
      for (let index = before; index < after; index++) {
        pillKeys.push(`${userId}-${index}`)
      }
    }
    if (pillKeys.length === 0) {
      return
    }
    const showTimer = window.setTimeout(
      () => setAdmittedPills(new Set(pillKeys)),
      0
    )
    const clearTimer = window.setTimeout(() => setAdmittedPills(new Set()), 900)
    return () => {
      window.clearTimeout(showTimer)
      window.clearTimeout(clearTimer)
    }
  }, [activeSignature])
  const queuedRowRefs = useRef<Map<number, HTMLLIElement>>(new Map())
  const queuedRowSnapshotsRef = useRef<
    Map<number, { rect: DOMRect; capturedAt: number }>
  >(new Map())
  const activePillRefs = useRef<Map<string, HTMLElement>>(new Map())
  useLayoutEffect(() => {
    for (const request of waitingRequests) {
      const element = queuedRowRefs.current.get(request.user_id)
      if (element) {
        queuedRowSnapshotsRef.current.set(request.user_id, {
          rect: element.getBoundingClientRect(),
          capturedAt: Date.now(),
        })
      }
    }
  }, [waitingRequests])
  useLayoutEffect(() => {
    if (
      admittedPills.size === 0 ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      return
    }
    for (const pillKey of admittedPills) {
      const pill = activePillRefs.current.get(pillKey)
      if (!pill) {
        continue
      }
      const userId = Number(pillKey.slice(0, pillKey.lastIndexOf('-')))
      const snapshot = queuedRowSnapshotsRef.current.get(userId)
      if (!snapshot || Date.now() - snapshot.capturedAt > 5_000) {
        continue
      }
      const { rect: start } = snapshot
      const target = pill.getBoundingClientRect()
      if (
        Math.abs(target.left - start.left) < 2 &&
        Math.abs(target.top - start.top) < 2
      ) {
        continue
      }
      const ghost = pill.cloneNode(true) as HTMLElement
      ghost.removeAttribute('data-admission-user')
      ghost.classList.remove('admission-row-admitted')
      ghost.setAttribute('aria-hidden', 'true')
      const startLeft = start.left + 12
      const startTop = start.top + (start.height - target.height) / 2
      const deltaX = target.left - startLeft
      const deltaY = target.top - startTop
      ghost.style.cssText = [
        'position: fixed',
        `left: ${startLeft}px`,
        `top: ${startTop}px`,
        `width: ${target.width}px`,
        `height: ${target.height}px`,
        'margin: 0',
        'z-index: 60',
        'pointer-events: none',
        'background-color: var(--background)',
        'transform-origin: top left',
        'will-change: transform, opacity',
        'box-shadow: 0 12px 28px rgba(16, 185, 129, 0.28)',
      ].join(';')
      document.body.appendChild(ghost)
      const animation = ghost.animate(
        [
          { transform: 'translate3d(0, 0, 0) scale(0.8)', opacity: 0.35 },
          {
            transform: `translate3d(${deltaX * 0.72}px, ${deltaY * 0.72}px, 0) scale(1.05)`,
            opacity: 0.9,
            offset: 0.38,
          },
          {
            transform: `translate3d(${deltaX * 0.94}px, ${deltaY * 0.94}px, 0) scale(1)`,
            opacity: 0.12,
            offset: 0.68,
          },
          {
            transform: `translate3d(${deltaX}px, ${deltaY}px, 0) scale(1)`,
            opacity: 0,
          },
        ],
        { duration: 700, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' }
      )
      const removeGhost = () => ghost.remove()
      animation.addEventListener('finish', removeGhost, { once: true })
      animation.addEventListener('cancel', removeGhost, { once: true })
    }
  }, [admittedPills])

  return {
    activeUsers,
    waitingUsers,
    waitingRequests,
    waitingCount,
    admittedPills,
    activePillRefs,
    queuedRowRefs,
  }
}
