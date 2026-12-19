/**
 * The active language as a BCP-47 tag for `Intl.*`. i18next holds the short
 * code ('en', 'es'); the regional tag gives number and date formatters a
 * sensible default without each call site picking one. Components re-render on
 * a language change, so formatted strings flip with it.
 */
import { useTranslation } from 'react-i18next';

const REGION_BY_LANGUAGE: Readonly<Record<string, string>> = {
  en: 'en-US',
  es: 'es-ES',
};

/** The regional tag for an i18next language code; an unknown code passes through. */
export function localeFor(language: string | undefined): string {
  if (!language) return 'en-US';
  return REGION_BY_LANGUAGE[language] ?? language;
}

export function useLocale(): string {
  return localeFor(useTranslation().i18n.language);
}
