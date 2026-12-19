/**
 * The toast queue's context and hook, apart from the provider so a module that
 * only raises toasts does not pull the viewport in.
 */
import { type Context, createContext, useContext } from 'react';
import type { AlertTone } from './Alert.js';

export type ToastType = AlertTone;

export interface ToastInput {
  type?: ToastType;
  /** A bold first line, when the message needs a subject. */
  title?: string;
  message: string;
  /**
   * Structured detail lines, e.g. an API error's `details[]`: the server often
   * names the exact field, and a toast without it is a dead end.
   */
  details?: readonly string[];
  /** Auto-dismiss in ms; 0 or less keeps the toast until it is dismissed. Default 5000. */
  duration?: number;
}

export interface ToastContextValue {
  addToast: (input: ToastInput) => void;
  removeToast: (id: string) => void;
}

export const ToastContext: Context<ToastContextValue | null> =
  createContext<ToastContextValue | null>(null);

export function useToast(): ToastContextValue {
  const context = useContext(ToastContext);
  if (!context) throw new Error('useToast must be used inside a ToastProvider');
  return context;
}
