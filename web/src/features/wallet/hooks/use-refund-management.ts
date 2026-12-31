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
import i18next from 'i18next'
import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'

import { useDebounce } from '@/hooks/use-debounce'
import { handleServerError } from '@/lib/handle-server-error'
import { getServerMessage } from '@/lib/server-error-message'

import {
  approveRefund,
  getRefundRequests,
  isApiSuccess,
  rejectRefund,
} from '../api'
import type { RefundRequestRecord, RefundStatus } from '../types'

export type RefundStatusFilter = '' | Exclude<RefundStatus, ''>

const REFUND_POLL_INTERVAL_MS = 5000

function hasRefundingRecord(records: RefundRequestRecord[]) {
  return records.some((record) => record.refund_status === 'refunding')
}

interface UseRefundManagementOptions {
  enabled?: boolean
  onChanged?: () => void
}

export function useRefundManagement(options: UseRefundManagementOptions = {}) {
  const { enabled = true, onChanged } = options
  const [records, setRecords] = useState<RefundRequestRecord[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState(10)
  const [keyword, setKeyword] = useState('')
  const debouncedKeyword = useDebounce(keyword)
  const [statusFilter, setStatusFilter] = useState<RefundStatusFilter>('')
  const [loading, setLoading] = useState(false)
  const [actingTradeNo, setActingTradeNo] = useState<string | null>(null)
  const [pollRevision, setPollRevision] = useState(0)
  const requestIdRef = useRef(0)
  const recordsRef = useRef<RefundRequestRecord[]>([])
  const actingTradeNoRef = useRef<string | null>(null)
  const loadingRef = useRef(false)
  const silentRequestRef = useRef(0)
  const mountedRef = useRef(true)
  const pollTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null)

  const clearPollTimer = useCallback(() => {
    if (pollTimerRef.current !== null) {
      clearTimeout(pollTimerRef.current)
      pollTimerRef.current = null
    }
  }, [])

  const updateRecords = useCallback((next: RefundRequestRecord[]) => {
    recordsRef.current = next
    setRecords(next)
  }, [])

  const updateLoading = useCallback((next: boolean) => {
    loadingRef.current = next
    setLoading(next)
  }, [])

  const updateActingTradeNo = useCallback((tradeNo: string | null) => {
    actingTradeNoRef.current = tradeNo
    setActingTradeNo(tradeNo)
  }, [])

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
      clearPollTimer()
      requestIdRef.current += 1
    }
  }, [clearPollTimer])

  const fetchRefundRequests = useCallback(async () => {
    if (!enabled) return
    clearPollTimer()
    silentRequestRef.current = 0
    const requestId = ++requestIdRef.current
    updateLoading(true)
    try {
      const response = await getRefundRequests(
        page,
        pageSize,
        debouncedKeyword,
        statusFilter
      )
      if (requestId !== requestIdRef.current) return
      if (isApiSuccess(response) && response.data) {
        updateRecords(response.data.items || [])
        setTotal(response.data.total || 0)
      } else {
        handleServerError(response, i18next.t('Failed to load refund requests'))
        updateRecords([])
        setTotal(0)
      }
    } catch (error) {
      if (requestId !== requestIdRef.current) return
      handleServerError(error, i18next.t('Failed to load refund requests'))
      updateRecords([])
      setTotal(0)
    } finally {
      if (requestId === requestIdRef.current) {
        updateLoading(false)
      }
    }
  }, [
    clearPollTimer,
    debouncedKeyword,
    enabled,
    page,
    pageSize,
    statusFilter,
    updateLoading,
    updateRecords,
  ])

  const silentFetchRefundRequests = useCallback(async () => {
    if (
      !enabled ||
      !mountedRef.current ||
      document.hidden ||
      actingTradeNoRef.current !== null ||
      loadingRef.current ||
      silentRequestRef.current !== 0
    ) {
      return
    }
    clearPollTimer()
    const requestId = ++requestIdRef.current
    silentRequestRef.current = requestId
    try {
      const response = await getRefundRequests(
        page,
        pageSize,
        debouncedKeyword,
        statusFilter
      )
      if (requestId !== requestIdRef.current || !mountedRef.current) return
      if (document.hidden || actingTradeNoRef.current !== null) return
      if (isApiSuccess(response) && response.data) {
        updateRecords(response.data.items || [])
        setTotal(response.data.total || 0)
      }
    } catch {
      // 静默轮询失败不提示、不清空现有记录，等待下一轮重试。
    } finally {
      if (silentRequestRef.current === requestId) {
        silentRequestRef.current = 0
      }
      if (
        requestId === requestIdRef.current &&
        mountedRef.current &&
        !document.hidden &&
        actingTradeNoRef.current === null
      ) {
        setPollRevision((revision) => revision + 1)
      }
    }
  }, [
    clearPollTimer,
    debouncedKeyword,
    enabled,
    page,
    pageSize,
    statusFilter,
    updateRecords,
  ])

  useEffect(() => {
    if (keyword !== debouncedKeyword) return
    if (!enabled) return
    void fetchRefundRequests()
  }, [debouncedKeyword, enabled, fetchRefundRequests, keyword])

  useEffect(() => {
    if (
      !enabled ||
      loading ||
      actingTradeNo !== null ||
      !hasRefundingRecord(records) ||
      document.hidden
    ) {
      return
    }
    const timer = setTimeout(() => {
      if (pollTimerRef.current === timer) {
        pollTimerRef.current = null
      }
      void silentFetchRefundRequests()
    }, REFUND_POLL_INTERVAL_MS)
    pollTimerRef.current = timer
    return () => {
      clearTimeout(timer)
      if (pollTimerRef.current === timer) {
        pollTimerRef.current = null
      }
    }
  }, [
    actingTradeNo,
    enabled,
    loading,
    pollRevision,
    records,
    silentFetchRefundRequests,
  ])

  useEffect(() => {
    const handleVisibilityChange = () => {
      if (document.hidden) {
        clearPollTimer()
        return
      }
      if (
        !enabled ||
        !mountedRef.current ||
        actingTradeNoRef.current !== null ||
        !hasRefundingRecord(recordsRef.current)
      ) {
        return
      }
      clearPollTimer()
      void silentFetchRefundRequests()
    }
    document.addEventListener('visibilitychange', handleVisibilityChange)
    return () => {
      document.removeEventListener('visibilitychange', handleVisibilityChange)
    }
  }, [clearPollTimer, enabled, silentFetchRefundRequests])

  const handleApprove = useCallback(
    async (tradeNo: string, force = false) => {
      clearPollTimer()
      silentRequestRef.current = 0
      requestIdRef.current += 1
      updateActingTradeNo(tradeNo)
      try {
        const response = await approveRefund(
          force ? { trade_no: tradeNo, force: true } : { trade_no: tradeNo }
        )
        if (isApiSuccess(response)) {
          toast.success(
            getServerMessage(response) ?? i18next.t('Refund request processed')
          )
          return true
        }
        handleServerError(
          response,
          i18next.t(
            force ? 'Failed to force refund' : 'Failed to approve refund'
          )
        )
        return false
      } catch (error) {
        handleServerError(
          error,
          i18next.t(
            force ? 'Failed to force refund' : 'Failed to approve refund'
          )
        )
        return false
      } finally {
        updateActingTradeNo(null)
        await fetchRefundRequests()
        onChanged?.()
      }
    },
    [clearPollTimer, fetchRefundRequests, onChanged, updateActingTradeNo]
  )

  const handleReject = useCallback(
    async (tradeNo: string, reason: string) => {
      clearPollTimer()
      silentRequestRef.current = 0
      requestIdRef.current += 1
      updateActingTradeNo(tradeNo)
      try {
        const response = await rejectRefund({ trade_no: tradeNo, reason })
        if (isApiSuccess(response)) {
          toast.success(
            getServerMessage(response) ?? i18next.t('Refund request rejected')
          )
          return true
        }
        handleServerError(response, i18next.t('Failed to reject refund'))
        return false
      } catch (error) {
        handleServerError(error, i18next.t('Failed to reject refund'))
        return false
      } finally {
        updateActingTradeNo(null)
        await fetchRefundRequests()
        onChanged?.()
      }
    },
    [clearPollTimer, fetchRefundRequests, onChanged, updateActingTradeNo]
  )

  const handlePageChange = useCallback((newPage: number) => {
    setPage(newPage)
  }, [])

  const handlePageSizeChange = useCallback((newPageSize: number) => {
    setPageSize(newPageSize)
    setPage(1)
  }, [])

  const handleSearch = useCallback((newKeyword: string) => {
    requestIdRef.current += 1
    setKeyword(newKeyword)
    setPage(1)
  }, [])

  const handleStatusFilterChange = useCallback(
    (nextStatus: RefundStatusFilter) => {
      requestIdRef.current += 1
      setStatusFilter(nextStatus)
      setPage(1)
    },
    []
  )

  return {
    records,
    total,
    page,
    pageSize,
    keyword,
    statusFilter,
    loading,
    actingTradeNo,
    handlePageChange,
    handlePageSizeChange,
    handleSearch,
    handleStatusFilterChange,
    handleApprove,
    handleReject,
    refresh: fetchRefundRequests,
  }
}
