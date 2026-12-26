/**
 * CommandPalette: the keyboard-first jump-to-page and action list (cmdk).
 *
 * Mount once in the shell. It lists every rail entry and the shell actions
 * (Settings, Help, theme) plus any the product adds. Cmd+K / Ctrl+K toggles it
 * unless the shell binds the shortcut itself (`bindShortcut={false}`). The
 * router is the product's: it passes `navigate`, and a rejected navigation
 * (a lazy chunk that failed) goes to `onNavigateError`.
 */
import { Command } from 'cmdk';
import { CircleHelp, type LucideIcon, Moon, Search, Settings, Sun } from 'lucide-react';
import { type ComponentType, useEffect, useState } from 'react';

type Icon = LucideIcon | ComponentType<{ className?: string; 'aria-hidden'?: boolean | 'true' }>;

export interface CommandPaletteNavItem {
  label: string;
  path: string;
  icon: Icon;
}

export interface CommandPaletteNavGroup {
  /** Unique among the groups. Labels can repeat, or be empty. */
  id: string;
  label: string;
  items: readonly CommandPaletteNavItem[];
}

export interface CommandPaletteAction {
  id: string;
  label: string;
  hint?: string;
  icon?: Icon;
  perform: () => void;
}

export interface CommandPaletteLabels {
  dialog: string;
  close: string;
  placeholder: string;
  escape: string;
  empty: string;
  actions: string;
  openSettings: string;
  openHelp: string;
  switchToLight: string;
  switchToDark: string;
}

export interface CommandPaletteProps {
  groups: readonly CommandPaletteNavGroup[];
  open: boolean;
  onOpenChange: (open: boolean) => void;
  labels: CommandPaletteLabels;
  navigate: (path: string) => void | Promise<void>;
  onNavigateError?: (error: unknown, path: string) => void;
  extraActions?: readonly CommandPaletteAction[];
  onOpenSettings?: () => void;
  onOpenHelp?: () => void;
  onToggleTheme?: () => void;
  isDark?: boolean;
  /** Toggle on Cmd+K / Ctrl+K. Default true. */
  bindShortcut?: boolean;
}

const ITEM =
  'flex cursor-pointer items-center gap-3 rounded-md px-3 py-2 text-text-primary aria-selected:bg-surface-hover';
const GROUP = 'px-1 py-2';
const HEADING = 'text-xs uppercase tracking-wider text-text-muted';
const ICON = 'h-4 w-4 text-text-muted';

