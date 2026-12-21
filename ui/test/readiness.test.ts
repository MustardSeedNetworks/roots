import { expect, test } from 'vitest';
import { approveTarget, isReadinessItem, isReadinessReport } from '../src/readiness.js';

const consent = {
  id: 'location',
  state: 'consent',
  title: 'Location',
  detail: 'Wi-Fi scans need Location.',
  action: {
    os: 'darwin',
    steps: ['Open System Settings.'],
    deepLink: 'x-apple.systempreferences:com.apple.preference.security?Privacy_LocationServices',
  },
};

test.each([
  { id: 'capture', state: 'ready', title: 'Packet capture' },
  { id: 'npcap', state: 'missing', title: 'Npcap', action: { installer: 'Install Npcap.' } },
  { id: 'eth1', state: 'approve', title: 'eth1', action: { route: '/api/v1/interfaces/approve' } },
  {
    id: 'adapter',
    state: 'approve',
    title: 'Capture adapter',
    action: { procedure: '/trellis.daemon.v1.DaemonService/ApproveCaptureAdapter' },
  },
  consent,
  { ...consent, action: { os: 'windows', steps: ['Open Settings.'] } },
  { ...consent, action: { os: 'windows', steps: ['x'], deepLink: 'ms-settings:privacy-location' } },
])('accepts item %j', (item) => {
  expect(isReadinessItem(item)).toBe(true);
});

test.each([
  null,
  'ready',
  { state: 'ready', title: 'T' },
  { id: 'x', state: 'ready', title: '' },
  { id: 'x', state: 'ready', title: 'T', detail: 1 },
  { id: 'x', state: 'ready', title: 'T', action: { route: '/api/v1/x' } },
  { id: 'x', state: 'missing', title: 'T' },
  { id: 'x', state: 'missing', title: 'T', action: null },
  { id: 'x', state: 'approve', title: 'T', action: { route: 'https://example.com/approve' } },
  { id: 'x', state: 'approve', title: 'T', action: {} },
  { id: 'x', state: 'approve', title: 'T', action: { route: '/api/v1/x', procedure: '/a.v1.S/M' } },
  { id: 'x', state: 'approve', title: 'T', action: { procedure: '/DaemonService/Approve' } },
  { id: 'x', state: 'approve', title: 'T', action: { procedure: '/api/v1/interfaces/approve' } },
  { id: 'x', state: 'approve', title: 'T', action: { procedure: '/a.v1.S/' } },
  { id: 'x', state: 'approve', title: 'T', action: { procedure: '/a.v1.S/M/N' } },
  { id: 'x', state: 'approve', title: 'T', action: { procedure: 'https://example.com/a.v1.S/M' } },
  { ...consent, action: { os: 'darwin', steps: [] } },
  { ...consent, action: { steps: ['x'] } },
  { ...consent, action: { os: 'darwin', steps: [''] } },
  { ...consent, action: { os: 'darwin', steps: ['x'], deepLink: 'javascript:alert(1)' } },
  { id: 'x', state: 'pending', title: 'T', action: {} },
])('rejects item %j', (item) => {
  expect(isReadinessItem(item)).toBe(false);
});

test('validates a report', () => {
  expect(isReadinessReport({ ready: false, items: [consent] })).toBe(true);
  expect(isReadinessReport({ ready: true, items: [] })).toBe(true);
  expect(isReadinessReport({ ready: 'no', items: [] })).toBe(false);
  expect(isReadinessReport({ ready: true })).toBe(false);
  expect(isReadinessReport({ ready: true, items: [{}] })).toBe(false);
  expect(isReadinessReport(null)).toBe(false);
});

test.each([
  [undefined, undefined],
  [{}, undefined],
  [{ route: '/api/v1/x' }, { route: '/api/v1/x' }],
  [{ procedure: '/a.v1.S/M' }, { procedure: '/a.v1.S/M' }],
])('approveTarget(%j) is %j', (action, want) => {
  expect(approveTarget(action)).toEqual(want);
});
