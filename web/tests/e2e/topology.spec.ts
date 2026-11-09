import { expect, test, type Locator, type Page } from "@playwright/test";
import { mockHub } from "./mock";
import { mockTopology, reviewed, samplePeers, sampleTopology } from "./topology-mock";

const DESK = "desk.tail1.ts.net";
const NAS = "nas.tail1.ts.net";

/** samplePeers with grants on desk that let this node's assistants operate it. */
function peersGranting(...agentIds: string[]) {
  return samplePeers().map((p) => (p.dnsName === DESK ? { ...p, remoteGrants: agentIds.map((agentId) => ({ peer: "studio.tail1.ts.net", agentId, policy: reviewed })) } : p));
}

function singleNode() {
  const topology = sampleTopology();
  return {
    ...topology,
    computers: topology.computers.filter((c) => c.id === 1),
    assistants: topology.assistants.filter((a) => a.computerId === 1),
    models: topology.models.filter((m) => m.computerId === 1),
    grants: topology.grants.filter((g) => g.agentId === "a1"),
  };
}

async function open(page: Page, topology = sampleTopology(), peers: Parameters<typeof mockTopology>[2] = samplePeers()) {
  await mockHub(page, "online-ready");
  const mock = await mockTopology(page, topology, peers);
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

  test("lists assistants grouped by computer, this computer first, with no Pi", async ({ page }) => {
    await open(page);
    await expect(page.getByRole("heading", { level: 2 })).toHaveText([
      /^This computer/,
      /laptop \/ aa:bb:cc:dd:ee:02/,
      "desk",
      "nas",
    ]);
    await expect(page.getByTestId("topology-frame-pi")).toHaveCount(0);
    await expect(page.getByText("Raspberry Pi")).toHaveCount(0);
    const laptopFrame = page.getByTestId("topology-frame-2");
    await expect(laptopFrame.getByTestId("assistant-a2")).toContainText("Hermes");
    await expect(laptopFrame.getByTestId("uses-model-a2")).toContainText("Uses model");
    await expect(laptopFrame.getByTestId("uses-model-a2")).toContainText("Ollama · laptop / aa:bb:cc:dd:ee:02");
    await expect(laptopFrame.getByTestId("may-operate-a2-1")).toContainText("May operate");
    await expect(laptopFrame.getByTestId("may-operate-a2-1")).toContainText("This computer");
    await expect(laptopFrame.getByTestId("may-operate-a2-1")).toContainText("Read · Control · High risk needs approval");
    await expect(laptopFrame.getByTestId("may-operate-a2-2")).toContainText("laptop / aa:bb:cc:dd:ee:02");

    const thisFrame = page.getByTestId("topology-frame-1");
    await expect(thisFrame.getByTestId("assistant-a1")).toContainText("Claude Code");
    await expect(thisFrame.getByTestId("uses-model-a1")).toContainText("LM Studio · This computer");
    await expect(thisFrame.getByTestId("may-operate-a1-1")).toContainText("Read · Control · High risk without approval");

    await expect(page.getByTestId("topology-finding")).toHaveText(
      "Claude Code can run high-risk actions on this computer without approval.",
    );
    await expect(page.locator("canvas, .react-flow, [draggable='true']")).toHaveCount(0);
  });

  test("tapping a May operate row edits its policy in a sheet", async ({ page }) => {
    const mock = await open(page);
    await page.getByTestId("may-operate-a2-1").click();
    const sheet = page.getByRole("dialog", { name: "Hermes may operate this computer" });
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

  test("tapping a May operate row for another computer edits it there", async ({ page }) => {
    const mock = await open(page, sampleTopology(), peersGranting("a2"));
    const row = page.getByTestId(`may-operate-a2-peer-${DESK}`);
    await expect(row).toContainText("May operate");
    await expect(row).toContainText("desk");
    await expect(row).toContainText("Read · Control · High risk needs approval");
    await row.click();
    const sheet = page.getByRole("dialog", { name: "Hermes may operate desk" });
    await sheet.getByLabel("Change local model commands").selectOption("approve");
    const before = mock.peerFetches;
    await sheet.getByRole("button", { name: "Save", exact: true }).click();
    await expect(sheet.getByRole("status")).toHaveText("Saved.");
    expect(mock.remotePuts).toEqual([
      { path: `/api/v1/peers/${DESK}/remote-grants/a2`, body: { policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "approve" } } },
    ]);
    await expect.poll(() => mock.peerFetches).toBeGreaterThan(before);
  });

  test("hides the finding line when there is none", async ({ page }) => {
    await open(page, { ...sampleTopology(), finding: null });
    await expect(page.getByTestId("topology-frame-1")).toBeVisible();
    await expect(page.getByTestId("topology-finding")).toHaveCount(0);
  });

  test("a single node shows only its own frame", async ({ page }) => {
    await open(page, singleNode(), []);
    await expect(page.getByRole("heading", { level: 2 })).toHaveText([/^This computer/]);
    await expect(page.getByTestId("topology-frame-pi")).toHaveCount(0);
    await expect(page.getByText("Pair a computer first")).toHaveCount(0);
  });

  test("lists the owner's other nodes after this computer, read-only", async ({ page }) => {
    await open(page, singleNode());
    await expect(page.getByRole("heading", { level: 2 })).toHaveText([/^This computer/, "desk", "nas"]);
    await expect(page.getByTestId("peer-state-nas.tail1.ts.net")).toContainText("Off · last seen 2 hours ago");
    await expect(page.getByTestId("peer-state-desk.tail1.ts.net")).toHaveCount(0);
    const desk = page.getByTestId("topology-peer-desk.tail1.ts.net");
    await expect(desk).toContainText("Codex");
    await expect(desk).toContainText("May operate");
    await expect(desk.getByRole("button")).toHaveCount(0);
    await expect(page.getByTestId("peer-open-desk.tail1.ts.net")).toHaveAttribute("href", "https://desk.tail1.ts.net:8443/#/topology");
  });

  test("a failed peers request still shows this computer without an error", async ({ page }) => {
    await open(page, singleNode(), 500);
    await expect(page.getByRole("heading", { level: 2 })).toHaveText([/^This computer/]);
    await expect(page.getByRole("alert")).toHaveCount(0);
  });
});

