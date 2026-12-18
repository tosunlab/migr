import { test } from "node:test";
import assert from "node:assert/strict";

import { commentLimit, compose, marker, pullOf, requester, upsert } from "./comment.mjs";

/** A fake GitHub holding the comments already on one pull request, recording every call made to it. */
function fakeGitHub(existing) {
  const calls = [];

  const request = async (method, path, payload) => {
    calls.push({ method, path, payload });

    if (method === "GET") {
      const page = Number(new URL(path, "https://api.test").searchParams.get("page"));

      return existing.slice((page - 1) * 100, page * 100);
    }

    return {};
  };

  return { calls, request };
}

/** Builds a number of comments nobody here wrote, each with an id of its own. */
function others(count, from = 1) {
  return Array.from({ length: count }, (_, i) => ({ id: from + i, body: `a review comment ${from + i}` }));
}

test("a pull request with no comment of this key gets a new one", async () => {
  const github = fakeGitHub(others(3));

  const did = await upsert({ request: github.request, repository: "o/r", pull: 7, key: "plan", body: "hello" });

  assert.equal(did, "created");
  assert.deepEqual(github.calls.at(-1), { method: "POST", path: "/repos/o/r/issues/7/comments",
    payload: { body: "hello" } });
});

test("a second push updates the comment the first one left, even past the first page", async () => {
  const github = fakeGitHub([...others(100), { id: 555, body: `${marker("plan")}\nold` }, ...others(5, 200)]);

  const did = await upsert({ request: github.request, repository: "o/r", pull: 7, key: "plan", body: "new" });

  assert.equal(did, "updated");
  assert.deepEqual(github.calls.at(-1), { method: "PATCH", path: "/repos/o/r/issues/comments/555",
    payload: { body: "new" } });
  assert.equal(github.calls.filter((call) => call.method === "POST").length, 0);
});

test("two keys keep two comments apart on one pull request", async () => {
  const github = fakeGitHub([{ id: 1, body: `${marker("staging")}\nstaging plan` }]);

  const did = await upsert({ request: github.request, repository: "o/r", pull: 7, key: "production", body: "x" });

  assert.equal(did, "created");
});

test("a failed run says how migr exited and folds what it reported beneath the output", () => {
  const body = compose({ key: "plan", markdown: "### migr plan\n", code: 5, stderr: "migr: over the ceiling ```\n",
    command: "plan --safety --require-safe" });

  assert.ok(body.startsWith(`${marker("plan")}\n\n### migr plan`));
  assert.match(body, /`migr plan --safety --require-safe` exited 5\./);
  assert.match(body, /````text\nmigr: over the ceiling ```\n````/);
});

test("a run that succeeded carries its output and nothing else", () => {
  const body = compose({ key: "plan", markdown: "### migr plan\n", code: 0, stderr: "a log line\n", command: "plan" });

  assert.equal(body, `${marker("plan")}\n\n### migr plan\n`);
});

test("output longer than one comment holds is cut, and says so", () => {
  const body = compose({ key: "plan", markdown: "x".repeat(commentLimit * 2), code: 0, stderr: "", command: "plan" });

  assert.equal(body.length, commentLimit);
  assert.match(body, /cut here/);
});

test("only a pull request's event names a pull request", () => {
  assert.equal(pullOf({ pull_request: { number: 12 } }), 12);
  assert.equal(pullOf({ ref: "refs/heads/main" }), null);
});

test("an answer GitHub refused fails the step with what it said", async () => {
  const request = requester({ api: "https://api.test", token: "t", fetcher: async () => ({
    ok: false, status: 403, text: async () => "Resource not accessible by integration" }) });

  await assert.rejects(request("POST", "/repos/o/r/issues/7/comments", { body: "x" }), /403: Resource not accessible/);
});
