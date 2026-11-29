import { MockWorkspace } from "./mock_workspace";
import { HttpError } from "./port";
import type { SyncApplyItem, SyncApplyResult, SyncCategory, SyncExportPayload, SyncExportRequest, SyncInventory, SyncItemPayload, SyncMcpConfig, SyncProviderConfig } from "./sync";

// The demo entry carries the config wire shape (Go field names), not the
// panel's camelCase view of a running provider.
const FIXTURE_PROVIDER: SyncProviderConfig = {
  Name: "deepseek", DisplayName: "", Kind: "openai", BaseURL: "https://api.deepseek.com", ChatURL: "", RequestURL: "",
  Model: "", Models: ["deepseek-chat"], ModelAliases: null, HideModelPrefix: false, ModelsURL: "", Default: "deepseek-chat",
  APIKeyEnv: "DEEPSEEK_API_KEY", PresetID: "", PresetVersion: 0, Headers: null, ExtraBody: null, AuthHeader: false,
  ResponsesMode: "", ResponsesStateful: null, BalanceFormat: "", BalanceURL: "", ContextWindow: 0, MaxOutputTokens: 0,
  PerseverationRetries: null, Price: null, Prices: null, BillingCurrency: "", BillingMode: "", Thinking: "", Effort: "",
  Vision: false, VisionModels: null, VideoModels: null, VideoProtocol: "", VisionDetail: "", WebSearch: null,
  ReasoningProtocol: "", SupportedEfforts: null, DefaultEffort: "", ModelOverrides: null, NoProxy: false,
  CacheTTLMinutes: 0, IdleTimeoutSeconds: 0,
};

const FIXTURE_MCP: SyncMcpConfig = {
  Name: "docs", Type: "stdio", Command: "npx", Args: ["-y", "docs-server"], Env: null, URL: "", Headers: null,
  DisabledTools: null, StartupTimeoutSeconds: 0, CallTimeoutSeconds: 0, ToolTimeoutSeconds: null,
  OAuthAllowMissingPKCEMetadata: false, Concurrency: "", AutoStart: null, Load: "", Tier: "",
};

// The demo kernel answers for one item per category, so the sync dialog has a
// row to draw in a tree with no second machine behind it. Both sides this hub
// dials answer from the same table, which reads as everything already in sync.
const FIXTURES: Record<SyncCategory, { id: string; name: string; scope: string; fingerprint: string; summary: string; hasCredential: boolean; payload: Omit<SyncItemPayload, "id" | "name" | "scope" | "fingerprint"> }[]> = {
  provider: [{ id: "deepseek", name: "deepseek", scope: "user", fingerprint: "p-1", summary: "openai https://api.deepseek.com", hasCredential: true, payload: { provider: { entry: FIXTURE_PROVIDER } } }],
  skill: [{ id: "commit-notes", name: "commit-notes", scope: "user", fingerprint: "s-1", summary: "Git commit message drafting", hasCredential: false, payload: { skill: { content: "---\nname: commit-notes\n---\n" } } }],
  mcp: [{ id: "docs", name: "docs", scope: "user", fingerprint: "m-1", summary: "stdio npx -y docs-server", hasCredential: false, payload: { mcp: { entry: FIXTURE_MCP } } }],
  plugin: [{ id: "theme-dusk", name: "theme-dusk", scope: "user", fingerprint: "g-1", summary: "0.2.0", hasCredential: false, payload: { plugin: { version: "0.2.0", digest: "demo", files: [{ path: "plugin.json", data: "{}" }] } } }],
};

const item = (category: SyncCategory, id: string) => FIXTURES[category].find((entry) => entry.id === id);

export class MockSync extends MockWorkspace {
  async syncInventory(): Promise<SyncInventory> {
    return {
      categories: (Object.keys(FIXTURES) as SyncCategory[]).map((category) => ({
        category,
        items: FIXTURES[category].map(({ payload: _payload, ...rest }) => rest),
      })),
    };
  }

  async syncExport(req: SyncExportRequest): Promise<SyncExportPayload> {
    return {
      category: req.category,
      items: req.ids.map((id) => {
        const found = item(req.category, id);
        // The same code the kernel refuses an id neither side listed with.
        if (!found) throw new HttpError(409, "no such sync item: " + id, { code: "sync.unknown_item", error: "unknown item" });
        return { id: found.id, name: found.name, scope: found.scope, fingerprint: found.fingerprint, ...found.payload };
      }),
    };
  }

  async syncApply(req: { category: SyncCategory; items: SyncApplyItem[] }): Promise<SyncApplyResult> {
    return {
      category: req.category,
      items: req.items.map(({ payload, decision }) => ({
        id: payload.id,
        status: decision === "skip" ? "skipped" : "applied",
        cause: decision === "skip" ? "skipped_by_user" : "",
      })),
    };
  }
}
