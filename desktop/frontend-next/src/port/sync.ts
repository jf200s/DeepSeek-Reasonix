// Configuration sync between two kernels, each serving the same three routes.
// The desktop orchestrates: it reads both inventories, exports each picked item
// from the source, and applies it to the target, whose fingerprint is sent back
// as expectedFingerprint so a target that moved mid-flight refuses (stale).
export type SyncCategory = "provider" | "skill" | "mcp" | "plugin";

// One syncable thing as one machine holds it. fingerprint covers the content a
// sync would move, so equal fingerprints mean nothing to do, and different ones
// are the only case that needs a person's decision.
export interface SyncItem {
  id: string;
  name: string;
  scope: string;
  fingerprint: string;
  summary: string;
  hasCredential: boolean;
}

export interface SyncCategoryView {
  category: SyncCategory;
  items: SyncItem[];
}

export interface SyncInventory {
  categories: SyncCategoryView[];
}

export interface SyncExportRequest {
  category: SyncCategory;
  ids: string[];
  includeCredentials: boolean;
}

// The payload carries the CONFIG entry, not the panel's view of it. The config
// structs carry no json tags, so the keys are the Go field names — PascalCase,
// unlike the camelCase views in ./provider and ./mcp, which cannot round-trip
// what a config needs. A provider entry moves with its APIKeyEnv variable name,
// never a key value; the credential rides `credential` when the export asked.
export interface SyncProviderPricing {
  CacheHit: number;
  Input: number;
  Output: number;
  Currency: string;
  SourceURL: string;
  Checked: string;
}

export interface SyncProviderModelOverride {
  ReasoningProtocol: string;
  SupportedEfforts: string[] | null;
  DefaultEffort: string;
  Vision: boolean | null;
  ContextWindow: number;
  MaxOutputTokens: number;
}

export interface SyncProviderConfig {
  Name: string;
  DisplayName: string;
  Kind: string;
  BaseURL: string;
  ChatURL: string;
  RequestURL: string;
  Model: string;
  Models: string[] | null;
  ModelAliases: Record<string, string> | null;
  HideModelPrefix: boolean;
  ModelsURL: string;
  Default: string;
  APIKeyEnv: string;
  PresetID: string;
  PresetVersion: number;
  Headers: Record<string, string> | null;
  ExtraBody: Record<string, unknown> | null;
  AuthHeader: boolean;
  ResponsesMode: string;
  ResponsesStateful: boolean | null;
  BalanceFormat: string;
  BalanceURL: string;
  ContextWindow: number;
  MaxOutputTokens: number;
  PerseverationRetries: number | null;
  Price: SyncProviderPricing | null;
  Prices: Record<string, SyncProviderPricing | null> | null;
  BillingCurrency: string;
  BillingMode: string;
  Thinking: string;
  Effort: string;
  Vision: boolean;
  VisionModels: string[] | null;
  VideoModels: string[] | null;
  VideoProtocol: string;
  VisionDetail: string;
  WebSearch: boolean | null;
  ReasoningProtocol: string;
  SupportedEfforts: string[] | null;
  DefaultEffort: string;
  ModelOverrides: Record<string, SyncProviderModelOverride> | null;
  NoProxy: boolean;
  CacheTTLMinutes: number;
  IdleTimeoutSeconds: number;
}

export interface SyncMcpConfig {
  Name: string;
  Type: string;
  Command: string;
  Args: string[] | null;
  Env: Record<string, string> | null;
  URL: string;
  Headers: Record<string, string> | null;
  DisabledTools: string[] | null;
  StartupTimeoutSeconds: number;
  CallTimeoutSeconds: number;
  ToolTimeoutSeconds: Record<string, number> | null;
  OAuthAllowMissingPKCEMetadata: boolean;
  Concurrency: string;
  AutoStart: boolean | null;
  Load: string;
  Tier: string;
}

export interface SyncProviderPayload {
  entry: SyncProviderConfig;
  credential?: string;
}

export interface SyncSkillPayload {
  content: string;
}

export interface SyncMcpPayload {
  entry: SyncMcpConfig;
}

export interface SyncPluginFile {
  path: string;
  data: string;
}

export interface SyncPluginPayload {
  version: string;
  digest: string;
  files: SyncPluginFile[];
}

// Exactly one payload field is present, matching the category.
export interface SyncItemPayload {
  id: string;
  name: string;
  scope: string;
  fingerprint: string;
  provider?: SyncProviderPayload;
  skill?: SyncSkillPayload;
  mcp?: SyncMcpPayload;
  plugin?: SyncPluginPayload;
}

export interface SyncExportPayload {
  category: SyncCategory;
  items: SyncItemPayload[];
}

export interface SyncApplyRequest {
  category: SyncCategory;
  items: SyncApplyItem[];
}

export interface SyncApplyItem {
  payload: SyncItemPayload;
  decision: "overwrite" | "skip";
  expectedFingerprint: string;
}

export interface SyncApplyItemResult {
  id: string;
  status: "applied" | "updated" | "skipped" | "failed";
  cause?: "stale" | "skipped_by_user" | "unchanged" | "";
  detail?: string;
}

export interface SyncApplyResult {
  category: SyncCategory;
  items: SyncApplyItemResult[];
}
