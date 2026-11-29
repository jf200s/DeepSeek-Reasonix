import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../i18n";
import { reason, say } from "../i18n/kernel";
import type { AgentPort, SyncApplyItemResult, SyncCategory, SyncInventory, SyncItem } from "../port/port";
import { HttpError } from "../port/port";
import { pushNote } from "../state/toasts";

export type SyncDirection = "pull" | "push";

// What one row can be: the source has it and the target does not, both sides
// hold it identically, or both hold it differently. Only the first and the last
// can move.
export type SyncRowKind = "syncable" | "same" | "conflict";

export interface SyncRow extends SyncItem {
  kind: SyncRowKind;
  // Only a conflict row asks the person; it defaults to leaving the target's copy.
  decision: "overwrite" | "skip";
}

// The live answer for one picked row, from the moment it is sent.
export interface SyncItemState {
  status: "running" | "applied" | "updated" | "skipped" | "failed";
  why?: string;
}

// Refusals these routes answer with. say() words the code when this build
// carries it (i18n/kernel.ts); the family's own sentence covers a window
// between builds, where otherwise only the kernel's English log line would show.
const SYNC_REFUSALS: Record<string, string> = {
  "sync.bad_category": "sync.bad_category",
  "sync.unknown_item": "sync.unknown_item",
  "sync.stale_target": "sync.stale_target",
  "sync.export_failed": "sync.export_failed",
  "sync.apply_failed": "sync.apply_failed",
};

/** Words a failure of this feature's calls. A 404 is an older kernel missing
 *  the whole route family — the far machine's version, not this request. */
export function syncRefusal(e: unknown): string {
  if (e instanceof HttpError) {
    if (e.status === 404) return t("sync.unsupported_remote");
    const code = e.reason?.code ?? "";
    if (code && SYNC_REFUSALS[code] && e.reason) return say(e.reason, t(SYNC_REFUSALS[code]));
  }
  return reason(e);
}

/** The sentence a result explains itself with: the kernel's detail first, then
 *  the cause the wire names. Empty is a result that says nothing more. */
export function syncCause(result: SyncApplyItemResult): string {
  if (result.detail) return result.detail;
  if (result.cause === "stale") return t("sync.cause_stale");
  if (result.cause === "skipped_by_user") return t("sync.cause_skipped");
  if (result.cause === "unchanged") return t("sync.cause_unchanged");
  return "";
}

// Writing to a kernel (and exporting a credential from one) is gated behind the
// provider-edit grant; a 403 is that server saying its settings are read-only
// for this connection — a refusal of the run, not a per-item failure.
export const syncEditRefused = (e: unknown): string =>
  e instanceof HttpError && e.reason?.code === "sync.editing_disabled" ? syncRefusal(e) : "";

/** Both inventories read once; the rows re-derive from the pair it already
 *  holds whenever the direction turns, and only apply talks to the ports again. */
