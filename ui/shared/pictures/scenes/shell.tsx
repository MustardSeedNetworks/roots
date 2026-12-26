import { FileText, Gauge, Network, Wifi } from 'lucide-react';
import { AppBrand, AppNavList, type AppNavProps } from '../../src/AppNav.js';
import { AppRail } from '../../src/AppRail.js';
import { AppSwitcher } from '../../src/AppSwitcher.js';
import { Breadcrumbs } from '../../src/Breadcrumbs.js';
import { Button } from '../../src/Button.js';
import { ErrorBoundary } from '../../src/ErrorBoundary.js';
import { MobileNav } from '../../src/MobileNav.js';
import { NotFound } from '../../src/NotFound.js';
import { PageHeader } from '../../src/PageHeader.js';
import { PageLoader } from '../../src/PageLoader.js';
import { RailFooter, type RailState } from '../../src/RailFooter.js';
import { RailProductSlot, type RailProductSlotProps } from '../../src/RailProductSlot.js';
import { SkipLink } from '../../src/SkipLink.js';
import { StatusPill } from '../../src/StatusPill.js';
import { LONG, LONG_TEXT, LONG_WORD, nothing, type Scenes, Stack } from '../scene.js';

const mark =
  'data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"%3E%3Ccircle cx="4" cy="4" r="4" fill="%23c79a1b"/%3E%3C/svg%3E';
const siblings = {
  siblings: [
    { product: 'stem', displayName: 'Stem', port: 8444, version: '1.0.0' },
    { product: 'niac', displayName: 'NIAC', port: 8445, version: '1.0.0' },
  ],
};
// The switcher starts with what it heard on the last visit, so this is that visit.
localStorage.setItem('msn-fleet-siblings', JSON.stringify(siblings));
const apps = { label: 'Aplicaciones', load: () => Promise.resolve(siblings) };
const slot: RailProductSlotProps = {
  label: 'Interfaz',
  value: 'eth0',
  icon: <Network />,
  options: [
    { value: 'eth0', label: 'eth0' },
    { value: 'wlan0', label: LONG },
  ],
  selected: 'eth0',
  onSelect: nothing,
};
const nav: AppNavProps = {
  groups: [
    {
      id: 'net',
      label: 'Red',
      items: [
        { path: '/', label: 'Resumen', icon: Gauge },
        { path: '/wifi', label: LONG, icon: Wifi },
      ],
    },
    {
      id: 'more',
      label: 'Más',
      collapsible: true,
      items: [{ path: '/reports', label: 'Informes', icon: FileText }],
    },
  ],
  currentPath: '/',
  renderLink: ({ children, ...link }) => <a {...link}>{children}</a>,
  brand: {
    mark: <img src={mark} alt="" className="h-8 w-8" />,
    name: 'Seed',
    deviceName: LONG_WORD,
  },
  footer: {
    status: { state: 'connected', label: 'Conectado', detail: LONG },
    productSlot: slot,
    apps,
    help: { label: 'Ayuda', onClick: nothing },
    settings: { label: 'Ajustes', onClick: nothing },
    theme: { label: 'Tema', isDark: false, onClick: nothing },
    signOut: { label: 'Salir', onClick: nothing },
    version: { value: 'v1.0.0', label: 'Versión' },
    mark: { src: mark, name: 'Mustard Seed Networks' },
  },
  labels: {
    navigation: 'Navegación',
    menu: 'Menú',
    openMenu: 'Abrir el menú',
    closeMenu: 'Cerrar el menú',
    collapse: 'Contraer',
    expand: 'Ampliar',
  },
};
const alone: AppNavProps = {
  ...nav,
  footer: { ...nav.footer, apps: { ...apps, load: () => Promise.resolve({ siblings: [] }) } },
};
const collapse = { collapseLabel: 'Contraer', expandLabel: 'Ampliar', onToggle: nothing };
const states: readonly RailState[] = ['connected', 'reconnecting', 'disconnected', 'degraded'];
const boundary = {
  title: 'Algo ha fallado',
  description: LONG_TEXT,
  reload: 'Recargar',
  retry: 'Reintentar',
  home: 'Inicio',
  details: 'Detalles',
};

function rail(collapsed: boolean, shown = nav) {
  return (
    <div className="lg:flex">
      <MobileNav {...shown} />
      <AppRail {...shown} storage={{ getItem: () => String(collapsed), setItem: () => true }} />
      <p className="p-4">{LONG_TEXT}</p>
    </div>
  );
}

function Broken(): never {
  throw new Error(`${LONG_WORD} ${LONG_WORD} ${LONG_WORD}`);
}

export const scenes: Scenes = {
  nav: { view: rail(false) },
  'nav-collapsed': { view: rail(true) },
  'nav-menu-open': { view: rail(false), press: ['button[aria-label="Abrir el menú"]'] },
  // No other product runs: the rail, and the phone's menu, without the switcher.
  'nav-alone': { view: rail(false, alone), press: ['button[aria-label="Abrir el menú"]'] },
  'nav-parts': {
    view: (
      <div className="w-56">
        <AppBrand brand={nav.brand} collapsed={false} place="rail" />
        <AppNavList
          groups={nav.groups}
          currentPath="/reports"
          renderLink={nav.renderLink}
          collapsed={false}
          className=""
        />
      </div>
    ),
  },
  'rail-footer': {
    view: (
      <Stack>
        {states.map((state) => (
          <div key={state} className="w-56">
            <RailFooter
              {...nav.footer}
              collapsed={false}
              collapse={collapse}
              status={{ state, label: state === 'degraded' ? LONG : 'Estado', detail: LONG }}
            />
          </div>
        ))}
      </Stack>
    ),
  },
  'rail-slot-open': {
    view: (
      <div className="w-56 pt-40">
        <RailProductSlot {...slot} collapsed={false} />
      </div>
    ),
    press: ['[data-testid="rail-product-slot"]'],
  },
  'app-switcher-open': {
    view: (
      <div className="w-56 pt-40">
        <AppSwitcher {...apps} collapsed={false} />
      </div>
    ),
    press: ['[data-testid="app-switcher"]'],
  },
  'skip-link': { view: <SkipLink label="Ir al contenido" />, focus: 'main a' },
  'page-header': {
    view: (
      <Stack>
        <Breadcrumbs label="Ruta" items={[{ label: 'Inicio', href: '#' }, { label: LONG }]} />
        <PageHeader
          kicker="Red"
          title="Dispositivos"
          breadcrumbs={[{ label: 'Inicio', href: '#' }, { label: 'Dispositivos' }]}
          breadcrumbsLabel="Ruta"
        />
        <PageHeader
          kicker={LONG}
          title={LONG}
          subtitle={LONG_TEXT}
          breadcrumbs={[{ label: LONG, href: '#' }, { label: LONG }]}
          breadcrumbsLabel="Ruta"
          readout={<StatusPill tone="success" label="Correcto" />}
          actions={<Button>Buscar</Button>}
          help={{ label: 'Ayuda', onClick: nothing }}
        />
      </Stack>
    ),
  },
  'page-loader': { view: <PageLoader label="Cargando" /> },
  'not-found': {
    view: <NotFound title={LONG} hint={LONG_TEXT} action={<Button>Inicio</Button>} />,
  },
  'error-boundary': {
    view: (
      <ErrorBoundary labels={boundary} homeHref="/" showDetails>
        <Broken />
      </ErrorBoundary>
    ),
  },
  'error-boundary-page': {
    view: (
      <ErrorBoundary labels={boundary} variant="page">
        <Broken />
      </ErrorBoundary>
    ),
  },
};
