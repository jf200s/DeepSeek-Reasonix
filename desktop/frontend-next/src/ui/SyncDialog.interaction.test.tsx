// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import "./testkit";
import { SyncDialog } from "./SyncDialog";
import { HttpError } from "../port/http_error";
import type { AgentPort, SyncApplyRequest, SyncExportRequest, SyncInventory, SyncItem } from "../port/port";
import { clearToasts, readToasts } from "../state/toasts";

afterEach(cleanup);
beforeEach(() => clearToasts());

const item = (id: string, fingerprint: string, over: Partial<SyncItem> = {}): SyncItem =>
  ({ id, name: id, scope: "user", fingerprint, summary: `${id} summary`, hasCredential: false, ...over });

// Remote holds alpha alone, local holds delta alone, gamma differs by its
// fingerprint, beta's copies agree. Every row kind the dialog derives has a case.
function inventories(): { remote: SyncInventory; local: SyncInventory } {
  return {
    remote: { categories: [{ category: "provider", items: [item("alpha", "1", { hasCredential: true }), item("beta", "2"), item("gamma", "3")] }] },
    local: { categories: [{ category: "provider", items: [item("beta", "2"), item("delta", "4"), item("gamma", "9")] }] },
  };
}

function draw(failInventory = false) {
  const { remote, local } = inventories();
  const applied = async (req: SyncApplyRequest) => ({
    category: req.category,
    items: req.items.map(({ payload }) => ({ id: payload.id, status: "applied", cause: "" })),
  });
  let reads = 0;
  const source = {
    syncInventory: vi.fn(async (): Promise<SyncInventory> => {
      reads++;
      // The first read fails when asked to, so the retry button has a working
      // read to offer.
      if (failInventory && reads === 1) throw new HttpError(404, "/sync/inventory: 404", undefined, false);
      return remote;
    }),
    syncExport: vi.fn(async (req: SyncExportRequest) => ({
      category: req.category,
      items: req.ids.map((id) => ({ id, name: id, scope: "user", fingerprint: "1", skill: { content: "moved" } })),
    })),
    syncApply: vi.fn(async (): Promise<never> => undefined as never),
  };
  const target = {
    syncInventory: vi.fn(async (): Promise<SyncInventory> => local),
    syncExport: source.syncExport,
    syncApply: vi.fn(applied),
  };
  const onClose = vi.fn();
  render(
    <SyncDialog remote={source as unknown as AgentPort} local={target as unknown as AgentPort} category="provider" host="gpu-box" onClose={onClose} />,
  );
  return { source, target, onClose, applied };
}

const allBox = () => document.querySelector<HTMLInputElement>('[data-action="sync.pick-all"]');
const rowOf = (id: string) => screen.getByText(id).closest("li")!;

