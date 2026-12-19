// The built-site anchor check (issue #97): VitePress fails a build on a link to a missing page but not
// on one to a missing heading, which lands the reader at the top of the right page. This reads the
// built HTML, so it judges the ids the site actually serves, whatever produced them.
import fs from "node:fs";
import path from "node:path";

const site = "https://site.invalid";

// entities decodes the character references VitePress writes into attribute values.
function entities(value: string): string {
  return value
    .replace(/&#(\d+);/g, (_, code: string) => String.fromCodePoint(Number(code)))
    .replace(/&#x([0-9a-f]+);/gi, (_, code: string) => String.fromCodePoint(Number.parseInt(code, 16)))
    .replaceAll("&quot;", '"')
    .replaceAll("&lt;", "<")
    .replaceAll("&gt;", ">")
    .replaceAll("&amp;", "&");
}

// pages lists every HTML file under the built site, as paths relative to it.
function pages(outDir: string): string[] {
  return fs
    .readdirSync(outDir, { recursive: true, encoding: "utf8" })
    .filter((file) => file.endsWith(".html"))
    .map((file) => file.split(path.sep).join("/"))
    .sort();
}

// route turns a built file into the path the site serves it at, clean URLs included.
function route(file: string, base: string): string {
  const served = file.replace(/(^|\/)index\.html$/, "$1").replace(/\.html$/, "");
  return base + served;
}

// target names the built file a site path serves, or undefined when the path is outside the site.
function target(pathname: string, base: string): string | undefined {
  if (!pathname.startsWith(base)) {
    return undefined;
  }

  const inside = decodeURIComponent(pathname.slice(base.length));
  if (inside === "" || inside.endsWith("/")) {
    return `${inside}index.html`;
  }

  return inside.endsWith(".html") ? inside : `${inside}.html`;
}

// Outside answers the heading ids of a page off the site a link targets, or undefined to leave it unchecked.
export type Outside = (url: URL) => Set<string> | undefined;

// headingIds lists the ids of every heading in rendered HTML.
export function headingIds(html: string): Set<string> {
  return new Set([...html.matchAll(/<h[1-6]\s[^>]*?\bid="([^"]*)"/g)].map((match) => entities(match[1])));
}

// missingAnchors lists every link in the built site whose fragment names no id on the page it targets.
export function missingAnchors(outDir: string, base: string, outside: Outside = () => undefined): string[] {
  const ids = new Map<string, Set<string>>();
  const html = new Map<string, string>();
  for (const file of pages(outDir)) {
    const text = fs.readFileSync(path.join(outDir, file), "utf8");
    html.set(file, text);
    ids.set(file, new Set([...text.matchAll(/\sid="([^"]*)"/g)].map((match) => entities(match[1]))));
  }

  const missing: string[] = [];
  for (const [file, text] of html) {
    const from = new URL(route(file, base), site);
    for (const match of text.matchAll(/\shref="([^"]*#[^"]*)"/g)) {
      const href = entities(match[1]);
      const url = new URL(href, from);
      const page = url.origin === site ? target(url.pathname, base) : undefined;
      const known = page === undefined ? outside(url) : (ids.get(page) ?? new Set<string>());
      if (known === undefined) {
        continue;
      }

      if (!known.has(decodeURIComponent(url.hash.slice(1)))) {
        missing.push(`${file}: ${href}`);
      }
    }
  }

  return missing;
}

// assertAnchors fails the build, naming every link it found, when any anchored link misses.
export function assertAnchors(outDir: string, base: string, outside?: Outside): void {
  const missing = missingAnchors(outDir, base, outside);
  if (missing.length > 0) {
    throw new Error(
      `${missing.length} link(s) name a heading their page does not have:\n  ${missing.join("\n  ")}\n` +
        "Link to a heading by its GitHub-style slug: lowercase, punctuation dropped, spaces as hyphens.",
    );
  }
}
