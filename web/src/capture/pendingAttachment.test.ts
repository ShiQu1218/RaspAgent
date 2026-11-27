import { describe, expect, it } from "vitest";
import { setPendingAttachment, takePendingAttachment } from "./pendingAttachment";

describe("pendingAttachment", () => {
  it("hands off a file once and clears on read", () => {
    const file = new File(["jpg"], "screen.jpg", { type: "image/jpeg" });
    setPendingAttachment(file);
    expect(takePendingAttachment()).toBe(file);
    expect(takePendingAttachment()).toBeNull();
  });
});