export function CommandPalette({
  groups,
  open,
  onOpenChange,
  labels,
  navigate,
  onNavigateError,
  extraActions = [],
  onOpenSettings,
  onOpenHelp,
  onToggleTheme,
  isDark = false,
  bindShortcut = true,
}: CommandPaletteProps) {
  const [query, setQuery] = useState('');
  const themeLabel = isDark ? labels.switchToLight : labels.switchToDark;

  // Every close goes through here, so the next open starts with an empty query.
  const change = (next: boolean): void => {
    if (!next) setQuery('');
    onOpenChange(next);
  };

  useEffect(() => {
    if (!bindShortcut) return;
    const onKey = (event: KeyboardEvent): void => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
        event.preventDefault();
        if (open) setQuery('');
        onOpenChange(!open);
      }
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, [bindShortcut, open, onOpenChange]);

  const hasActions = Boolean(
    onOpenSettings || onOpenHelp || onToggleTheme || extraActions.length > 0,
  );

  const select = (perform: () => void): void => {
    perform();
    change(false);
  };

  const go = (path: string): void => {
    Promise.resolve()
      .then(() => navigate(path))
      .catch((error: unknown) => onNavigateError?.(error, path));
  };

  return (
    <Command.Dialog
      open={open}
      onOpenChange={change}
      label={labels.dialog}
      className="fixed inset-0 z-[60] flex items-start justify-center pt-[10vh]"
    >
      <button
        type="button"
        className="absolute inset-0 bg-scrim/70"
        onClick={() => change(false)}
        aria-label={labels.close}
        data-control-scale-exempt=""
      />
      <div className="relative mx-4 w-full max-w-xl rounded-2xl border border-surface-border bg-surface-raised shadow-2xl">
        <div className="flex items-center gap-2 border-surface-border border-b px-4 py-3">
          <Search className={ICON} aria-hidden="true" />
          <Command.Input
            autoFocus={true}
            value={query}
            onValueChange={setQuery}
            placeholder={labels.placeholder}
            data-control-scale-exempt=""
            className="flex-1 bg-transparent text-sm text-text-primary placeholder:text-text-muted focus:outline-none"
          />
          <kbd className="hidden items-center rounded border border-surface-border px-1.5 py-0.5 text-[11px] text-text-muted sm:inline-flex">
            {labels.escape}
          </kbd>
        </div>
        <Command.List className="max-h-[60vh] overflow-y-auto px-2 py-2 text-sm">
          <Command.Empty className="px-3 py-6 text-center text-text-muted">
            {labels.empty}
          </Command.Empty>

          {groups.map((group) => (
            <Command.Group
              key={group.id}
              heading={<span className={HEADING}>{group.label}</span>}
              className={GROUP}
            >
              {group.items.map((item) => {
                const ItemIcon = item.icon;
                return (
                  <Command.Item
                    key={item.path}
                    value={`${group.label} ${item.label} ${item.path}`}
                    onSelect={() => select(() => go(item.path))}
                    className={ITEM}
                  >
                    <ItemIcon className={ICON} aria-hidden="true" />
                    <span className="flex-1">{item.label}</span>
                    <span className="text-xs text-text-muted">{item.path}</span>
                  </Command.Item>
                );
              })}
            </Command.Group>
          ))}

          {hasActions ? (
            <Command.Group
              heading={<span className={HEADING}>{labels.actions}</span>}
              className={GROUP}
            >
              {onOpenSettings ? (
                <Command.Item
                  value={labels.openSettings}
                  onSelect={() => select(onOpenSettings)}
                  className={ITEM}
                >
                  <Settings className={ICON} aria-hidden="true" />
                  <span>{labels.openSettings}</span>
                </Command.Item>
              ) : null}
              {onOpenHelp ? (
                <Command.Item
                  value={labels.openHelp}
                  onSelect={() => select(onOpenHelp)}
                  className={ITEM}
                >
                  <CircleHelp className={ICON} aria-hidden="true" />
                  <span>{labels.openHelp}</span>
                </Command.Item>
              ) : null}
              {onToggleTheme ? (
                <Command.Item
                  value={themeLabel}
                  keywords={[labels.switchToLight, labels.switchToDark]}
                  onSelect={() => select(onToggleTheme)}
                  className={ITEM}
                >
                  {isDark ? (
                    <Sun className={ICON} aria-hidden="true" />
                  ) : (
                    <Moon className={ICON} aria-hidden="true" />
                  )}
                  <span>{themeLabel}</span>
                </Command.Item>
              ) : null}
              {extraActions.map((action) => {
                const ActionIcon = action.icon;
                return (
                  <Command.Item
                    key={action.id}
                    value={`${action.label} ${action.hint ?? ''}`}
                    onSelect={() => select(action.perform)}
                    className={ITEM}
                  >
                    {ActionIcon ? (
                      <ActionIcon className={ICON} aria-hidden="true" />
                    ) : (
                      <span className="h-4 w-4" />
                    )}
                    <span className="flex-1">{action.label}</span>
                    {action.hint ? (
                      <span className="text-xs text-text-muted">{action.hint}</span>
                    ) : null}
                  </Command.Item>
                );
              })}
            </Command.Group>
          ) : null}
        </Command.List>
      </div>
    </Command.Dialog>
  );
}
