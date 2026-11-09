import { expect, test, type Page } from "@playwright/test";
import { mockHub } from "./mock";
import { mockTopology, sampleTopology } from "./topology-mock";

async function open(page: Page, topology = sampleTopology()) {
  await mockHub(page, "online-ready");
  const mock = await mockTopology(page, topology);
  await page.goto("/#/topology");
  return mock;
}

test.describe("phone", () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test("settings links to the topology screen", async ({ page }) => {
    await mockHub(page, "online-ready");
    await mockTopology(page);
    await page.route(/\/api\/v1\/(agents|engines|shares|ai-clients|settings\/history|update)$/, (route) => route.fulfill({ json: [] }));
    await page.goto("/#/settings");
    await page.getByRole("link", { name: /Device topology/ }).click();
    await expect(page).toHaveURL(/#\/topology$/);
    await expect(page.getByRole("heading", { name: "Device topology" })).toBeVisible();
  });

  test("lists assistants grouped by computer, Pi first", async ({ page }) => {
    await open(page);
    await expect(page.getByRole("heading", { level: 2 })).toHaveText([
      "Raspberry Pi",
      /studio \/ aa:bb:cc:dd:ee:01/,
      /laptop \/ aa:bb:cc:dd:ee:02/,
    ]);
    const pi = page.getByTestId("topology-frame-pi");
    await expect(pi.getByTestId("assistant-a2")).toContainText("Hermes");
    await expect(pi.getByTestId("uses-model-a2")).toContainText("Uses model");
    await expect(pi.getByTestId("uses-model-a2")).toContainText("Ollama · Raspberry Pi");
    await expect(pi.getByTestId("may-operate-a2-1")).toContainText("May operate");
    await expect(pi.getByTestId("may-operate-a2-1")).toContainText("studio / aa:bb:cc:dd:ee:01");
    await expect(pi.getByTestId("may-operate-a2-1")).toContainText("Read · Control · High risk needs approval");
    await expect(pi.getByTestId("may-operate-a2-2")).toContainText("laptop / aa:bb:cc:dd:ee:02");

    const studioFrame = page.getByTestId("topology-frame-1");
    await expect(studioFrame.getByTestId("assistant-a1")).toContainText("Claude Code");
    await expect(studioFrame.getByTestId("uses-model-a1")).toContainText("LM Studio · studio / aa:bb:cc:dd:ee:01");
    await expect(studioFrame.getByTestId("may-operate-a1-1")).toContainText("Read · Control · High risk without approval");
    await expect(page.getByTestId("topology-frame-2")).toContainText("No AI assistant here.");

    await expect(page.getByTestId("topology-finding")).toHaveText(
      "Claude Code can run high-risk actions on studio / aa:bb:cc:dd:ee:01 without approval.",
    );
    await expect(page.locator("canvas, .react-flow, [draggable='true']")).toHaveCount(0);
  });

  test("tapping a May operate row edits its policy in a sheet", async ({ page }) => {
    const mock = await open(page);
    await page.getByTestId("may-operate-a2-1").click();
    const sheet = page.getByRole("dialog", { name: "Hermes may operate studio / aa:bb:cc:dd:ee:01" });
    await expect(sheet).toBeVisible();
    await sheet.getByLabel("Change local model commands").selectOption("approve");
    const before = mock.fetches;
    await sheet.getByRole("button", { name: "Save", exact: true }).click();
    await expect(sheet.getByRole("status")).toHaveText("Saved.");
    expect(mock.grantPuts).toEqual([
      {
        path: "/api/v1/grants/a2/1",
        body: { policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "approve" } },
      },
    ]);
    await expect.poll(() => mock.fetches).toBeGreaterThan(before);
    await sheet.getByRole("button", { name: "Close" }).click();
    await expect(page.getByTestId("may-operate-a2-1")).toContainText(
      "Read · Control · High risk needs approval · Model settings needs approval",
    );
  });

  test("hides the finding line when there is none", async ({ page }) => {
    await open(page, { ...sampleTopology(), finding: null });
    await expect(page.getByTestId("topology-frame-pi")).toBeVisible();
    await expect(page.getByTestId("topology-finding")).toHaveCount(0);
  });

  test("with no computer paired shows only the Pi and a pairing link", async ({ page }) => {
    const topology = sampleTopology();
    await open(page, {
      ...topology,
      computers: [],
      assistants: topology.assistants.filter((a) => a.host === "pi"),
      grants: [],
      finding: null,
    });
    await expect(page.getByRole("heading", { level: 2 })).toHaveText(["Raspberry Pi"]);
    await expect(page.getByRole("link", { name: "Pair a computer first" })).toHaveAttribute("href", "#/settings/computer");
  });
});
