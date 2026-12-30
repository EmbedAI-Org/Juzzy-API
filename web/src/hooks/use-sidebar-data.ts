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
import {
  Activity,
  BarChart3,
  Box,
  Building2,
  ClipboardList,
  CreditCard,
  FileText,
  FlaskConical,
  Key,
  LayoutDashboard,
  ListTodo,
  Palette,
  PlugZap,
  Radio,
  ServerCog,
  Settings,
  ShieldCheck,
  SlidersHorizontal,
  Ticket,
  User,
  Users,
  Wallet,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { SidebarBadges, SidebarData } from '@/components/layout/types'
import { useStatus } from '@/hooks/use-status'
import {
  canAccessPath,
  isTenantOwnerConsole,
} from '@/lib/menu-capabilities'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const user = useAuthStore((s) => s.auth.user)
  const { status } = useStatus()
  const tenantOwner = isTenantOwnerConsole(user)

  const generalGroup = {
    id: 'general',
    title: t('General'),
    items: [
      {
        title: t('Playground'),
        url: '/playground',
        icon: FlaskConical,
      },
      {
        title: t('Overview'),
        url: '/dashboard/overview',
        icon: Activity,
      },
      {
        title: t('Dashboard'),
        url: '/dashboard/models',
        icon: LayoutDashboard,
      },
      {
        title: t('API Keys'),
        url: '/keys',
        icon: Key,
      },
      {
        title: t('Usage Logs'),
        url: '/usage-logs/common',
        icon: FileText,
      },
      {
        title: t('Audit Logs'),
        url: '/usage-logs/audit',
        icon: ClipboardList,
      },
      {
        title: t('Task Logs'),
        url: '/usage-logs/task',
        activeUrls: ['/usage-logs/drawing'],
        configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
        icon: ListTodo,
      },
    ],
  }

  const personalGroup = {
    id: 'personal',
    title: t('Personal'),
    items: [
      {
        title: t('Wallet'),
        url: '/wallet',
        icon: Wallet,
      },
      {
        title: t('Profile'),
        url: '/profile',
        icon: User,
      },
      {
        title: t('Security & Access'),
        url: '/security',
        icon: ShieldCheck,
      },
    ],
  }

  if (tenantOwner) {
    const tenantItems = [
      {
        title: t('Brand'),
        url: '/tenant/brand',
        icon: Palette,
      },
      {
        title: t('Tenant Settings'),
        url: '/tenant/settings',
        icon: SlidersHorizontal,
      },
      {
        title: t('Tenant Users'),
        url: '/tenant/users',
        icon: Users,
      },
      {
        title: t('Tenant Redemptions'),
        url: '/tenant/redemptions',
        icon: Ticket,
      },
      {
        title: t('Tenant Reports'),
        url: '/tenant/reports',
        icon: BarChart3,
      },
      {
        title: t('Tenant Models'),
        url: '/tenant/models',
        icon: Box,
      },
      {
        title: t('Tenant Channels'),
        url: '/tenant/channels',
        icon: Radio,
      },
    ].filter((item) => canAccessPath(user, item.url, status))

    const groups = [generalGroup]
    if (tenantItems.length > 0) {
      groups.push({
        id: 'tenant',
        title: t('Tenant Console'),
        items: tenantItems,
      })
    }
    groups.push(personalGroup)
    return { navGroups: groups }
  }

  return {
    navGroups: [
      generalGroup,
      personalGroup,
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          {
            title: t('Tenants'),
            url: '/tenants',
            icon: Building2,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Info'),
            url: '/system-info',
            icon: ServerCog,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Request processing'),
            url: '/request-processing',
            icon: Workflow,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Settings'),
            url: '/system-settings/site',
            activeUrls: ['/system-settings'],
            icon: Settings,
            requiredRole: ROLE.SUPER_ADMIN,
            // Model pricing lives in System Settings.
            badge: badges.modelPricing,
          },
        ],
      },
    ],
  }
}
