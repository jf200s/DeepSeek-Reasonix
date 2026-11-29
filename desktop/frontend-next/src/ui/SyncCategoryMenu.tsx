import { useEffect, useLayoutEffect, type RefObject } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import type { SyncCategory } from "../port/port";
import { useDismiss } from "./dismiss";
import { pinToViewport } from "./place";
import { StudioIcon } from "./StudioIcon";
import { workspaceMenuKeys } from "./WorkspaceOrder";

export const SYNC_CATEGORIES: readonly SyncCategory[] = ["provider", "skill", "mcp", "plugin"];

const CATEGORY_LABEL: Record<SyncCategory, string> = {
  provider: "sync.provider",
  skill: "sync.skill",
  mcp: "sync.mcp",
  plugin: "sync.plugin",
};

const CATEGORY_ICON: Record<SyncCategory, "globe" | "book" | "plug" | "package"> = {
  provider: "globe",
  skill: "book",
  mcp: "plug",
  plugin: "package",
};

// The host menu's second level: the four kinds a sync moves, as a second
// session-pop panel beside the one that offered the entry. The parent owns
// `panel` so its own dismissal counts this panel as inside.
export function SyncCategoryMenu({ panel, beside, inside, close, onPick }: {
  panel: RefObject<HTMLDivElement | null>;
  beside: RefObject<HTMLElement | null>;
  inside: RefObject<HTMLElement | null>;
  close: () => void;
  onPick: (category: SyncCategory) => void;
}) {
  useDismiss(true, panel, close, inside);
  useLayoutEffect(() => {
    if (!panel.current) return;
    const first = beside.current?.getBoundingClientRect();
    if (!first) return;
    const box = panel.current.getBoundingClientRect();
    const fitsRight = first.right + 8 + box.width <= innerWidth - 6;
    pinToViewport(panel.current, fitsRight ? first.right + 8 : first.left - box.width - 8, first.top, 6);
  }, []);
  useEffect(() => { panel.current?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus(); }, []);
  return createPortal(
    <div ref={panel} className="session-pop" role="menu" aria-label={t("sync.menu")} data-action-keydown="sync.categories" data-action-click="sync.categories" onKeyDown={workspaceMenuKeys} onClick={(event) => event.stopPropagation()}>
      <div className="session-pop-head"><b>{t("sync.menu")}</b></div>
      <div className="session-pop-group">
        {SYNC_CATEGORIES.map((category) => (
          <button key={category} role="menuitem" data-action="sync.open" data-value={category}
            onClick={() => { close(); onPick(category); }}>
            <StudioIcon name={CATEGORY_ICON[category]} /><span>{t(CATEGORY_LABEL[category])}</span>
          </button>
        ))}
      </div>
    </div>,
    document.body,
  );
}
