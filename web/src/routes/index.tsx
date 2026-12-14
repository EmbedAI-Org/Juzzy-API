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

//原代码 默认跳转首页
// import { createFileRoute } from '@tanstack/react-router'

// import { Home } from '@/features/home'

// export const Route = createFileRoute('/')({
//   component: Home,
// })

import { createFileRoute, redirect } from '@tanstack/react-router'

import { Home } from '@/features/home'
import { parseHeaderNavModulesFromStatus } from '@/lib/nav-modules'
import { statusQueryOptions } from '@/lib/status-query'

export const Route = createFileRoute('/')({
  beforeLoad: async ({ context }) => {
    const status = await context.queryClient
      .fetchQuery(statusQueryOptions)
      .catch(() => null)

    // 状态接口失败时显示首页，避免和 /pricing 的守卫形成重定向循环
    if (!status) return

    const modules = parseHeaderNavModulesFromStatus(status)
    if (modules.home === false && modules.pricing.enabled) {
      throw redirect({ to: '/pricing' })
    }
  },
  component: Home,
})

