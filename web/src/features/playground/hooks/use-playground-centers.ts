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
import { useQuery } from '@tanstack/react-query'
import { useEffect, useMemo } from 'react'

import { tenantCode } from '@/lib/tenant-path'

import { getUserModelCenters } from '../api'
import type { ComputeCenterOption, PlaygroundConfig } from '../types'

export function usePlaygroundCenters(params: {
  model: string
  center: string
  updateConfig: <K extends keyof PlaygroundConfig>(
    key: K,
    value: PlaygroundConfig[K]
  ) => void
}) {
  const { model, center, updateConfig } = params
  const isPlatform = tenantCode() === ''
  const centersQuery = useQuery({
    queryKey: ['playground-centers', model],
    queryFn: () => getUserModelCenters(model),
    enabled: isPlatform && model !== '',
  })
  const centers = useMemo<ComputeCenterOption[]>(
    () => centersQuery.data ?? [],
    [centersQuery.data]
  )

  useEffect(() => {
    if (!isPlatform) {
      if (center !== '') updateConfig('center', '')
      return
    }
    if (!centersQuery.isSuccess) return
    if (center !== '' && !centers.some((item) => item.code === center)) {
      updateConfig('center', '')
    }
  }, [center, centers, centersQuery.isSuccess, isPlatform, updateConfig])

  return {
    centers,
    showCenterSelector: isPlatform,
    isLoadingCenters: centersQuery.isLoading,
  }
}
