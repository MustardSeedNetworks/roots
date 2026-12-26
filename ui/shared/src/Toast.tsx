/**
 * Toast: non-modal feedback for an action that finished somewhere the operator
 * is not looking (a failed Start, a refused save). A toast is an Alert on a
 * raised surface, so the two read as one family; the queue and auto-dismiss are
 * the only new behaviour. Toasts stack bottom-right and clear themselves after
 * their duration.
 */
import { type ReactNode, useCallback, useEffect, useMemo, useState } from 'react';
import { Alert } from './Alert.js';
import { ToastContext, type ToastInput } from './toastContext.js';

export interface ToastLabels {
  /** Names the live region, e.g. "Notifications". */
  region: string;
  /** Names each toast's dismiss button. */
  dismiss: string;
}

export interface ToastProviderProps {
  children: ReactNode;
  labels: ToastLabels;
}

const DEFAULT_DURATION_MS = 5000;

interface ToastEntry extends ToastInput {
  id: string;
}

function ToastItem({
  toast,
  dismissLabel,
  onClose,
}: {
  toast: ToastEntry;
  dismissLabel: string;
  onClose: (id: string) => void;
}) {
  const { id, duration = DEFAULT_DURATION_MS } = toast;
  useEffect(() => {
    if (duration <= 0) return;
    const timer = setTimeout(() => onClose(id), duration);
    return () => clearTimeout(timer);
  }, [id, duration, onClose]);

  return (
    <div data-testid="toast" className="pointer-events-auto">
      <Alert
        tone={toast.type ?? 'info'}
        {...(toast.title ? { title: toast.title } : {})}
        onDismiss={() => onClose(id)}
        dismissLabel={dismissLabel}
        className="bg-surface-raised shadow-lg"
      >
        {toast.message}
        {toast.details && toast.details.length > 0 ? (
          <ul className="mt-1 list-disc pl-4 text-xs">
            {toast.details.map((detail) => (
              <li key={detail}>{detail}</li>
            ))}
          </ul>
        ) : null}
      </Alert>
    </div>
  );
}

export function ToastProvider({ children, labels }: ToastProviderProps) {
  const [toasts, setToasts] = useState<ToastEntry[]>([]);

  const removeToast = useCallback((id: string) => {
    setToasts((previous) => previous.filter((toast) => toast.id !== id));
  }, []);

  const addToast = useCallback((input: ToastInput) => {
    setToasts((previous) => [...previous, { ...input, id: crypto.randomUUID() }]);
  }, []);

  const value = useMemo(() => ({ addToast, removeToast }), [addToast, removeToast]);

  return (
    <ToastContext.Provider value={value}>
      {children}
      <section
        aria-live="polite"
        aria-label={labels.region}
        data-testid="toast-viewport"
        className="pointer-events-none fixed right-4 bottom-4 z-[200] flex w-[calc(100vw-2rem)] max-w-sm flex-col gap-2"
      >
        {toasts.map((toast) => (
          <ToastItem
            key={toast.id}
            toast={toast}
            dismissLabel={labels.dismiss}
            onClose={removeToast}
          />
        ))}
      </section>
    </ToastContext.Provider>
  );
}
