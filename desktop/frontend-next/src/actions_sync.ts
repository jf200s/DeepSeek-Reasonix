import type { UIAction } from "./actions";

export const SYNC_ACTIONS: UIAction[] = [
  // The sync dialog's rows are choices about one transfer; apply is the kernel
  // mutation, answered per item, like a backup restore.
  { id: "sync.categories", kind: "view", target: "entity", proof: "interaction" },
  { id: "sync.open", kind: "view", target: "entity", proof: "interaction" },
  { id: "sync.reload", kind: "repeatable", target: "none", proof: "interaction" },
  { id: "sync.direction", kind: "view", target: "none", proof: "interaction" },
  { id: "sync.pick-all", kind: "view", target: "none", proof: "interaction" },
  { id: "sync.pick", kind: "view", target: "entity", proof: "interaction" },
  { id: "sync.decide", kind: "view", target: "entity", proof: "interaction" },
  { id: "sync.credential", kind: "view", target: "entity", proof: "interaction" },
  { id: "sync.cancel", kind: "view", target: "none", proof: "interaction" },
  { id: "sync.apply", kind: "kernel-mutation", target: "none", proof: "interaction" },
];
