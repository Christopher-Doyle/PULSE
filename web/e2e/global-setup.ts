import { request, type FullConfig } from "@playwright/test";

export const DEMO_STATE = "test-results/demo-session.json";

// Every test shares one demo session. The server limits how many demo
// sessions one address can start, and each fresh browser context would
// otherwise start its own.
export default async function globalSetup(config: FullConfig) {
  const baseURL = config.projects[0]?.use.baseURL;
  const ctx = await request.newContext({ baseURL });
  const res = await ctx.get("/api/v1/auth/session");
  if (!res.ok()) throw new Error(`demo session: HTTP ${res.status()}`);
  await ctx.storageState({ path: DEMO_STATE });
  await ctx.dispose();
}
