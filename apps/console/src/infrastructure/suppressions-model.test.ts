import { expect, test } from "vitest";
import { evidenceText } from "./suppressions-model.ts";

test("evidence reads as a sentence, with the code it came from", () => {
  expect(evidenceText("dsn:5.1.1")).toEqual({ text: "The mailbox does not exist.", code: "5.1.1" });
  expect(evidenceText("dsn:5.1.10")).toEqual({
    text: "The receiving domain accepts no mail (null MX).",
    code: "5.1.10",
  });
  expect(evidenceText("dsn:5.9.9")).toEqual({
    text: "The receiving server answered 5.9.9.",
    code: "5.9.9",
  });
  expect(evidenceText("fbl:abuse")).toEqual({
    text: "The recipient reported a message as spam.",
    code: "abuse report",
  });
  expect(evidenceText("fbl:unknown").code).toBeUndefined();
  expect(evidenceText("List-Unsubscribe-Post").text).toBe(
    "The recipient used the one-click unsubscribe link.",
  );
  expect(evidenceText("Asked by phone to stop all mail")).toEqual({
    text: "Asked by phone to stop all mail",
  });
  expect(evidenceText(undefined).text).toBe("No evidence was recorded.");
});
