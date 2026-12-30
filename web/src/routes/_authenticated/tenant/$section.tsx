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
import { createFileRoute, redirect } from '@tanstack/react-router'

import { TenantConsole } from '@/features/tenants/tenant-console'
import {
  canAccessPath,
  isTenantConsoleSection,
  isTenantOwnerConsole,
} from '@/lib/menu-capabilities'
import { ensureStatus } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute('/_authenticated/tenant/$section')({
  beforeLoad: async ({ params, context }) => {
    const { auth } = useAuthStore.getState()
    if (!isTenantOwnerConsole(auth.user)) {
      throw redirect({ to: '/403' })
    }
    if (!isTenantConsoleSection(params.section)) {
      throw redirect({ to: '/403' })
    }
    const status = await ensureStatus(context.queryClient).catch(() => null)
    if (
      !canAccessPath(
        auth.user,
        `/tenant/${params.section}`,
        status as Record<string, unknown> | null
      )
    ) {
      throw redirect({ to: '/403' })
    }
  },
  component: TenantSectionRoute,
})

function TenantSectionRoute() {
  const { section } = Route.useParams()
  if (!isTenantConsoleSection(section)) {
    return null
  }
  return <TenantConsole section={section} />
}
