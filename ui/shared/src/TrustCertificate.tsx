/**
 * TrustCertificate: downloads the product's certificate for the computer the
 * browser runs on, whose operating system then installs it with the person
 * approving there. Nothing runs on the product's host, so it needs no sudo
 * and works from a remote browser, before or after sign-in.
 *
 * The form for the browser's own computer leads: the macOS profile on a Mac,
 * the `.crt` everywhere else. The product fetches the file (roots'
 * `truststore.DownloadHandler` names it in Content-Disposition) and renders
 * its own failure, so this file imports nothing from a product.
 *
 * Every visible string is a prop, already translated.
 */
import { type ReactNode, useState } from 'react';
import { Button } from './Button.js';

export type CertificateFormat = 'macos' | 'crt';

export interface CertificateFile {
  blob: Blob;
  filename: string;
}

export interface TrustCertificateLabels {
  /** What trusting the certificate does, in one sentence. */
  what: string;
  downloadMacos: string;
  downloadCrt: string;
  stepsMacos: string;
  stepsWindows: string;
  stepsLinux: string;
}

export interface TrustCertificateProps {
  labels: TrustCertificateLabels;
  /** Fetches the certificate in one format; a rejection is shown by `renderError`. */
  fetchCertificate: (format: CertificateFormat) => Promise<CertificateFile>;
  /** Renders a failed download; give it `data-testid="trust-certificate-error"`. */
  renderError: (error: unknown) => ReactNode;
}

function save({ blob, filename }: CertificateFile): void {
  const url = URL.createObjectURL(blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
}

export function TrustCertificate({ labels, fetchCertificate, renderError }: TrustCertificateProps) {
  const [busy, setBusy] = useState<CertificateFormat | null>(null);
  // `undefined` is "no failure": a rejection may carry any value, null included.
  const [failure, setFailure] = useState<{ error: unknown } | undefined>(undefined);
  const onMac = /Macintosh|Mac OS X/.test(navigator.userAgent);

  const download = async (format: CertificateFormat) => {
    setBusy(format);
    setFailure(undefined);
    try {
      save(await fetchCertificate(format));
    } catch (error) {
      setFailure({ error });
    } finally {
      setBusy(null);
    }
  };

  const button = (format: CertificateFormat, primary: boolean, label: string) => (
    <Button
      type="button"
      size="sm"
      variant={primary ? 'primary' : 'secondary'}
      loading={busy === format}
      disabled={busy !== null}
      onClick={() => void download(format)}
      data-testid={`trust-certificate-${format}`}
    >
      {label}
    </Button>
  );

  return (
    <div className="flex flex-col gap-2" data-testid="trust-certificate">
      <p className="text-xs text-text-muted">{labels.what}</p>
      <div className="flex flex-wrap gap-2">
        {button('macos', onMac, labels.downloadMacos)}
        {button('crt', !onMac, labels.downloadCrt)}
      </div>
      <ul className="list-disc space-y-0.5 pl-5 text-xs text-text-muted">
        <li>{labels.stepsMacos}</li>
        <li>{labels.stepsWindows}</li>
        <li>{labels.stepsLinux}</li>
      </ul>
      {failure === undefined ? null : renderError(failure.error)}
    </div>
  );
}
