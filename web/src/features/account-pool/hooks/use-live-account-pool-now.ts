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
import { useEffect, useState } from 'react'

import { getAccountPoolServerNow } from '../lib/refresh'

export function useLiveAccountPoolNow(
  target: string | null | undefined,
  serverTime?: string,
  dataUpdatedAt?: number
) {
  const [clientNow, setClientNow] = useState(() => Date.now())
  const serverNow = getAccountPoolServerNow(
    serverTime,
    dataUpdatedAt ?? 0,
    clientNow
  )
  const targetTime = target ? Date.parse(target) : Number.NaN
  const active = Number.isFinite(targetTime) && targetTime > serverNow

  useEffect(() => {
    let interval: number | undefined
    const stop = () => {
      if (interval !== undefined) window.clearInterval(interval)
      interval = undefined
    }
    const update = () => {
      if (document.visibilityState !== 'visible') {
        stop()
        return
      }
      setClientNow(Date.now())
      if (active && interval === undefined) {
        interval = window.setInterval(() => setClientNow(Date.now()), 1000)
      } else if (!active) {
        stop()
      }
    }
    update()
    document.addEventListener('visibilitychange', update)
    return () => {
      document.removeEventListener('visibilitychange', update)
      stop()
    }
  }, [active])

  return serverNow
}
