import { describe, expect, it } from "vitest";
import { locationForPath, shareForPath } from "./transfer";

describe("locationForPath", () => {
  const shares = [{ name: "Work", path: "D:\\Work" }];
  it.each([
    ["D:\\Work", { share: "Work", folder: "" }],
    ["D:\\Work\\Reports\\2026", { share: "Work", folder: "Reports/2026" }],
    ["d:\\work\\Reports", { share: "Work", folder: "Reports" }],
    ["D:\\Workshop", null],
  ])("maps %s at separator boundaries", (path, expected) => {
    expect(locationForPath(path, shares)).toEqual(expected);
  });
  it("maps drive roots and prefers the most specific folder", () => {
    const roots = [{ name: "D", path: "D:\\" }, ...shares];
    expect(locationForPath("D:\\", roots)).toEqual({ share: "D", folder: "" });
    expect(locationForPath("D:\\Other", roots)).toEqual({ share: "D", folder: "Other" });
    expect(locationForPath("D:\\Work\\Reports", roots)).toEqual({ share: "Work", folder: "Reports" });
  });
});

it("names new folders uniquely, including drive roots and long names", () => {
  expect(shareForPath("D:\\", []).name).toBe("D");
  expect(shareForPath("D:\\Work", [{ name: "work", path: "C:\\work" }, { name: "Work 2", path: "C:\\other" }])).toEqual({ name: "Work 3", path: "D:\\Work" });
  const base = "x".repeat(64);
  expect(shareForPath(`D:\\${base}more`, [{ name: base, path: "C:\\other" }]).name).toBe("x".repeat(62) + " 2");
});