describe("the sync dialog's rows", () => {
  it("derives each row from the two inventories and leaves an identical one out of the work", async () => {
    draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(screen.getByText("alpha summary")).toBeTruthy();
    expect(rowOf("alpha").getAttribute("data-kind")).toBe("syncable");
    expect(rowOf("alpha").textContent).toContain("仅远端");
    expect(rowOf("beta").getAttribute("data-kind")).toBe("same");
    expect(rowOf("beta").textContent).toContain("无需同步");
    expect((rowOf("beta").querySelector("input[type=checkbox]") as HTMLInputElement).disabled).toBe(true);
    expect(rowOf("gamma").getAttribute("data-kind")).toBe("conflict");
    expect(rowOf("gamma").textContent).toContain("冲突");
    // What only the target holds is not a pull's row: nothing on the source moves it.
    expect(screen.queryByText("delta")).toBeNull();
  });

  it("is indeterminate while part of the movable rows is picked, and select-all takes the movable ones", async () => {
    draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(allBox()!.indeterminate).toBe(false);
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    expect(allBox()!.indeterminate).toBe(true);
    expect(allBox()!.checked).toBe(false);
    await userEvent.click(allBox()!);
    expect(allBox()!.checked).toBe(true);
    expect((screen.getByRole("checkbox", { name: /gamma/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.getByRole("button", { name: "应用 2 项" })).toBeTruthy();
  });

  it("defaults a conflict to leaving the target's copy, and takes the other answer on request", async () => {
    const { target } = draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(rowOf("gamma").querySelector('[role=radio][aria-checked="true"]')?.textContent).toBe("跳过");
    await userEvent.click(rowOf("gamma").querySelector('[role=radio]')!);
    expect(rowOf("gamma").querySelector('[role=radio][aria-checked="true"]')?.textContent).toBe("覆盖");
    await userEvent.click(screen.getByRole("checkbox", { name: /gamma/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 1 项" }));
    await waitFor(() => expect(target.syncApply).toHaveBeenCalled());
    const appliedCall = target.syncApply.mock.calls[0][0] as SyncApplyRequest;
    expect(appliedCall.items[0].decision).toBe("overwrite");
    // The stale guard is the target's own current fingerprint, not the source's.
    expect(appliedCall.items[0].expectedFingerprint).toBe("9");
  });

  it("pulls from the remote port and applies to the local one, one item per call", async () => {
    const { source, target } = draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    await userEvent.click(screen.getByRole("checkbox", { name: /gamma/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 2 项" }));
    await waitFor(() => expect(source.syncExport).toHaveBeenCalledTimes(2));
    expect(target.syncApply).toHaveBeenCalledTimes(2);
    expect((source.syncExport.mock.calls[0][0] as SyncExportRequest).ids).toEqual(["alpha"]);
    expect(target.syncApply.mock.calls.every((call) => (call[0] as SyncApplyRequest).items.length === 1)).toBe(true);
    await waitFor(() => expect(rowOf("alpha").textContent).toContain("已应用"));
    expect(rowOf("gamma").textContent).toContain("已应用");
    expect(readToasts().some((toast) => toast.text.includes("同步完成"))).toBe(true);
  });

  it("re-derives the rows from the inventories it already holds when the direction turns", async () => {
    const { source, target } = draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await userEvent.click(screen.getByRole("radio", { name: "推送到远程" }));
    // A turn re-derives; neither port is read again.
    expect(source.syncInventory).toHaveBeenCalledTimes(1);
    expect(target.syncInventory).toHaveBeenCalledTimes(1);
    expect(screen.queryByText("alpha")).toBeNull();
    expect(rowOf("delta").textContent).toContain("仅本地");
    expect((rowOf("delta").querySelector("input[type=checkbox]") as HTMLInputElement).disabled).toBe(false);
    expect(rowOf("beta").textContent).toContain("无需同步");
    // A turn starts the answers over rather than carrying the pull's picks.
    expect(allBox()!.checked).toBe(false);
  });

  it("carries a credential only when the row asks for it", async () => {
    const { source } = draw();
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(screen.getByRole("checkbox", { name: "含密钥" })).toBeTruthy();
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 1 项" }));
    await waitFor(() => expect(source.syncExport).toHaveBeenCalled());
    expect((source.syncExport.mock.calls[0][0] as SyncExportRequest).includeCredentials).toBe(false);
    await userEvent.click(screen.getByRole("checkbox", { name: "含密钥" }));
    await userEvent.click(screen.getByRole("button", { name: "应用 1 项" }));
    await waitFor(() => expect(source.syncExport).toHaveBeenCalledTimes(2));
    expect((source.syncExport.mock.calls[1][0] as SyncExportRequest).includeCredentials).toBe(true);
  });

  it("words a failed item with what the target answered", async () => {
    const { target, applied } = draw();
    // The local target refuses gamma as stale; the coded refusal is worded by
    // the family's own sentence when this build carries no kernel wording for it.
    target.syncApply.mockImplementation(async (req: SyncApplyRequest) => {
      if (req.items[0]?.payload.id === "gamma") throw new HttpError(409, "target moved", { code: "sync.stale_target", error: "" });
      return applied(req);
    });
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 1 项" }));
    await waitFor(() => expect(rowOf("alpha").textContent).toContain("已应用"));
    await userEvent.click(screen.getByRole("checkbox", { name: /gamma/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 2 项" }));
    await waitFor(() => expect(rowOf("gamma").getAttribute("data-status")).toBe("failed"));
    expect(rowOf("gamma").textContent).toContain("这一项在写入前又被目标机器改动");
  });

  it("skips by the user's own choice and says so", async () => {
    const { target } = draw();
    target.syncApply.mockImplementation(async (req: SyncApplyRequest) => ({
      category: req.category,
      items: req.items.map(({ payload }) => ({ id: payload.id, status: "skipped", cause: "skipped_by_user" })),
    }));
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 1 项" }));
    await waitFor(() => expect(rowOf("alpha").getAttribute("data-status")).toBe("skipped"));
    expect(rowOf("alpha").textContent).toContain("已跳过");
    expect(rowOf("alpha").textContent).toContain("按你的选择跳过");
  });

  it("stops at a read-only server, says so, and takes the apply button away", async () => {
    const { target, applied } = draw();
    target.syncApply.mockImplementation(async (req: SyncApplyRequest) => {
      if (req.items[0]?.payload.id === "gamma") throw new HttpError(403, "settings are read-only", { code: "sync.editing_disabled", error: "" });
      return applied(req);
    });
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await userEvent.click(screen.getByRole("checkbox", { name: /alpha/ }));
    await userEvent.click(screen.getByRole("checkbox", { name: /gamma/ }));
    await userEvent.click(screen.getByRole("button", { name: "应用 2 项" }));
    await waitFor(() => expect(screen.getByText("这台服务器未开放配置编辑")).toBeTruthy());
    expect(rowOf("gamma").getAttribute("data-status")).toBe("failed");
    expect((screen.getByRole("button", { name: "应用 2 项" }) as HTMLButtonElement).disabled).toBe(true);
    expect(target.syncApply).toHaveBeenCalledTimes(2);
  });

  it("words a remote that predates the routes as one sentence and offers the read again", async () => {
    draw(true);
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    await waitFor(() => expect(screen.getByText("远程主机版本不支持同步")).toBeTruthy());
    await userEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(screen.getByText("alpha")).toBeTruthy());
  });
});
