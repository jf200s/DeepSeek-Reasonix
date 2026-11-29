// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import "./testkit";
import { RemoteProjectMenu } from "./RemoteProjectMenu";

afterEach(cleanup);

function draw(onSync?: (category: "provider" | "skill" | "mcp" | "plugin") => void) {
  const onRefresh = vi.fn();
  render(<RemoteProjectMenu name="alpha" root="/work/alpha" host="gpu-box" busy={false} onRefresh={onRefresh} onSync={onSync} />);
  return { onSync, onRefresh };
}

const open = async () => {
  await userEvent.click(screen.getByRole("button", { name: "项目操作：alpha · gpu-box" }));
};

describe("the sync entry in a remote project's menu", () => {
  it("keeps the menu's own items beside the second level of kinds", async () => {
    draw(vi.fn());
    await open();
    expect(screen.getByRole("menuitem", { name: "刷新 gpu-box 上的会话" })).toBeTruthy();
    expect(screen.queryByRole("menu", { name: "同步" })).toBeNull();
    await userEvent.click(screen.getByRole("menuitem", { name: "同步" }));
    const kinds = screen.getByRole("menu", { name: "同步" });
    for (const label of ["供应商", "Skill", "MCP", "插件"]) expect(kinds.textContent).toContain(label);
    // The first panel stays put while its second level is open.
    expect(screen.getByRole("menuitem", { name: "刷新 gpu-box 上的会话" })).toBeTruthy();
  });

  it("hands the picked kind over and closes both panels", async () => {
    const onSync = vi.fn();
    draw(onSync);
    await open();
    await userEvent.click(screen.getByRole("menuitem", { name: "同步" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "供应商" }));
    expect(onSync).toHaveBeenCalledWith("provider");
    expect(screen.queryByRole("menu", { name: "同步" })).toBeNull();
    expect(screen.queryByRole("menu", { name: "项目操作" })).toBeNull();
  });

  it("leaves the entry out for a caller that offers no sync", async () => {
    draw();
    await open();
    expect(screen.queryByRole("menuitem", { name: "同步" })).toBeNull();
  });
});
