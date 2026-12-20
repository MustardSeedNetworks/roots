import { act, cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  type CertificateFile,
  type CertificateFormat,
  TrustCertificate,
} from '../src/TrustCertificate.js';

const labels = {
  what: 'Trust it so the browser stops warning.',
  downloadMacos: 'Download for macOS',
  downloadCrt: 'Download .crt',
  stepsMacos: 'macOS steps',
  stepsWindows: 'Windows steps',
  stepsLinux: 'Linux steps',
};

const renderError = (error: unknown) => (
  <p data-testid="trust-certificate-error">{String(error)}</p>
);

function setUserAgent(ua: string) {
  vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue(ua);
}

let clicked: { href: string; download: string }[];

beforeEach(() => {
  clicked = [];
  URL.createObjectURL = vi.fn(() => 'blob:cert');
  URL.revokeObjectURL = vi.fn();
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
    this: HTMLAnchorElement,
  ) {
    clicked.push({ href: this.href, download: this.download });
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe('TrustCertificate', () => {
  it('renders every label', () => {
    setUserAgent('Mozilla/5.0 (X11; Linux x86_64)');
    render(
      <TrustCertificate labels={labels} fetchCertificate={vi.fn()} renderError={renderError} />,
    );
    for (const text of Object.values(labels)) {
      expect(screen.getByText(text)).toBeTruthy();
    }
  });

  it.each([
    ['Mozilla/5.0 (Macintosh; Intel Mac OS X 15_0)', 'macos', 'crt'],
    ['Mozilla/5.0 (Windows NT 10.0; Win64; x64)', 'crt', 'macos'],
  ])('leads with the form for %s', (ua, primary, secondary) => {
    setUserAgent(ua);
    render(
      <TrustCertificate labels={labels} fetchCertificate={vi.fn()} renderError={renderError} />,
    );
    expect(screen.getByTestId(`trust-certificate-${primary}`).dataset.variant).toBe('primary');
    expect(screen.getByTestId(`trust-certificate-${secondary}`).dataset.variant).toBe('secondary');
  });

  it('saves the fetched file under the name the product gives', async () => {
    setUserAgent('Mozilla/5.0 (Macintosh)');
    const fetchCertificate = vi.fn(
      async (format: CertificateFormat): Promise<CertificateFile> => ({
        blob: new Blob(['cert']),
        filename: format === 'macos' ? 'seed.mobileconfig' : 'seed.crt',
      }),
    );
    render(
      <TrustCertificate
        labels={labels}
        fetchCertificate={fetchCertificate}
        renderError={renderError}
      />,
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('trust-certificate-crt'));
    });
    expect(fetchCertificate).toHaveBeenCalledWith('crt');
    expect(clicked).toEqual([{ href: 'blob:cert', download: 'seed.crt' }]);
    expect(URL.revokeObjectURL).toHaveBeenCalledWith('blob:cert');
    expect(document.querySelector('a[download]')).toBeNull();
    expect(screen.queryByTestId('trust-certificate-error')).toBeNull();
  });

  it('disables both buttons while one download runs', async () => {
    setUserAgent('Mozilla/5.0 (Macintosh)');
    let finish: (file: CertificateFile) => void = () => undefined;
    const fetchCertificate = vi.fn(
      () =>
        new Promise<CertificateFile>((resolve) => {
          finish = resolve;
        }),
    );
    render(
      <TrustCertificate
        labels={labels}
        fetchCertificate={fetchCertificate}
        renderError={renderError}
      />,
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('trust-certificate-macos'));
    });
    const macos = screen.getByTestId('trust-certificate-macos') as HTMLButtonElement;
    const crt = screen.getByTestId('trust-certificate-crt') as HTMLButtonElement;
    expect(macos.disabled).toBe(true);
    expect(crt.disabled).toBe(true);
    await act(async () => {
      finish({ blob: new Blob(['x']), filename: 'seed.mobileconfig' });
    });
    expect(macos.disabled).toBe(false);
    expect(crt.disabled).toBe(false);
  });

  it('shows a failure through the product, and clears it on the next try', async () => {
    setUserAgent('Mozilla/5.0 (X11; Linux x86_64)');
    const fetchCertificate = vi
      .fn<(format: CertificateFormat) => Promise<CertificateFile>>()
      .mockRejectedValueOnce(new Error('not reachable'))
      .mockResolvedValueOnce({ blob: new Blob(['x']), filename: 'seed.crt' });
    render(
      <TrustCertificate
        labels={labels}
        fetchCertificate={fetchCertificate}
        renderError={renderError}
      />,
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('trust-certificate-crt'));
    });
    expect(screen.getByTestId('trust-certificate-error').textContent).toBe('Error: not reachable');
    expect(clicked).toEqual([]);
    await act(async () => {
      fireEvent.click(screen.getByTestId('trust-certificate-crt'));
    });
    expect(screen.queryByTestId('trust-certificate-error')).toBeNull();
    expect(clicked).toHaveLength(1);
  });

  it('shows a rejection that carries no value', async () => {
    setUserAgent('Mozilla/5.0 (X11; Linux x86_64)');
    const fetchCertificate = vi.fn(() => Promise.reject(null));
    render(
      <TrustCertificate
        labels={labels}
        fetchCertificate={fetchCertificate}
        renderError={renderError}
      />,
    );
    await act(async () => {
      fireEvent.click(screen.getByTestId('trust-certificate-macos'));
    });
    expect(screen.getByTestId('trust-certificate-error').textContent).toBe('null');
  });
});
