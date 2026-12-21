# Shared topology map

`@mustardseednetworks/topology-map` is the network map core every Mustard Seed
Networks product draws from: devices as symbols, configured links solid,
discovered links dashed, one device-type vocabulary. It is source-available
under BUSL-1.1, the same posture as the rest of roots. It ships as a
tarball attached to each `topology-map-vX.Y.Z` GitHub release and is never
published to a registry. Its package version is independent of the Roots
Go module and of `@mustardseednetworks/auth-ui`.

## Entry points

- `@mustardseednetworks/topology-map` is the framework-free core and is safe to
  import from a Web Worker:
  - the input model: `TopologyNode`, `TopologyLink`, `TopologyNeighbor`;
  - the pipeline: `mergeLinks`, `filterGraph`, `neighbourhood`, `sitesOf`;
  - the grouped overview: `collapseLeaves`, `groupId`, `MIN_GROUP_SIZE`,
    `DeviceGroup`;
  - the layout: `buildLayout`, `layoutNodes`, `createEdges`, leaf packing,
    rank wrapping, chain folding, and the block below the graph that holds
    devices with no link (wireless clients, scanners), which carry no rank
    and sit in no tier band;
  - label placement: `placeLabels`, `decorateEdges`;
  - names: `visibleNames`, `nameZoom`, `ZOOM_VARIABLE` and the name metrics;
  - the tier bands: `deriveTiers`;
  - the worker messages: `LayoutRequest`, `LayoutReply`;
  - the vocabulary: `AUTHORED_DEVICE_TYPES`, `normalizeDeviceType` and the
    device colours.
- `@mustardseednetworks/topology-map/react` holds what needs React or React
  Flow at runtime: the device symbols and `deviceTypeIcons`, `DeviceSymbolNode`,
  `GroupSymbolNode`, `placeNodes` and `useTierBands`.

`react` and `@xyflow/react` are peer dependencies.

## Boundary

The package draws; the product speaks. Copy, translation, tooltips, legends
and page chrome stay in each product. `DeviceSymbolNode` takes its accessible
name as `description` and forwards `aria-describedby` and `onClick`, so a
product's tooltip can wrap it. The product also owns:

- the worker entry: a module that answers `LayoutRequest` with
  `buildLayout`. Bundlers resolve `new Worker(new URL(...))` reliably only
  inside the product's own source;
- the names of the layout modes in `LAYOUT_MODES` and of the tier bands
  (`Tier.label` is a key, not copy);
- the grouped overview's state. `buildLayout` collapses each device's leaves
  into one `deviceGroup` node, except the group ids in the `expanded` set it is
  given. The product keeps that set, remembers it per pack, and renders
  `GroupSymbolNode` with its own label and accessible name, adding the id to
  the set from `onExpand`;
- the zoom the names follow. Device and group names are drawn at a fixed size
  on screen, so the product sets `ZOOM_VARIABLE` (`--topology-zoom`) on the
  canvas to the current zoom, and passes each node `nameVisible` from
  `visibleNames(nodes, layout.links, nameZoom(zoom), nameOf)`, recomputed when `nameZoom`
  changes. Names that would overlap another name or a symbol are hidden; core
  and group names claim their space first.

The input model is NIAC's API shape, so NIAC passes its responses straight
in. A product whose device and link records differ maps them onto
`TopologyNode` and `TopologyLink` at its own boundary.

## Shared vocabulary

`AUTHORED_DEVICE_TYPES` is the list of device types an author can write. A
product whose schema carries its own copy asserts in a test that the two
lists agree. `normalizeDeviceType` folds the aliases authors and discovery
protocols use (`ap`, `access_point`, `phone`, `pc`, ...) into the canonical
type. Anything unrecognised becomes `unknown`.

## Styling

The package ships no CSS. Theming stays in the fleet's shared theme file (D6).
Components use the theme's Tailwind utilities, and colours are read from
these custom properties, which the theme defines:

- `--color-device-<type>`, one for each device type, plus `--color-device-unknown`;
- `--color-link-10m` … `--color-link-100g` and `--color-link-trunk`;
- `--color-status-warning` and `--color-status-error` for link utilization;
- `--color-border-muted` and `--color-bg-elevated`.

Tailwind does not scan `node_modules`. A product adds the package to its
sources, for example `@source "../node_modules/@mustardseednetworks/topology-map/dist";`.

The device symbols are vendored from Material Symbols under Apache-2.0. See
`NOTICE.md`.

## Validation

Use the repository's pinned Node/npm versions, then run from this directory:

```sh
npm ci
npm run lint
npm run typecheck
npm run test:coverage
npm run test:package
```
