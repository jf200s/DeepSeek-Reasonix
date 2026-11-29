import { useEffect, useRef } from "react";
import { createPortal } from "react-dom";
import { t } from "../i18n";
import type { AgentPort, SyncCategory } from "../port/port";
import { StudioIcon } from "./StudioIcon";
import { useSync, type SyncItemState } from "./useSync";

const RESULT_LABEL: Record<Exclude<SyncItemState["status"], "running">, string> = {
  applied: "sync.applied",
  updated: "sync.updated",
  skipped: "sync.skipped",
  failed: "sync.failed",
};

// Synchronising one category between this machine and a remote one. `remote` is
// that machine's port and `local` this one's, both held by the caller, which is
// also how this stays renderable without a hub behind it.
export function SyncDialog({ remote, local, category, host, onClose }: {
  remote: AgentPort;
  local: AgentPort;
  category: SyncCategory;
  host: string;
  onClose: () => void;
}) {
  const sync = useSync(remote, local, category);
  const all = useRef<HTMLInputElement>(null);
  const movable = sync.rows.filter((row) => row.kind !== "same");
  const chosen = movable.filter((row) => sync.picked.has(row.id));
  useEffect(() => { if (all.current) all.current.indeterminate = chosen.length > 0 && chosen.length < movable.length; }, [chosen.length, movable.length]);
  return createPortal(
    <div className="ns-veil" data-action-mousedown="layer.dismiss" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="ns-dlg bk-dlg" role="dialog" aria-modal="true" aria-label={t("sync.title_name", { name: host })} aria-busy={sync.running || sync.reading === "loading" || undefined}
        data-action-keydown="layer.dismiss" onKeyDown={(e) => { if (e.key === "Escape") { e.stopPropagation(); onClose(); } }}>
        <header>
          <h3>{t("sync.title_name", { name: host })}</h3>
          <button type="button" className="ns-x" data-action="layer.dismiss" aria-label={t("common.close")} title={t("common.close")} onClick={onClose}><StudioIcon name="close" /></button>
        </header>
        <div className="bk-dlg-body">
          {sync.reading === "loading" && <p className="acct-note">{t("sync.loading")}</p>}
          {sync.reading === "failed" && (
            <>
              <p className="acct-note" data-err="">{sync.loadError}</p>
              <button type="button" className="ns-cancel" data-action="sync.reload" onClick={sync.reload}>{t("common.retry")}</button>
            </>
          )}
          {sync.reading === "ready" && (
            <>
              {sync.refused && (
                <div className="bk-strip" data-tone="warn" role="alert"><StudioIcon name="warning" /><span>{sync.refused}</span></div>
              )}
              <div className="rmtf">
                <span>{t("sync.direction")}</span>
                <div className="rmtkinds" role="radiogroup" aria-label={t("sync.direction")}>
                  <button role="radio" aria-checked={sync.direction === "pull"} data-action="sync.direction" data-value="pull" disabled={sync.running} onClick={() => sync.turn("pull")}>{t("sync.pull")}</button>
                  <button role="radio" aria-checked={sync.direction === "push"} data-action="sync.direction" data-value="push" disabled={sync.running} onClick={() => sync.turn("push")}>{t("sync.push")}</button>
                </div>
              </div>
              {sync.rows.length === 0 ? <p className="acct-note">{t("sync.empty")}</p> : (
                <>
                  <label className="bk-item sync-all">
                    <input ref={all} type="checkbox" data-action="sync.pick-all" disabled={sync.running || movable.length === 0}
                      checked={movable.length > 0 && chosen.length === movable.length}
                      onChange={(e) => sync.pickAll(movable.map((row) => row.id), e.target.checked)} />
                    <span>{t("sync.select_all")}</span>
                  </label>
                  <ul className="bk-plan">
                    {sync.rows.map((row) => {
                      const out = sync.results.get(row.id);
                      const decision = sync.overridden.get(row.id) ?? row.decision;
                      return (
                        <li key={row.id} className="bk-item" data-kind={row.kind} data-status={out?.status}>
                          <label className="take">
                            <input type="checkbox" disabled={sync.running || row.kind === "same"} checked={sync.picked.has(row.id)} onChange={() => sync.pick(row.id)} data-action="sync.pick" data-target={row.id} />
                            <span className="nm">{row.name}</span>
                            <span className="st">{row.kind === "same" ? t("sync.same") : row.kind === "conflict" ? t("sync.conflict") : sync.direction === "pull" ? t("sync.remote_only") : t("sync.local_only")}</span>
                          </label>
                          {row.summary && <code className="sum">{row.summary}</code>}
                          {row.kind === "conflict" && (
                            <span className="rmtkinds" role="radiogroup" aria-label={t("sync.conflict")}>
                              <button role="radio" aria-checked={decision === "overwrite"} data-action="sync.decide" data-target={row.id} data-value="overwrite" disabled={sync.running} onClick={() => sync.decide(row.id, "overwrite")}>{t("sync.overwrite")}</button>
                              <button role="radio" aria-checked={decision === "skip"} data-action="sync.decide" data-target={row.id} data-value="skip" disabled={sync.running} onClick={() => sync.decide(row.id, "skip")}>{t("sync.skip")}</button>
                            </span>
                          )}
                          {category === "provider" && row.hasCredential && (
                            <label className="allow">
                              <input type="checkbox" disabled={sync.running} checked={sync.credentials.has(row.id)} onChange={() => sync.markCredential(row.id)} data-action="sync.credential" data-target={row.id} />
                              <span>{t("sync.with_credential")}</span>
                            </label>
                          )}
                          {out && (
                            <div className="bk-strip" data-tone={out.status === "failed" ? "warn" : "ok"} role="status">
                              <StudioIcon name={out.status === "running" ? "loading" : out.status === "failed" ? "warning" : "check"} />
                              <span>{out.status === "running" ? t("sync.running") : t(RESULT_LABEL[out.status])}{out.why ? t("sync.cause_line", { why: out.why }) : ""}</span>
                            </div>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                </>
              )}
            </>
          )}
        </div>
        <footer>
          <button type="button" className="ns-cancel" data-action="sync.cancel" onClick={onClose}>{t("common.cancel")}</button>
          <button type="button" className="btn" data-primary data-action="sync.apply" disabled={sync.running || chosen.length === 0 || !!sync.refused} onClick={() => void sync.apply()}>
            {t("sync.apply_n", { n: chosen.length })}
          </button>
        </footer>
      </div>
    </div>,
    document.body,
  );
}