async function drag(page: Page, from: Locator, to: Locator) {
  const a = (await from.boundingBox())!;
  const b = (await to.boundingBox())!;
  const grabY = a.y + Math.min(20, a.height / 2);
  await page.mouse.move(a.x + a.width / 2, grabY);
  await page.mouse.down();
  await page.mouse.move(a.x + a.width / 2 + 10, grabY + 10, { steps: 4 });
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 12 });
  await page.mouse.up();
}

test.describe("desktop", () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test("draws computer frames with their cards", async ({ page }) => {
    await open(page);
    await expect(page.locator(".react-flow")).toBeVisible();
    await expect(page.getByTestId("topology-frame-pi")).toHaveCount(0);
    await expect(page.getByTestId("topology-frame-1")).toContainText("This computer");
    await expect(page.getByTestId("topology-frame-2")).toContainText("laptop / aa:bb:cc:dd:ee:02");
    await expect(page.getByRole("link", { name: "Add computer" })).toHaveCount(0);
    await expect(page.getByTestId("card-assistant-a2")).toContainText("Hermes");
    await expect(page.getByTestId("card-assistant-a1")).toContainText("Claude Code");
    await expect(page.getByTestId("card-model-e1")).toContainText("LM Studio");
    await expect(page.getByTestId("operate-label-a1-1")).toHaveText("Read · Control · High risk without approval");
    await expect(page.getByTestId("operate-label-a2-2")).toHaveText("Read · Control · High risk needs approval");
    await expect(page.getByTestId("topology-finding")).toContainText("Claude Code can run high-risk actions");
    await expect(page.getByRole("link", { name: "AI assistant" })).toHaveAttribute("href", "?computer=1#/settings/assistants/new");
    await expect(page.getByRole("link", { name: "Local model" })).toHaveAttribute("href", "?computer=1#/settings/models/new");
  });

  test("dragging an assistant to another computer moves it from its old scope", async ({ page }) => {
    const mock = await open(page);
    const before = mock.fetches;
    await drag(page, page.getByTestId("card-assistant-a1"), page.getByTestId("topology-frame-2"));
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("Its start command will run on");
    expect(mock.agentPuts).toHaveLength(0);
    await dialog.getByRole("button", { name: "Move" }).click();
    await expect.poll(() => mock.agentPuts.length).toBe(1);
    expect(mock.agentPuts[0]).toMatchObject({ path: "/api/v1/agents/a1", computer: null, body: { name: "Claude Code", host: "pc", computerId: 2, engineId: "e1", confirmed: true } });
    await expect.poll(() => mock.fetches).toBeGreaterThan(before);
    await expect(page.getByTestId("topology-frame-2").getByTestId("card-assistant-a1")).toHaveCount(0);
    await expect(page.getByTestId("card-assistant-a1")).toBeVisible();
  });

  test("cancelling a move sends nothing and puts the card back", async ({ page }) => {
    const mock = await open(page);
    const card = page.getByTestId("card-assistant-a1");
    const start = (await card.boundingBox())!;
    await drag(page, card, page.getByTestId("topology-frame-2"));
    await page.getByRole("dialog").getByRole("button", { name: "Cancel" }).click();
    await expect.poll(async () => (await card.boundingBox())!.x).toBeCloseTo(start.x, 0);
    expect(mock.agentPuts).toHaveLength(0);
  });

  test("a busy assistant returns to its frame with the server message", async ({ page }) => {
    const mock = await open(page);
    mock.agentFailure = { status: 409, code: "assistant_busy", message: "This assistant is working. End its task first." };
    const card = page.getByTestId("card-assistant-a1");
    const start = (await card.boundingBox())!;
    await drag(page, card, page.getByTestId("topology-frame-2"));
    await page.getByRole("dialog").getByRole("button", { name: "Move" }).click();
    await expect(page.getByRole("alert")).toHaveText("This assistant is working. End its task first.");
    await expect.poll(async () => (await card.boundingBox())!.x).toBeCloseTo(start.x, 0);
  });

  test("connecting to a May operate socket grants access and opens its policy", async ({ page }) => {
    const mock = await open(page);
    const before = mock.fetches;
    await drag(page, page.getByTestId("connect-a1"), page.getByTestId("socket-2"));
    await expect.poll(() => mock.grantPuts.length).toBe(1);
    expect(mock.grantPuts[0]).toEqual({
      path: "/api/v1/grants/a1/2",
      body: { policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" } },
    });
    await expect.poll(() => mock.fetches).toBeGreaterThan(before);
    const drawer = page.getByRole("complementary", { name: "Claude Code may operate laptop / aa:bb:cc:dd:ee:02" });
    await expect(drawer).toBeVisible();
    await drawer.getByLabel("Run commands, shut down, delete files").selectOption("deny");
    await drawer.getByRole("button", { name: "Save", exact: true }).click();
    await expect(drawer.getByRole("status")).toHaveText("Saved.");
    await expect(page.getByTestId("operate-label-a1-2")).toHaveText("Read · Control");
  });

  test("keyboard: a link label opens its policy and Delete asks before removing", async ({ page }) => {
    const mock = await open(page);
    let focused = "";
    for (let i = 0; i < 40 && !focused.startsWith("operate-label"); i++) {
      await page.keyboard.press("Tab");
      focused = await page.evaluate(() => document.activeElement?.getAttribute("data-testid") ?? "");
    }
    expect(focused).toMatch(/^operate-label-/);
    await page.keyboard.press("Enter");
    await expect(page.getByRole("complementary", { name: /may operate/ })).toBeVisible();
    await page.getByTestId("operate-label-a2-2").focus();
    await page.keyboard.press("Delete");
    const confirm = page.getByRole("dialog", { name: "Remove link" });
    await expect(confirm).toBeVisible();
    expect(mock.grantDeletes).toEqual([]);
    const before = mock.fetches;
    await confirm.getByRole("button", { name: "Remove link" }).click();
    await expect.poll(() => mock.grantDeletes).toEqual(["/api/v1/grants/a2/2"]);
    await expect.poll(() => mock.fetches).toBeGreaterThan(before);
    await expect(page.getByTestId("operate-label-a2-2")).toHaveCount(0);
  });

  test("connecting to another computer's socket grants access there and opens its policy", async ({ page }) => {
    const mock = await open(page);
    const before = mock.peerFetches;
    await drag(page, page.getByTestId("connect-a1"), page.getByTestId(`socket-peer-${DESK}`));
    await expect.poll(() => mock.remotePuts.length).toBe(1);
    expect(mock.remotePuts[0]).toEqual({
      path: `/api/v1/peers/${DESK}/remote-grants/a1`,
      body: { policy: { read: "allow", control: "allow", "high-risk": "approve", "engine-config": "deny" } },
    });
    expect(mock.grantPuts).toEqual([]);
    await expect.poll(() => mock.peerFetches).toBeGreaterThan(before);
    const drawer = page.getByRole("complementary", { name: "Claude Code may operate desk" });
    await expect(drawer).toBeVisible();
    await expect(page.getByTestId(`operate-label-a1-peer-${DESK}`)).toHaveText("Read · Control · High risk needs approval");
    await drawer.getByLabel("Run commands, shut down, delete files").selectOption("deny");
    await drawer.getByRole("button", { name: "Save", exact: true }).click();
    await expect(drawer.getByRole("status")).toHaveText("Saved.");
    expect(mock.remotePuts[1].path).toBe(`/api/v1/peers/${DESK}/remote-grants/a1`);
    await expect(page.getByTestId(`operate-label-a1-peer-${DESK}`)).toHaveText("Read · Control");
  });

  test("Delete on a link to another computer asks before removing it there", async ({ page }) => {
    const mock = await open(page, sampleTopology(), peersGranting("a1"));
    const label = page.getByTestId(`operate-label-a1-peer-${DESK}`);
    await expect(label).toHaveText("Read · Control · High risk needs approval");
    await label.focus();
    await page.keyboard.press("Delete");
    const confirm = page.getByRole("dialog", { name: "Remove link" });
    await expect(confirm).toBeVisible();
    expect(mock.remoteDeletes).toEqual([]);
    await confirm.getByRole("button", { name: "Remove link" }).click();
    await expect.poll(() => mock.remoteDeletes).toEqual([`/api/v1/peers/${DESK}/remote-grants/a1`]);
    expect(mock.grantDeletes).toEqual([]);
    await expect(label).toHaveCount(0);
  });

  test("an offline computer's socket is disabled but its links still show", async ({ page }) => {
    const peers = samplePeers().map((p) => (p.dnsName === NAS ? { ...p, remoteGrants: [{ peer: "studio.tail1.ts.net", agentId: "a1", policy: reviewed }] } : p));
    const mock = await open(page, sampleTopology(), peers);
    const socket = page.getByTestId(`socket-peer-${NAS}`);
    await expect(socket).toHaveAttribute("title", "Turn that computer on to change this.");
    await expect(page.getByTestId(`operate-label-a1-peer-${NAS}`)).toHaveText("Read · Control · High risk needs approval");
    await drag(page, page.getByTestId("connect-a2"), socket);
    await page.waitForTimeout(300);
    expect(mock.remotePuts).toEqual([]);
  });

  test("an unanswering computer shows the server message and saves nothing", async ({ page }) => {
    const mock = await open(page);
    mock.remoteFailure = { status: 502, code: "peer_unreachable", message: "That computer is not answering." };
    await drag(page, page.getByTestId("connect-a1"), page.getByTestId(`socket-peer-${DESK}`));
    await expect(page.getByRole("alert")).toHaveText("That computer is not answering.");
    await expect(page.getByTestId(`operate-label-a1-peer-${DESK}`)).toHaveCount(0);
    await expect(page.getByRole("complementary", { name: /may operate/ })).toHaveCount(0);
  });

  test("this computer's frame lists assistants on other computers that may operate it", async ({ page }) => {
    await open(page, { ...sampleTopology(), remoteGrants: [{ peer: DESK, agentId: "c1", policy: reviewed }] });
    const row = page.getByTestId(`incoming-${DESK}-c1`);
    await expect(row).toContainText("c1 on desk may operate this computer");
    await expect(row).toContainText("Read · Control · High risk needs approval");
    await expect(row.getByRole("button")).toHaveCount(0);
    await expect(page.getByTestId("topology-frame-1")).toContainText("c1 on desk may operate this computer");
  });

  test("a model on another computer cannot be connected", async ({ page }) => {
    const mock = await open(page);
    await drag(page, page.getByTestId("model-handle-a2"), page.getByTestId("model-target-e1"));
    await expect(page.getByRole("alert")).toHaveText("Using a model on another computer is not supported yet.");
    expect(mock.agentPuts).toEqual([]);
  });

  test("shows the owner's other nodes as read-only frames", async ({ page }) => {
    const mock = await open(page, singleNode());
    const desk = page.getByTestId("topology-peer-desk.tail1.ts.net");
    await expect(desk).toContainText("desk");
    await expect(desk).toContainText("Codex");
    await expect(desk).toContainText("Ollama");
    await expect(desk).toContainText("May operate");
    // Only its May operate socket; its own cards are never connectable here.
    await expect(desk.locator(".react-flow__handle")).toHaveCount(1);
    await expect(page.getByTestId("peer-state-nas.tail1.ts.net")).toContainText("Off · last seen 2 hours ago");
    const link = page.getByTestId("peer-open-desk.tail1.ts.net");
    await expect(link).toHaveText("Open on desk");
    await expect(link).toHaveAttribute("href", "https://desk.tail1.ts.net:8443/#/topology");
    await expect(link).toHaveAttribute("target", "_blank");
    await expect(link).toHaveAttribute("rel", "noopener");
    await drag(page, desk.getByText("Codex"), page.getByTestId("topology-frame-1"));
    await expect(page.getByRole("dialog")).toHaveCount(0);
    expect(mock.agentPuts).toEqual([]);
  });

  for (const [name, peers] of [["no peers", []], ["a failed peers request", 500]] satisfies [string, Parameters<typeof mockTopology>[2]][]) {
    test(`${name} shows only this computer`, async ({ page }) => {
      await open(page, singleNode(), peers);
      await expect(page.getByTestId("topology-frame-1")).toBeVisible();
      await expect(page.locator("[data-testid^='topology-peer-']")).toHaveCount(0);
      await expect(page.getByRole("alert")).toHaveCount(0);
    });
  }

  test("moving a peer frame saves its position under the peer key", async ({ page }) => {
    const mock = await open(page, singleNode());
    const header = page.getByTestId("topology-peer-desk.tail1.ts.net").locator(".topology-frame-header");
    const box = (await header.boundingBox())!;
    await page.mouse.move(box.x + 40, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 60, box.y + 80, { steps: 8 });
    await page.mouse.up();
    await expect.poll(() => mock.layoutPuts.length).toBe(1);
    expect(Object.keys(mock.layoutPuts[0].positions)).toEqual(["peer:desk.tail1.ts.net"]);
  });

  test("moving a frame saves its position", async ({ page }) => {
    const mock = await open(page);
    const header = page.getByTestId("topology-frame-2").locator(".topology-frame-header");
    const box = (await header.boundingBox())!;
    await page.mouse.move(box.x + 40, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 60, box.y + 80, { steps: 8 });
    await page.mouse.up();
    await expect.poll(() => mock.layoutPuts.length).toBe(1);
    expect(Object.keys(mock.layoutPuts[0].positions)).toEqual(["computer:2"]);
  });
});
