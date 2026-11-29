// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import "./testkit";
import { Remotes } from "./Remotes";
import type { HubPort } from "../port/hub";
import type { RemoteHost, RemoteHostEdit } from "../port/remote";

afterEach(cleanup);

const host: RemoteHost = {
  name: "gpu-box", target: "ada@10.0.0.4", status: "idle", workspaces: [],
};

function draw(saveRemoteHost = vi.fn(async (_entry: RemoteHostEdit): Promise<RemoteHost[]> => [])) {
  const hub = {
    remoteHosts: async () => [host],
    remoteCandidates: async () => [],
    wslDistros: async () => ({ available: false, distros: [] }),
    saveRemoteHost,
  } as unknown as HubPort;
  render(<Remotes hub={hub} onError={() => {}} />);
  return saveRemoteHost;
}

// The switch beside a row decides whether the machine is dialed at all. It is the
// row's only switch: whether the rail lists it is a separate preference, and a
// separate row action, because that one commits on click while a control inside
// the edit form would only commit on Save.
describe("the menu item that turns a machine off", () => {
  it("saves the whole row with the flag flipped", async () => {
    const save = draw();
    await userEvent.click(await screen.findByRole("button", { name: /^更多：/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "停用这台主机" }));
    await waitFor(() => expect(save).toHaveBeenCalled());
    const entry = save.mock.calls[0][0] as RemoteHostEdit;
    expect(entry.name).toBe("gpu-box");
    expect(entry.disabled).toBe(true);
  });

  it("keeps the hide preference to one control, out of the edit form", async () => {
    draw();
    await userEvent.click(await screen.findByRole("button", { name: /^更多：/ }));
    expect(document.querySelectorAll('[data-action="remote.hide"]')).toHaveLength(1);
  });
});

describe("a machine card", () => {
  it("names the link in one status pill and offers the next step on the card, not a switch", async () => {
    draw();
    await screen.findByText("gpu-box");
    expect(document.querySelector(".rmtrow .st")?.getAttribute("data-state")).toBe("idle");
    expect(document.querySelectorAll('.rmtrow > .rmtside [data-action="remote.probe"]')).toHaveLength(1);
    expect(screen.queryByRole("switch")).toBeNull();
  });

  it("puts the add button above the list", async () => {
    draw();
    await screen.findByText("gpu-box");
    const add = document.querySelector(".rmthead .rmtadd");
    expect(add).not.toBeNull();
    expect(document.querySelectorAll(".rmtbook > .rmtadd")).toHaveLength(0);
  });
});

describe("the machines found in ~/.ssh/config", () => {
  it("adds every one of them from one button, each through the ssh config", async () => {
    const saveRemoteHost = vi.fn(async (_entry: RemoteHostEdit): Promise<RemoteHost[]> => []);
    const hub = {
      remoteHosts: async () => [host],
      remoteCandidates: async () => ["attic", "old-nas"],
      wslDistros: async () => ({ available: false, distros: [] }),
      saveRemoteHost,
    } as unknown as HubPort;
    render(<Remotes hub={hub} onError={() => {}} />);
    await userEvent.click(await screen.findByRole("button", { name: "全部添加" }));
    await waitFor(() => expect(saveRemoteHost).toHaveBeenCalledTimes(2));
    expect(saveRemoteHost.mock.calls.map(([e]) => [e.name, e.useSSHConfig])).toEqual([["attic", true], ["old-nas", true]]);
  });
});

// Sync dials the host's own kernel: an open pane's port when one is there,
// otherwise the dial that opens one, and this machine's settings port beside it.
describe("the sync entry on a settings host row", () => {
  const port = {
    syncInventory: async () => ({
      categories: [{ category: "provider", items: [{ id: "deepseek", name: "deepseek", scope: "user", fingerprint: "p-1", summary: "openai", hasCredential: false }] }],
    }),
  };

  function drawSync(runtimes: unknown[]) {
    const pane = { id: "r1", base: "/rt/r1", host: "gpu-box", root: "/srv", name: "srv" };
    const hub = {
      remoteHosts: async () => [host],
      remoteCandidates: async () => [],
      wslDistros: async () => ({ available: false, distros: [] }),
      runtimes: async () => runtimes,
      openRemote: vi.fn(async () => pane),
      portFor: vi.fn(() => port),
      machinePort: vi.fn(() => port),
    } as unknown as HubPort;
    render(<Remotes hub={hub} onError={() => {}} />);
    return { openRemote: hub.openRemote as ReturnType<typeof vi.fn>, portFor: hub.portFor as ReturnType<typeof vi.fn> };
  }

  it("keeps the row's own items, opens the four kinds and dials the host when no pane is open", async () => {
    const { openRemote, portFor } = drawSync([]);
    await userEvent.click(await screen.findByRole("button", { name: /^更多：/ }));
    expect(screen.getByRole("menuitem", { name: "编辑" })).toBeTruthy();
    await userEvent.click(screen.getByRole("menuitem", { name: "同步" }));
    const kinds = screen.getByRole("menu", { name: "同步" });
    for (const label of ["供应商", "Skill", "MCP", "插件"]) expect(kinds.textContent).toContain(label);
    await userEvent.click(screen.getByRole("menuitem", { name: "供应商" }));
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(openRemote).toHaveBeenCalledWith({ host: "gpu-box" });
    expect(portFor).toHaveBeenCalled();
  });

  it("reuses an open pane's port and dials nothing", async () => {
    const pane = { id: "r9", base: "/rt/r9", host: "gpu-box", root: "/srv", name: "srv" };
    const { openRemote } = drawSync([pane]);
    await userEvent.click(await screen.findByRole("button", { name: /^更多：/ }));
    await userEvent.click(screen.getByRole("menuitem", { name: "同步" }));
    await userEvent.click(screen.getByRole("menuitem", { name: "Skill" }));
    await screen.findByRole("dialog", { name: "与 gpu-box 同步" });
    expect(openRemote).not.toHaveBeenCalled();
  });
});
