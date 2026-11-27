import { describe, expect, it } from "vitest";
import { mapImagePoint } from "./coords";

describe("mapImagePoint", () => {
  it("maps exact 16:9 image bounds", () => {
    const pt = mapImagePoint({ left: 10, top: 20, width: 160, height: 90 }, 1920, 1080, 90, 65);
    expect(pt).toEqual({ x: 0.5, y: 0.5 });
  });

  it("accounts for vertical letterboxing and rejects taps in black bars", () => {
    // Container 160x190, 16:9 image renders as 160x90 centered at y offset 50.
    expect(mapImagePoint({ left: 0, top: 0, width: 160, height: 190 }, 1920, 1080, 80, 20)).toBeNull();
    expect(mapImagePoint({ left: 0, top: 0, width: 160, height: 190 }, 1920, 1080, 80, 170)).toBeNull();
    const center = mapImagePoint({ left: 0, top: 0, width: 160, height: 190 }, 1920, 1080, 80, 95);
    expect(center).toEqual({ x: 0.5, y: 0.5 });
  });

  it("accounts for horizontal pillarboxing", () => {
    // Container 260x90, 16:9 image renders as 160x90 centered at x offset 50.
    expect(mapImagePoint({ left: 0, top: 0, width: 260, height: 90 }, 1920, 1080, 10, 45)).toBeNull();
    const pt = mapImagePoint({ left: 0, top: 0, width: 260, height: 90 }, 1920, 1080, 130, 45);
    expect(pt).toEqual({ x: 0.5, y: 0.5 });
  });
});
