import { describe, expect, it } from "vitest";
import { toDefinition } from "./AgentForm";

describe("toDefinition", () => {
  it("keeps the topology fields the form does not edit", () => {
    const saved = toDefinition({ name: "Claude Code", host: "pc", start: "npx agent", computerId: 2, engineId: "lmstudio" }, []);
    expect(saved).toMatchObject({ computerId: 2, engineId: "lmstudio" });
  });
});

describe("toDefinition on a host change", () => {
  it("drops computerId when the assistant moves to the Pi", () => {
    expect(toDefinition({ name: "A", host: "pi", start: "x", computerId: 2 }, [])).not.toHaveProperty("computerId");
  });
});
