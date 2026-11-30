import { expect, test } from "vitest";
import { ApiError } from "../api/index.ts";
import { failure } from "./copy.ts";

test("a failure says nothing changed, what the API answered and why", () => {
  expect(failure(new ApiError(503, "The database did not answer within 5s."))).toBe(
    "Nothing was changed. The API answered 503: The database did not answer within 5s.",
  );
  expect(failure(new Error("Failed to fetch"))).toBe("Nothing was changed. Failed to fetch");
});
