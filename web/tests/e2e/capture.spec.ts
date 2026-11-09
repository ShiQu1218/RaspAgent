import { expect, test } from "@playwright/test";
import { mockHub } from "./mock";
test("capture settings disclose access, save and explain no signal", async ({ page }) => {
 await mockHub(page, "offline");
 let settings={enabled:false,computerId:1};
 await page.route("**/api/v1/settings/capture", route=>{if(route.request().method()==="PUT")settings=route.request().postDataJSON();return route.fulfill({json:settings});});
 await page.route("**/api/v1/capture/status",route=>route.fulfill({json:{state:"no_signal"}}));
 await page.route("**/api/v1/capture/frame",route=>route.fulfill({status:503,json:{error:{code:"no_signal"}}}));
 await page.goto("/#/settings/capture");
 await expect(page.getByText(/including passwords and private content/)).toBeVisible();
 await page.getByRole("switch",{name:"PC screen capture"}).check();
 await expect.poll(()=>settings.enabled).toBe(true);
 await expect(page.getByText("Check the HDMI cable and that the PC is on.")).toBeVisible();
 await page.getByRole("switch").uncheck();await expect.poll(()=>settings.enabled).toBe(false);
});

test("offline computer shows synthetic frames, pauses when hidden and stops on unmount", async ({ page }) => {
 await mockHub(page, "offline");
 const jpeg = await page.evaluate(() => { const canvas=document.createElement("canvas");canvas.width=192;canvas.height=108;const ctx=canvas.getContext("2d")!;ctx.fillStyle="white";ctx.fillRect(0,0,192,108);return canvas.toDataURL("image/jpeg").split(",")[1]; });
 await page.route("**/api/v1/settings/capture",route=>route.fulfill({json:{enabled:true,computerId:1}}));
 let frames=0;
 await page.route("**/api/v1/capture/frame",route=>{frames++;return route.fulfill({contentType:"image/jpeg",body:Buffer.from(jpeg,"base64"),headers:{"X-Capture-State":"no_signal"}});});
 await page.goto("/#/computer");
 await expect(page.locator(".capture-image")).toBeVisible();
 await expect(page.getByText("No signal",{exact:true})).toBeVisible();
 await page.evaluate(()=>{Object.defineProperty(document,"hidden",{configurable:true,value:true});document.dispatchEvent(new Event("visibilitychange"));});
 const hidden=frames;await page.clock.install();await page.clock.runFor(2000);expect(frames).toBe(hidden);
 await page.evaluate(()=>{Object.defineProperty(document,"hidden",{configurable:true,value:false});document.dispatchEvent(new Event("visibilitychange"));});
 await expect.poll(()=>frames).toBeGreaterThan(hidden);
 await page.evaluate(()=>{location.hash="#/settings/language";});
 await expect(page.locator(".capture-image")).toHaveCount(0);
 const unmounted=frames;await page.clock.runFor(2000);expect(frames).toBe(unmounted);
});

test("settings select the wired computer and preview that computer", async ({ page }) => {
 await mockHub(page,"offline");let settings={enabled:false,computerId:1};const statusComputers:string[]=[];
 await page.route("**/api/v1/computers",route=>route.fulfill({json:[{id:1,mac:"02:00:00:00:00:01",agentUrl:"http://pc-one:8765"},{id:2,mac:"02:00:00:00:00:02",agentUrl:"http://pc-two:8765"}]}));
 await page.route("**/api/v1/settings/capture",route=>{if(route.request().method()==="PUT")settings=route.request().postDataJSON();return route.fulfill({json:settings});});
 await page.route(/\/api\/v1\/capture\/status(?:\?.*)?$/,route=>{statusComputers.push(new URL(route.request().url()).searchParams.get("computer")??"1");return route.fulfill({json:{state:settings.enabled?"no_device":"disabled"}});});
 await page.route("**/api/v1/capture/frame?computer=2",route=>route.fulfill({status:503,json:{error:{code:"no_device"}}}));
 await page.goto("/#/settings/capture");await page.getByLabel("Computer",{exact:true}).selectOption("2");
 await expect.poll(()=>settings.computerId).toBe(2);
 await page.getByRole("switch").check();await expect.poll(()=>settings.enabled).toBe(true);
 await expect(page.getByText("Check the USB cable.")).toBeVisible();expect(statusComputers.at(-1)).toBe("2");
});

test("without the capture plugin the computer shows no screen and no error", async ({ page }) => {
 await mockHub(page, "online-ready");
 const missing = { status: 404, json: { error: { code: "not_found", message: "Endpoint not found" } } };
 await page.route("**/api/v1/settings/capture", route => route.fulfill(missing));
 await page.route("**/api/v1/capture/*", route => route.fulfill(missing));
 await page.route(/\/api\/v1\/(agents|engines|shares|ai-clients|settings\/history|update)$/, route => route.fulfill({ json: [] }));
 await page.goto("/#/computer");
 await expect(page.getByTestId("pc-state")).toHaveText("Computer is on");
 await expect(page.getByRole("heading", { name: "Screen" })).toHaveCount(0);
 await expect(page.getByRole("alert")).toHaveCount(0);
 await page.goto("/#/settings");
 await expect(page.getByRole("link", { name: /Language/ })).toBeVisible();
 await expect(page.getByRole("link", { name: /Screen capture/ })).toHaveCount(0);
});
