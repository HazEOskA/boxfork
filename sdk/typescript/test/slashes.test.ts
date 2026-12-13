import { expect, test } from "bun:test";

import { Connection, trimSlashes } from "../src/http.ts";

test("takes the slashes off the end of a text, and no other", () => {
  expect(trimSlashes("http://host:7070///")).toBe("http://host:7070");
  expect(trimSlashes("http://host:7070")).toBe("http://host:7070");
  expect(trimSlashes("/a//b/")).toBe("/a//b");
  expect(trimSlashes("///")).toBe("");
  expect(trimSlashes("")).toBe("");
});

test("a daemon address with slashes at its end is the same daemon", () => {
  const c = new Connection({ url: "http://127.0.0.1:7070//", apiKey: "k" });
  expect(c.url).toBe("http://127.0.0.1:7070");
});

// A pattern that looks for slashes at the end of the text takes a time that
// grows with the square of a run of slashes in the middle. With 200,000 of
// them that is many seconds; one pass from the end is immediate.
test("a long run of slashes that is not at the end takes no time", () => {
  const text = "http://host/" + "/".repeat(200_000) + "x";
  const start = performance.now();
  expect(trimSlashes(text)).toBe(text);
  expect(performance.now() - start).toBeLessThan(500);
});
