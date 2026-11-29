import type { SyncApplyRequest, SyncApplyResult, SyncCategory, SyncExportPayload, SyncExportRequest, SyncInventory } from "./sync";
import { SseFeedback } from "./sse_feedback";

export class SseSync extends SseFeedback {
  syncInventory(categories?: SyncCategory[]) {
    const q = categories?.length ? "?categories=" + encodeURIComponent(categories.join(",")) : "";
    return this.get<SyncInventory>("/sync/inventory" + q);
  }

  syncExport(req: SyncExportRequest) {
    return this.post0<SyncExportPayload>("/sync/export", req);
  }

  syncApply(req: SyncApplyRequest) {
    return this.post0<SyncApplyResult>("/sync/apply", req);
  }
}
