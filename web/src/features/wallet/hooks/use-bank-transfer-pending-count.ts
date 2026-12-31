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
import { useCallback, useEffect, useState } from 'react'

import { getBankTransferPendingCount, isApiSuccess } from '../api'

export function useBankTransferPendingCount(enabled = true) {
  const [pendingBankTransferCount, setPendingBankTransferCount] = useState(0)

  const refreshPendingBankTransferCount = useCallback(async () => {
    if (!enabled) {
      setPendingBankTransferCount(0)
      return
    }
    try {
      const response = await getBankTransferPendingCount()
      if (isApiSuccess(response) && typeof response.data === 'number') {
        setPendingBankTransferCount(response.data)
      }
    } catch {
      // 徽标计数加载失败不阻断钱包页
    }
  }, [enabled])

  useEffect(() => {
    void refreshPendingBankTransferCount()
  }, [refreshPendingBankTransferCount])

  return { pendingBankTransferCount, refreshPendingBankTransferCount }
}
