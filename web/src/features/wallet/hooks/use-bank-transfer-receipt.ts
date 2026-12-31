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
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { handleServerError } from '@/lib/handle-server-error'

export type BankTransferReceiptLoader = (
  tradeNo: string,
  signal?: AbortSignal
) => Promise<Blob>

interface OpenBankTransferReceiptOptions {
  tradeNo: string
  filename?: string
  load: BankTransferReceiptLoader
}

export function useBankTransferReceipt() {
  const { t } = useTranslation()
  const [loadingTradeNo, setLoadingTradeNo] = useState<string | null>(null)
  const loadingRef = useRef(false)
  const abortRef = useRef<AbortController | null>(null)
  const activeUrlsRef = useRef<Set<string>>(new Set())
  const timersRef = useRef<Map<string, number>>(new Map())
  const mountedRef = useRef(true)

  const revokeUrl = useCallback((url: string) => {
    const timer = timersRef.current.get(url)
    if (timer !== undefined) {
      window.clearTimeout(timer)
      timersRef.current.delete(url)
    }
    if (activeUrlsRef.current.delete(url)) {
      URL.revokeObjectURL(url)
    }
  }, [])

  const markUnmounted = useCallback(() => {
    mountedRef.current = false
  }, [])

  const abortPendingRequest = useCallback(() => {
    abortRef.current?.abort()
  }, [])

  useEffect(() => {
    mountedRef.current = true
    const timers = timersRef.current
    const activeUrls = activeUrlsRef.current
    return () => {
      markUnmounted()
      abortPendingRequest()
      for (const timer of timers.values()) {
        window.clearTimeout(timer)
      }
      timers.clear()
      for (const url of activeUrls) {
        URL.revokeObjectURL(url)
      }
      activeUrls.clear()
    }
  }, [abortPendingRequest, markUnmounted])

  const openReceipt = useCallback(
    async (options: OpenBankTransferReceiptOptions) => {
      if (loadingRef.current) return
      loadingRef.current = true
      // 必须同步打开空白窗口，避免异步请求后被浏览器拦截弹窗。
      const popup = window.open('', '_blank')
      if (popup) {
        popup.opener = null
      }
      const controller = new AbortController()
      abortRef.current = controller
      setLoadingTradeNo(options.tradeNo)
      try {
        const blob = await options.load(options.tradeNo, controller.signal)
        if (!mountedRef.current) {
          if (popup && !popup.closed) popup.close()
          return
        }
        const url = URL.createObjectURL(blob)
        activeUrlsRef.current.add(url)
        if (popup && !popup.closed) {
          popup.location.href = url
          try {
            popup.addEventListener('load', () => revokeUrl(url), {
              once: true,
            })
          } catch {
            // 某些环境不支持监听新窗口事件，由定时器与卸载清理兜底。
          }
          const timer = window.setTimeout(() => revokeUrl(url), 60_000)
          timersRef.current.set(url, timer)
          return
        }
        if (popup?.closed) {
          revokeUrl(url)
          return
        }
        // 浏览器拦截新窗口时降级为下载，仍只使用带认证请求得到的 Blob URL。
        const anchor = document.createElement('a')
        anchor.href = url
        anchor.download = options.filename || 'payment-receipt'
        anchor.rel = 'noopener'
        document.body.append(anchor)
        anchor.click()
        anchor.remove()
        revokeUrl(url)
      } catch (error) {
        if (popup && !popup.closed) popup.close()
        if (mountedRef.current) {
          handleServerError(error, t('Failed to load payment receipt'))
        }
      } finally {
        abortRef.current = null
        loadingRef.current = false
        if (mountedRef.current) {
          setLoadingTradeNo(null)
        }
      }
    },
    [revokeUrl, t]
  )

  return { loadingTradeNo, openReceipt }
}
