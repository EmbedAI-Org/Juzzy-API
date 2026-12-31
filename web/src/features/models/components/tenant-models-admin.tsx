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
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { listTenants } from '@/features/tenants/api'
import { tenantTypeLabel } from '@/features/tenants/labels'
import { TenantModelCatalog } from '@/features/tenants/model-catalog'
import { TenantModelPricingPanel } from '@/features/tenants/model-pricing-panel'

export function TenantModelsAdmin() {
  const { t } = useTranslation()
  const [selectedId, setSelectedId] = useState<number | null>(null)
  const tenantsQuery = useQuery({
    queryKey: ['admin', 'tenants'],
    queryFn: listTenants,
  })
  const tenants = useMemo(() => tenantsQuery.data ?? [], [tenantsQuery.data])

  useEffect(() => {
    if (selectedId == null && tenants.length > 0) {
      setSelectedId(tenants[0].id)
    }
  }, [selectedId, tenants])

  const selected = tenants.find((tenant) => tenant.id === selectedId)

  return (
    <div className='space-y-4'>
      <div className='flex flex-wrap items-end gap-3'>
        <div className='space-y-1'>
          <Label>{t('Tenant')}</Label>
          <Select
            value={selectedId == null ? '' : String(selectedId)}
            onValueChange={(value) => setSelectedId(Number(value))}
          >
            <SelectTrigger className='w-72' aria-label={t('Tenant')}>
              <SelectValue>
                {selected
                  ? `${selected.name} (${selected.code}) · ${tenantTypeLabel(t, selected.type)}`
                  : t('Select a tenant')}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {tenants.map((tenant) => (
                <SelectItem key={tenant.id} value={String(tenant.id)}>
                  {`${tenant.name} (${tenant.code}) · ${tenantTypeLabel(t, tenant.type)}`}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      </div>
      {selectedId == null ? (
        <p className='text-muted-foreground text-sm'>
          {t('Select a tenant to manage its model catalog.')}
        </p>
      ) : (
        <div className='space-y-4'>
          <TenantModelCatalog
            key={selectedId}
            admin
            tenantId={selectedId}
            title={t('Tenant model catalog')}
          />
          <TenantModelPricingPanel
            key={`pricing-${selectedId}`}
            admin
            tenantId={selectedId}
          />
        </div>
      )}
    </div>
  )
}
