import { expect, test } from "vitest";
import { apiSource, createApi } from "./index.ts";
import { mockApi } from "./mock/index.ts";
import type { Api } from "./types.ts";

test("a production build reads the server unless its config says mock, whatever the URL asks", () => {
  expect(apiSource("", "server", false)).toBe("server");
  expect(apiSource("", undefined, false)).toBe("server");
  expect(apiSource("", "mock", false)).toBe("mock");
  expect(apiSource("?api=mock", "server", false)).toBe("server");
  expect(apiSource("?scenario=empty", "server", false)).toBe("server");
  expect(apiSource("?scenario=empty", undefined, false)).toBe("server");
});

test("the dev server keeps the mock unless the URL asks for the server", () => {
  expect(apiSource("", "server", true)).toBe("mock");
  expect(apiSource("", undefined, true)).toBe("mock");
  expect(apiSource("?api=server", undefined, true)).toBe("server");
  expect(apiSource("?api=mock", undefined, true)).toBe("mock");
  expect(apiSource("?scenario=empty&api=server", undefined, true)).toBe("mock");
});

test("the server source answers every operation from the server", () => {
  const server = { ...mockApi } as Api;
  expect(createApi("mock", server)).toBe(mockApi);
  expect(createApi("server", server)).toBe(server);
});
