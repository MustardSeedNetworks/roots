import { render, within } from '@testing-library/react';
import { ReactFlowProvider } from '@xyflow/react';
import { describe, expect, it } from 'vitest';
import { GroupSymbolNode } from '../src/GroupNode.js';
import type { GroupNodeData } from '../src/types.js';

const data: GroupNodeData = {
  type: 'workstation',
  parent: 'sw-a',
  members: ['a1', 'a2', 'a3', 'a4'],
};

function renderGroup(onExpand: () => void = () => {}, selected = false, nameVisible?: boolean) {
  const { container } = render(
    <ReactFlowProvider>
      <GroupSymbolNode
        data={data}
        selected={selected}
        label="4 clients"
        description="4 clients on sw-a, expand"
        onExpand={onExpand}
        {...(nameVisible === undefined ? {} : { nameVisible })}
      />
    </ReactFlowProvider>,
    { container: document.body.appendChild(document.createElement('div')) },
  );
  return within(container);
}

describe('GroupSymbolNode', () => {
  it('keeps the label one size on screen and hides it when it does not fit', () => {
    const shown = renderGroup().getByTestId('topology-group-label');
    expect(shown.getAttribute('data-visible')).toBe('true');
    expect(shown.getAttribute('aria-hidden')).toBe('true');
    expect(shown.style.fontSize).toBe('11px');
    expect(shown.style.transform).toContain('var(--topology-zoom, 1)');

    const hidden = renderGroup(() => {}, false, false).getByTestId('topology-group-label');
    expect(hidden.getAttribute('data-visible')).toBe('false');
    expect(hidden.style.visibility).toBe('hidden');
  });

  it('shows the member count and the product label', () => {
    const view = renderGroup();

    expect(view.getByTestId('topology-group-count').textContent).toBe('4');
    expect(view.getByTestId('topology-group-label').textContent).toBe('4 clients');
  });

  it('is a collapsed button named by the product description', () => {
    const button = renderGroup().getByRole('button', { name: '4 clients on sw-a, expand' });

    expect(button.getAttribute('data-testid')).toBe('topology-group-node');
    expect(button.getAttribute('aria-expanded')).toBe('false');
  });

  it('draws the dominant member type as inline SVG', () => {
    expect(
      renderGroup().getByTestId('topology-group-node').querySelector('svg path'),
    ).not.toBeNull();
  });

  it('rings the symbol plate when selected', () => {
    const plate = (selected: boolean) =>
      renderGroup(() => {}, selected).getByTestId('topology-group-count').parentElement;

    expect(plate(true)?.className).toContain('ring-2');
    expect(plate(false)?.className).not.toContain('ring-2');
  });

  it('asks the product to expand when activated', () => {
    let expanded = 0;
    renderGroup(() => {
      expanded += 1;
    })
      .getByTestId('topology-group-node')
      .click();

    expect(expanded).toBe(1);
  });
});