export function useSync(remote: AgentPort, local: AgentPort, category: SyncCategory) {
  const [remoteInventory, setRemoteInventory] = useState<SyncInventory | null>(null);
  const [localInventory, setLocalInventory] = useState<SyncInventory | null>(null);
  const [reading, setReading] = useState<"loading" | "ready" | "failed">("loading");
  const [loadError, setLoadError] = useState("");
  const [direction, setDirection] = useState<SyncDirection>("pull");
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [overridden, setOverridden] = useState<Map<string, "overwrite" | "skip">>(new Map());
  const [credentials, setCredentials] = useState<Set<string>>(new Set());
  const [results, setResults] = useState<Map<string, SyncItemState>>(new Map());
  const [running, setRunning] = useState(false);
  // The sentence a read-only server answered the run with; it holds until the
  // direction turns or the inventories are read again.
  const [refused, setRefused] = useState("");
  const generation = useRef(0);

  const load = useCallback(() => {
    const current = ++generation.current;
    setReading("loading");
    setLoadError("");
    setRefused("");
    Promise.all([remote.syncInventory([category]), local.syncInventory([category])])
      .then(([from, to]) => {
        if (current !== generation.current) return;
        setRemoteInventory(from);
        setLocalInventory(to);
        setReading("ready");
      })
      .catch((e) => {
        if (current !== generation.current) return;
        setLoadError(syncRefusal(e));
        setReading("failed");
      });
  }, [remote, local, category]);
  useEffect(load, [load]);

  const of = useCallback(
    (inventory: SyncInventory | null) => inventory?.categories.find((view) => view.category === category)?.items ?? [],
    [category],
  );

  // The source's items, each against the target's copy if it holds one: what
  // only the target holds has nothing this direction moves, and turning the
  // direction re-derives all of it from these two inventories.
  const rows = useMemo<SyncRow[]>(() => {
    const source = direction === "pull" ? remoteInventory : localInventory;
    const target = new Map(of(direction === "pull" ? localInventory : remoteInventory).map((item) => [item.id, item]));
    return of(source).map((item) => {
      const other = target.get(item.id);
      const kind: SyncRowKind = !other ? "syncable" : other.fingerprint === item.fingerprint ? "same" : "conflict";
      return { ...item, kind, decision: kind === "conflict" ? "skip" : "overwrite" };
    });
  }, [direction, remoteInventory, localInventory, of]);

  // The target's fingerprint is the stale guard: apply refuses unless the target
  // still holds exactly what this dialog read. Absent is "" — nothing to be stale against.
  const fingerprints = useMemo(() => {
    const target = direction === "pull" ? localInventory : remoteInventory;
    return new Map(of(target).map((item) => [item.id, item.fingerprint]));
  }, [direction, remoteInventory, localInventory, of]);

  const turn = (to: SyncDirection) => {
    if (to === direction) return;
    setDirection(to);
    // What was picked belonged to one direction's rows; the other side's rows
    // are a different list, so the answers start over rather than half-carrying.
    setPicked(new Set());
    setOverridden(new Map());
    setCredentials(new Set());
    setResults(new Map());
    setRefused("");
  };

  const pick = (id: string) =>
    setPicked((held) => {
      const next = new Set(held);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  // Select-all states what each row should become, so rows already picked are
  // left alone by an add and rows already clear by a remove.
  const pickAll = (ids: string[], on: boolean) =>
    setPicked((held) => {
      const next = new Set(held);
      for (const id of ids) { if (on) next.add(id); else next.delete(id); }
      return next;
    });

  const decide = (id: string, decision: "overwrite" | "skip") =>
    setOverridden((held) => new Map(held).set(id, decision));

  const markCredential = (id: string) =>
    setCredentials((held) => {
      const next = new Set(held);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  // One item at a time: export from the source, apply to the target. The rows
  // fill in as each answers, so a long list shows where the run stands. A
  // read-only server ends the run at the first refusal — every later write
  // would answer the same way.
  const apply = useCallback(async () => {
    if (running || picked.size === 0) return;
    const source = direction === "pull" ? remote : local;
    const target = direction === "pull" ? local : remote;
    const chosen = rows.filter((row) => picked.has(row.id));
    setRunning(true);
    const tally = { applied: 0, updated: 0, skipped: 0, failed: 0 };
    for (const row of chosen) {
      setResults((held) => new Map(held).set(row.id, { status: "running" }));
      try {
        const exported = await source.syncExport({ category, ids: [row.id], includeCredentials: credentials.has(row.id) });
        const payload = exported.items[0];
        if (!payload) throw new Error("sync export answered no item for " + row.id);
        const decision = overridden.get(row.id) ?? row.decision;
        const answered = await target.syncApply({
          category,
          items: [{ payload, decision, expectedFingerprint: fingerprints.get(row.id) ?? "" }],
        });
        const out: SyncApplyItemResult | undefined = answered.items.find((item) => item.id === row.id) ?? answered.items[0];
        if (!out) throw new Error("sync apply answered no result for " + row.id);
        if (out.status === "applied") tally.applied++;
        else if (out.status === "updated") tally.updated++;
        else if (out.status === "skipped") tally.skipped++;
        else tally.failed++;
        setResults((held) => new Map(held).set(row.id, { status: out.status, why: syncCause(out) }));
      } catch (e) {
        tally.failed++;
        const why = syncEditRefused(e) || syncRefusal(e);
        setResults((held) => new Map(held).set(row.id, { status: "failed", why }));
        const refused = syncEditRefused(e);
        if (refused) {
          setRefused(refused);
          break;
        }
      }
    }
    setRunning(false);
    pushNote(t("sync.done_note", tally));
  }, [running, picked, rows, direction, remote, local, category, credentials, overridden, fingerprints]);

  return {
    reading, loadError, reload: load,
    direction, turn, rows, fingerprints,
    picked, pick, pickAll, overridden, decide, credentials, markCredential,
    results, running, apply, refused,
  };
}
