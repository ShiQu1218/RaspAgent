import type { Page } from "@playwright/test";
import type { components } from "../../src/api/schema";

export type PcState = components["schemas"]["PcState"];

export interface MockHub {
  state: PcState;
  posts: string[];
  down: boolean;
  updateTarget?: "hub" | "agent";
  pendingApprovals?: number;
  setupComplete?: boolean;
}

function statusBody(hub: MockHub) {
  return {
    hubVersion: "0.1.0",
    pendingApprovals: hub.pendingApprovals ?? 0,
    setupComplete: hub.setupComplete ?? true,
    pc: {
      state: hub.state,
      since: new Date(Date.now() - 23_000).toISOString(),
      agentVersion: "0.1.0",
      updateTarget: hub.updateTarget,
    },
  };
}

export async function mockHub(page: Page, state: PcState): Promise<MockHub> {
  const hub: MockHub = { state, posts: [], down: false };
  await page.route("**/api/v1/status", (route) =>
    hub.down ? route.abort() : route.fulfill({ json: statusBody(hub) }),
  );
  await page.route("**/api/v1/status/events", (route) =>
    hub.down
      ? route.abort()
      : route.fulfill({
          contentType: "text/event-stream",
          body: `event: status\ndata: ${JSON.stringify(statusBody(hub))}\n\n`,
        }),
  );
  await page.route("**/api/v1/power/*", async (route) => {
    hub.posts.push(new URL(route.request().url()).pathname + " " + (route.request().postData() ?? ""));
    if (route.request().url().endsWith("/wake")) hub.state = "waking";
    if (route.request().url().endsWith("/shutdown")) hub.state = "shutting-down";
    await new Promise((resolve) => setTimeout(resolve, 150));
    await route.fulfill({ status: 202, json: statusBody(hub).pc });
  });
  return hub;
}
