// SPDX-License-Identifier: AGPL-3.0-or-later
import type { ReactNode } from 'react'
import Alerts from './pages/alerts/Alerts.tsx'
import AuditLog from './pages/audit/AuditLog.tsx'
import DefectPage from './pages/defects/DefectPage.tsx'
import Defects from './pages/defects/Defects.tsx'
import Enroll from './pages/Enroll.tsx'
import ImportVehicles from './pages/fleet/ImportVehicles.tsx'
import Sites from './pages/fleet/Sites.tsx'
import VehiclePage from './pages/fleet/VehiclePage.tsx'
import Vehicles from './pages/fleet/Vehicles.tsx'
import VehicleTypes from './pages/fleet/VehicleTypes.tsx'
import Home from './pages/Home.tsx'
import InspectionPage from './pages/inspections/InspectionPage.tsx'
import Inspections from './pages/inspections/Inspections.tsx'
import CrashReports from './pages/phones/CrashReports.tsx'
import Phones from './pages/phones/Phones.tsx'
import Retention from './pages/retention/Retention.tsx'
import SignInSettings from './pages/sign-in/SignInSettings.tsx'
import SpareTags from './pages/tags/SpareTags.tsx'
import TagProblems from './pages/tags/TagProblems.tsx'
import Tags from './pages/tags/Tags.tsx'
import DraftPage from './pages/templates/DraftPage.tsx'
import TemplatePage from './pages/templates/TemplatePage.tsx'
import Templates from './pages/templates/Templates.tsx'
import VersionPage from './pages/templates/VersionPage.tsx'
import UserPage from './pages/users/UserPage.tsx'
import Users from './pages/users/Users.tsx'
import WebhookPage from './pages/webhooks/WebhookPage.tsx'
import Webhooks from './pages/webhooks/Webhooks.tsx'
import type { Access } from './session.ts'
import { t } from './text/index.ts'

/** Admins can open every screen. */
export interface Screen extends Access {
  /** The address, such as /vehicles/:vehicleId. */
  path: string
  /** Its name in the main menu. Leave it out for a screen that is reached another way. */
  menu?: string
  element: ReactNode
}

// Whoever can sign a certification must be able to read what they sign.
const defectReaders: Access = { roles: ['manager', 'mechanic'], permission: 'certify_repairs' }

/** Every screen for people who are signed in, in the order of the main menu. */
export const screens: Screen[] = [
  { path: '/', ...defectReaders, menu: t('nav.home'), element: <Home /> },
  { path: '/inspections', roles: ['manager'], menu: t('nav.inspections'), element: <Inspections /> },
  { path: '/inspections/:inspectionId', roles: ['manager'], element: <InspectionPage /> },
  { path: '/defects', ...defectReaders, menu: t('nav.defects'), element: <Defects /> },
  { path: '/defects/:defectId', ...defectReaders, element: <DefectPage /> },
  { path: '/vehicles', roles: ['manager', 'mechanic'], menu: t('nav.vehicles'), element: <Vehicles /> },
  { path: '/vehicles/import', roles: [], element: <ImportVehicles /> },
  { path: '/vehicles/:vehicleId', roles: ['manager', 'mechanic'], element: <VehiclePage /> },
  { path: '/tags', roles: ['manager'], menu: t('nav.tags'), element: <Tags /> },
  { path: '/tags/problems', roles: ['manager'], element: <TagProblems /> },
  { path: '/tags/spare', roles: [], element: <SpareTags /> },
  { path: '/vehicle-types', roles: ['manager'], menu: t('nav.vehicle_types'), element: <VehicleTypes /> },
  { path: '/templates', roles: ['manager'], menu: t('nav.templates'), element: <Templates /> },
  { path: '/templates/:typeId/:inspectionType', roles: ['manager'], element: <TemplatePage /> },
  { path: '/templates/versions/:versionId', roles: ['manager'], element: <VersionPage /> },
  { path: '/templates/drafts/:draftId', roles: [], element: <DraftPage /> },
  { path: '/sites', roles: ['manager'], menu: t('nav.sites'), element: <Sites /> },
  { path: '/users', roles: [], menu: t('nav.users'), element: <Users /> },
  { path: '/users/:userId', roles: [], element: <UserPage /> },
  { path: '/sign-in-settings', roles: [], menu: t('nav.sign_in_settings'), element: <SignInSettings /> },
  { path: '/retention', roles: [], menu: t('nav.retention'), element: <Retention /> },
  { path: '/audit-log', roles: [], menu: t('nav.audit_log'), element: <AuditLog /> },
  { path: '/enroll', roles: ['manager'], menu: t('nav.enroll'), element: <Enroll /> },
  { path: '/phones', roles: ['manager'], menu: t('nav.phones'), element: <Phones /> },
  { path: '/alerts', roles: ['manager', 'mechanic'], menu: t('nav.alerts'), element: <Alerts /> },
  { path: '/webhooks', roles: [], menu: t('nav.webhooks'), element: <Webhooks /> },
  { path: '/webhooks/:webhookId', roles: [], element: <WebhookPage /> },
  { path: '/crash-reports', roles: [], menu: t('nav.crash_reports'), element: <CrashReports /> },
]
