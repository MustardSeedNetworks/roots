/**
 * One icon per thing that more than one product has, so Alerts is the same bell
 * in all four. A product's own pages pick their own icons.
 */
import {
  Bell,
  CircleHelp,
  FileText,
  LayoutDashboard,
  Server,
  Settings,
  Share2,
} from 'lucide-react';

export const productIcons = {
  alerts: Bell,
  dashboard: LayoutDashboard,
  devices: Server,
  help: CircleHelp,
  reports: FileText,
  settings: Settings,
  topology: Share2,
} as const;
