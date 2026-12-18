// Posts what a migr command printed as Markdown to its pull request, as one comment updated in place.
//
// It needs nothing beyond Node: GitHub's REST API through fetch, and the event file the runner writes.
// The comment is found again by a marker naming its key, so a second push updates the first comment
// rather than adding another, and two keys keep two comments on one pull request.

import { readFileSync, appendFileSync } from "node:fs";
import { pathToFileURL } from "node:url";

/** The longest body GitHub accepts for one comment, in characters. */
export const commentLimit = 65536;

/** Builds the hidden line that finds this action's comment again, one per key. */
export function marker(key) {
  return `<!-- migr-plan-comment:${key} -->`;
}

/** Fences text in a block whose fence is longer than any run of backticks inside it. */
function fenced(text) {
  const longest = Math.max(0, ...(text.match(/`+/g) ?? []).map((run) => run.length));
  const fence = "`".repeat(Math.max(3, longest + 1));

  return `${fence}text\n${text.trimEnd()}\n${fence}`;
}

/** Composes the comment: the marker, what migr printed, and how it failed where it did. */
export function compose({ key, markdown, code, stderr, command }) {
  const parts = [marker(key), markdown.trimEnd()];

  if (code !== 0) {
    parts.push(`> [!IMPORTANT]\n> \`migr ${command}\` exited ${code}.`);

    if (stderr.trim() !== "") {
      parts.push(`<details><summary>What it reported</summary>\n\n${fenced(stderr)}\n</details>`);
    }
  }

  const body = parts.join("\n\n") + "\n";
  if (body.length <= commentLimit) {
    return body;
  }

  const cut = "\n\n_The output was longer than one comment holds and was cut here; the job's log has all of it._\n";

  return body.slice(0, commentLimit - cut.length) + cut;
}

/** Updates this key's comment on the pull request, or creates it where there is none, and returns what it did. */
export async function upsert({ request, repository, pull, key, body }) {
  const wanted = marker(key);

  for (let page = 1; ; page++) {
    const comments = await request("GET", `/repos/${repository}/issues/${pull}/comments?per_page=100&page=${page}`);
    const found = comments.find((comment) => typeof comment.body === "string" && comment.body.includes(wanted));

    if (found) {
      await request("PATCH", `/repos/${repository}/issues/comments/${found.id}`, { body });

      return "updated";
    }

    if (comments.length < 100) {
      break;
    }
  }

  await request("POST", `/repos/${repository}/issues/${pull}/comments`, { body });

  return "created";
}

/** Sends one request to GitHub's REST API, failing on any answer that is not a success. */
export function requester({ api, token, fetcher = fetch }) {
  return async (method, path, payload) => {
    const response = await fetcher(`${api}${path}`, {
      method,
      headers: {
        accept: "application/vnd.github+json",
        authorization: `Bearer ${token}`,
        "x-github-api-version": "2022-11-28",
        ...(payload ? { "content-type": "application/json" } : {}),
      },
      body: payload ? JSON.stringify(payload) : undefined,
    });

    if (!response.ok) {
      throw new Error(`${method} ${path} answered ${response.status}: ${await response.text()}`);
    }

    return response.status === 204 ? null : response.json();
  };
}

/** Reads the pull request's number from the event the runner wrote, or nothing for an event that is not one. */
export function pullOf(event) {
  return event.pull_request?.number ?? null;
}

/** Runs the action's comment step from the environment its composite step sets. */
async function main(env) {
  const markdown = readFileSync(env.MIGR_OUTPUT, "utf8");
  const stderr = readFileSync(env.MIGR_ERRORS, "utf8");
  const code = Number(env.MIGR_EXIT_CODE);
  const body = compose({ key: env.MIGR_KEY, markdown, code, stderr, command: env.MIGR_ARGS });

  if (env.GITHUB_STEP_SUMMARY) {
    appendFileSync(env.GITHUB_STEP_SUMMARY, body);
  }

  const pull = pullOf(JSON.parse(readFileSync(env.GITHUB_EVENT_PATH, "utf8")));
  if (pull === null) {
    console.log("not a pull request, so nothing to comment on; the step summary holds the output");

    return;
  }

  const request = requester({ api: env.GITHUB_API_URL, token: env.GITHUB_TOKEN });
  const did = await upsert({ request, repository: env.GITHUB_REPOSITORY, pull, key: env.MIGR_KEY, body });

  console.log(`${did} the ${env.MIGR_KEY} comment on pull request #${pull}`);
}

if (import.meta.url === pathToFileURL(process.argv[1]).href) {
  main(process.env).catch((error) => {
    console.error(`commenting on the pull request failed: ${error.message}`);
    process.exit(1);
  });
}
