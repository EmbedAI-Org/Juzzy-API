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
  const requestIdRef = useRef(0)

  const fetchRefundRequests = useCallback(async () => {
    if (!enabled) return
    const requestId = ++requestIdRef.current
    setLoading(true)
    try {
      const response = await getRefundRequests(
        page,
        pageSize,
        debouncedKeyword,
        statusFilter
      )
      if (requestId !== requestIdRef.current) return
      if (isApiSuccess(response) && response.data) {
        setRecords(response.data.items || [])
        setTotal(response.data.total || 0)
      } else {
        handleServerError(response, i18next.t('Failed to load refund requests'))
        setRecords([])
        setTotal(0)
      }
    } catch (error) {
      if (requestId !== requestIdRef.current) return
      handleServerError(error, i18next.t('Failed to load refund requests'))
      setRecords([])
      setTotal(0)
    } finally {
      if (requestId === requestIdRef.current) {
        setLoading(false)
      }
    }
  }, [debouncedKeyword, enabled, page, pageSize, statusFilter])

  useEffect(() => {
    if (keyword !== debouncedKeyword) return
    if (!enabled) return
    void fetchRefundRequests()
  }, [debouncedKeyword, enabled, fetchRefundRequests, keyword])

  const handleApprove = useCallback(
    async (tradeNo: string, force = false) => {
      setActingTradeNo(tradeNo)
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
        setActingTradeNo(null)
        await fetchRefundRequests()
        onChanged?.()
      }
    },
    [fetchRefundRequests, onChanged]
  )

  const handleReject = useCallback(
    async (tradeNo: string, reason: string) => {
      setActingTradeNo(tradeNo)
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
        setActingTradeNo(null)
        await fetchRefundRequests()
        onChanged?.()
      }
    },
    [fetchRefundRequests, onChanged]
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
