import { expect, it } from "vitest";
import { initialState, reduceSession } from "./sessionState";

it("displays a replayed server prompt once and keeps its attachment names", () => {
  const event = { seq: 3, kind: "prompt", data: { text: "Read this", attachments: ["notes.txt"] } };
  const state = reduceSession(initialState(), { type: "event", event });
  expect(reduceSession(state, { type: "event", event }).timeline).toEqual([{ type: "user", text: "Read this", attachments: ["notes.txt"] }]);
});

it("does not display the effort fallback as a user message", () => {
  const state = reduceSession(initialState(), { type: "event", event: { seq: 1, kind: "prompt", data: { text: "/effort high" } } });
  expect(state.timeline).toEqual([]);
  expect(state.lastSeq).toBe(1);
});
