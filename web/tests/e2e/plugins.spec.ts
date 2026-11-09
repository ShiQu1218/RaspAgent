import { expect, test, type Page } from "@playwright/test";
import { mockMetrics } from "./features";
import { mockHub } from "./mock";
import { mockTopology, samplePeers, sampleTopology } from "./topology-mock";

const DESK = "desk.tail1.ts.net";
const NAS = "nas.tail1.ts.net";
const GIB = 1024 ** 3;
const NO_MAC = "That computer has not reported a network card yet. Turn it on once with RaspAgent running.";

function withPlugins(...plugins: ("monitor" | "wol" | "capture")[]) {
  return { ...sampleTopology(), node: { plugins, macs: ["aa:bb:cc:dd:ee:01"] } };
}

function peersWithMetrics(cpuPercent: number | null) {
  return samplePeers().map((p) => (p.dnsName === DESK ? { ...p, metrics: { cpuPercent, memoryUsedBytes: 6.1 * GIB, memoryTotalBytes: 16 * GIB } } : p));
}

async function open(page: Page, topology = withPlugins("wol"), peers = samplePeers()) {
  await mockHub(page, "online-ready");
  const mock = await mockTopology(page, topology, peers);
  await page.goto("/#/topology");
  return mock;
}

for (const [label, viewport] of [
  ["phone", { width: 390, height: 844 }],
  ["desktop", { width: 1280, height: 900 }],
] as const) {
  test.describe(`peer plugins on ${label}`, () => {
    test.use({ viewport });

    test("an online peer shows its CPU and memory use", async ({ page }) => {
      await open(page, withPlugins(), peersWithMetrics(23.4));
      await expect(page.getByTestId(`peer-metrics-${DESK}`)).toHaveText("CPU 23% · Memory 6.1 / 16 GB");
      await expect(page.getByTestId(`peer-metrics-${NAS}`)).toHaveCount(0);
    });

    test("a metrics part with no value is left out", async ({ page }) => {
      await open(page, withPlugins(), peersWithMetrics(null));
      await expect(page.getByTestId(`peer-metrics-${DESK}`)).toHaveText("Memory 6.1 / 16 GB");
    });

    test("Wake sends a packet to an offline peer and says so", async ({ page }) => {
      const mock = await open(page);
      await expect(page.getByTestId(`peer-wake-${DESK}`)).toHaveCount(0);
      await page.getByTestId(`peer-wake-${NAS}`).click();
      await expect(page.getByRole("status").filter({ hasText: "Wake packet sent." })).toHaveText("Wake packet sent. It can take a minute.");
      expect(mock.wakes).toEqual([`/api/v1/peers/${NAS}/wake`]);
    });

    test("Wake for a peer with no network card shows the server message", async ({ page }) => {
      const mock = await open(page);
      mock.wakeFailure = { status: 409, code: "no_mac", message: NO_MAC };
      await page.getByTestId(`peer-wake-${NAS}`).click();
      await expect(page.getByRole("alert")).toHaveText(NO_MAC);
    });

    test("Wake is hidden when this node has no wol plugin", async ({ page }) => {
      await open(page, withPlugins("monitor"));
      await expect(page.getByTestId(`topology-peer-${NAS}`)).toBeVisible();
      await expect(page.getByTestId(`peer-wake-${NAS}`)).toHaveCount(0);
    });
  });
}

test("the metrics screen shows only this computer when there is no Pi", async ({ page }) => {
  await mockHub(page, "online-ready");
  await mockMetrics(page, { pi: undefined });
  await page.goto("/#/computer");
  const metrics = page.getByTestId("pc-metrics");
  await expect(metrics.getByRole("heading")).toHaveText("This computer");
  await expect(metrics.getByTestId("metric-cpu")).toContainText("12%");
  await expect(page.getByTestId("pi-metrics")).toHaveCount(0);
});

test("the metrics screen says monitoring is off when the plugin is off", async ({ page }) => {
  await mockHub(page, "online-ready");
  const off = { status: 404, json: { error: { code: "not_found", message: "not found" } } };
  await page.route("**/api/v1/metrics", (route) => route.fulfill(off));
  await page.route("**/api/v1/metrics/snapshot", (route) => route.fulfill(off));
  await page.goto("/#/computer");
  await expect(page.getByText("Monitoring is off on this computer.")).toBeVisible();
  await expect(page.getByRole("alert")).toHaveCount(0);
  await expect(page.getByTestId("pc-metrics")).toHaveCount(0);
});
