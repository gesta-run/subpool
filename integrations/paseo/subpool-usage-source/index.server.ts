import type { PluginServerContext } from "@getpaseo/plugin/server";
import { discover, fetchUsage, inputSchema } from "./server/usage";

export default function contribute(server: PluginServerContext) {
  server.registerUsageSource({
    id: "subpool",
    label: "Subpool",
    icon: "icon.svg",
    provider: "codex",
    providers: ["codex"],
    locatorEnvKeys: ["CODEX_HOME", "SUBPOOL_API_BASE", "SUBPOOL_API_KEY"],
    input: inputSchema,
    discover: (scope) => discover(scope),
    fetch: fetchUsage,
  });
  return () => {};
}
